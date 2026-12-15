package agreements

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/mail"
	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// The client's emailed link (/agreements/sign/<token>), opened without
// signing in: the document as sent, its PDF, and, when it asks for one, the
// form to sign it by typing or drawing (or to decline). The token is theirs
// and this document's: it works for 30 days and stops once the document is
// signed, declined or withdrawn, or they're no longer someone it could go to.

const linkLifetime = 30 * 24 * time.Hour

// drawingMax is the largest drawn signature taken, as a PNG.
const drawingMax = 400 << 10

// linkFor is the document and contact a link is for, while it works.
func linkFor(ctx context.Context, api *plugin.API, tok string) (*Doc, *recipient, map[string]any, error) {
	expired := notFound("this link: it has expired or been used")
	if len(tok) < 20 {
		return nil, nil, nil, expired
	}
	var r recipient
	err := api.QueryRow(ctx, `SELECT id, agreement_id, contact_id, token, COALESCE(sent_at, ''), COALESCE(opened_at, '') FROM agreements_recipients WHERE token = ?`, tok).
		Scan(&r.ID, &r.DocID, &r.ContactID, &r.Token, &r.SentAt, &r.OpenedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil, expired
	} else if err != nil {
		return nil, nil, nil, err
	}
	if r.SentAt == "" || time.Since(parseTime(r.SentAt)) > linkLifetime {
		return nil, nil, nil, expired
	}
	d, err := docByID(ctx, api, r.DocID)
	if err != nil {
		return nil, nil, nil, expired
	}
	if s := d.State(); s != "awaiting" && s != "sent" {
		return nil, nil, nil, expired
	}
	contacts, err := api.Records(ctx, plugin.Query{Type: "Contact", ID: r.ContactID})
	if err != nil {
		return nil, nil, nil, err
	}
	if len(contacts) == 0 || str(contacts[0]["email"]) == "" || (d.SignatureRequired && !truthy(contacts[0]["can_approve"])) {
		return nil, nil, nil, expired
	}
	return d, &r, contacts[0], nil
}

// publicJSON is the document as its client reads it: no one's notes, no
// one else's names.
func publicJSON(ctx context.Context, api *plugin.API, d *Doc, contact map[string]any) (map[string]any, error) {
	s, err := look(ctx, api, d.StyleID)
	if err != nil {
		return nil, err
	}
	site, err := api.Site(ctx)
	if err != nil {
		return nil, err
	}
	var work any
	if d.Work != nil {
		work = map[string]any{"ref": d.Work["ref"], "title": d.Work["title"]}
	}
	return map[string]any{
		"title": d.Title, "kind": d.Kind, "kind_label": kindLabels[d.Kind], "state": d.State(), "signature_required": d.SignatureRequired,
		"html": d.HTML(), "price": d.priceJSON(), "date": nullStr(dateText(ctx, api, d)), "for": d.forLine(),
		"client": map[string]any{"name": d.clientName()}, "work": work,
		"contact": map[string]any{"name": contact["name"], "email": contact["email"]},
		"style":   styleJSON(s, 0), "brand": map[string]any{"name": site.Name, "logo_url": nullStr(site.LogoURL)},
		"sent_digest": d.SentDigest, "expires_in": "30 days",
	}, nil
}

var signing = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	d, r, contact, err := linkFor(ctx, api, req.Params["token"])
	if err != nil {
		return nil, err
	}
	if r.OpenedAt == "" {
		_, _ = api.Exec(ctx, `UPDATE agreements_recipients SET opened_at = ?, updated_at = ? WHERE id = ? AND opened_at IS NULL`, now(), now(), r.ID)
	}
	return publicJSON(ctx, api, d, contact)
})

func signingPDF(ctx context.Context, api *plugin.API, req *plugin.Request) (*plugin.Response, error) {
	d, _, _, err := linkFor(ctx, api, req.Params["token"])
	if err != nil {
		return answer(err)
	}
	pdf, err := pdfFor(ctx, api, d)
	if err != nil {
		return answer(err)
	}
	res := pdfResponse(pdf, filename(d, false))
	res.Headers["Content-Disposition"] = fmt.Sprintf("attachment; filename=%q", filename(d, false))
	return res, nil
}

// sign is the client's yes: their typed name, a drawing when they drew one,
// and "I agree".
var sign = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	d, _, contact, err := linkFor(ctx, api, req.Params["token"])
	if err != nil {
		return nil, err
	}
	in, err := body(req, "")
	if err != nil {
		return nil, err
	}
	if d.State() != "awaiting" {
		return nil, refused("It isn’t waiting for a signature any more.")
	}
	if !truthy(in["agree"]) {
		return nil, invalidField("agree", "Tick “I agree” to sign.")
	}
	name := strings.Join(strings.Fields(str(in["name"])), " ")
	if len([]rune(name)) < 2 {
		return nil, invalidField("name", "Type your full name to sign.")
	}
	var drawn []byte
	kind := "typed"
	if str(in["signature_kind"]) == "drawn" {
		if drawn, err = decodeDrawing(str(in["drawing"])); err != nil {
			return nil, err
		}
		kind = "drawn"
	}
	at := now()
	ua := req.Headers["User-Agent"]
	if len(ua) > 500 {
		ua = ua[:500]
	}
	contactID := num64(contact["id"])
	res, err := api.Exec(ctx, `UPDATE agreements_agreements SET signed_at = ?, signed_name = ?, signed_contact_id = ?, signed_ip = ?, signed_user_agent = ?,
		signed_method = 'link', signed_kind = ?, updated_at = ? WHERE id = ? AND signed_at IS NULL AND declined_at IS NULL AND withdrawn_at IS NULL`,
		at, name, contactID, nullStr(req.IP), nullStr(ua), kind, at, d.ID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, refused("It isn’t waiting for a signature any more.")
	}
	if d, err = docByID(ctx, api, d.ID); err != nil {
		return nil, err
	}
	if drawn != nil {
		// The signed PDF draws it, so it's kept before that's made.
		if _, err := api.Attach(ctx, "Agreements::Agreement", d.ID, "signature_image", "signature.png", "image/png", bytes.NewReader(drawn)); err != nil {
			api.Log("signature not kept: " + err.Error())
		}
	}
	afterSigned(ctx, api, d, nil)
	return map[string]any{"state": "signed", "title": d.Title, "signed_name": d.SignedName, "signed_at_text": signedText(ctx, api, d),
		"summary": "Signed. Thank you! A signed copy is on its way to " + str(contact["email"]) + "."}, nil
})

// decodeDrawing reads the pad's PNG data URL; anything else, or anything
// too large, is refused.
func decodeDrawing(drawing string) ([]byte, error) {
	unreadable := invalidField("drawing", "That signature couldn’t be read. Draw it again, or type your name instead.")
	if drawing == "" {
		return nil, invalidField("drawing", "Draw your signature in the box, or choose Type to type it instead.")
	}
	data, ok := strings.CutPrefix(drawing, "data:image/png;base64,")
	if !ok {
		return nil, unreadable
	}
	if len(data) > drawingMax*4/3 {
		return nil, invalidField("drawing", "That signature is too large. Clear it and draw it again.")
	}
	png, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(data, "\n", ""))
	if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG")) {
		return nil, unreadable
	}
	return png, nil
}

// decline is a client who can approve saying what to change.
var decline = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	d, _, contact, err := linkFor(ctx, api, req.Params["token"])
	if err != nil {
		return nil, err
	}
	in, err := body(req, "")
	if err != nil {
		return nil, err
	}
	if d.State() != "awaiting" {
		return nil, refused("It isn’t waiting for an answer any more.")
	}
	reason := str(in["reason"])
	if reason == "" {
		return nil, invalidField("reason", "Say what you’d change, so we can send a new one.")
	}
	at := now()
	res, err := api.Exec(ctx, `UPDATE agreements_agreements SET declined_at = ?, declined_contact_id = ?, declined_reason = ?, updated_at = ?
		WHERE id = ? AND signed_at IS NULL AND declined_at IS NULL AND withdrawn_at IS NULL`, at, num64(contact["id"]), reason, at, d.ID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, refused("It isn’t waiting for an answer any more.")
	}
	d.DeclinedAt, d.DeclinedReason = at, reason
	_, _ = api.RecordEvent(ctx, plugin.Event{Record: d.Subject(), Kind: "agreements.declined",
		Payload: map[string]any{"agreement_id": d.ID, "title": d.Title, "reason": reason, "by": contact["name"]}})
	_ = api.Background(fmt.Sprintf("declined %d", d.ID), func(ctx context.Context, api *plugin.API) {
		if err := mailDeclined(ctx, api, d, str(contact["name"])); err != nil {
			api.Log(fmt.Sprintf("declined %d: %v", d.ID, err))
		}
	})
	return map[string]any{"state": "declined", "title": d.Title,
		"summary": "Thanks for telling us. We’ll change it and send you a new one."}, nil
})

// ---- mail ----------------------------------------------------------------------------

const (
	ink    = "#1B1E2E"
	slate  = "#5B6175"
	line   = "#E4E5EA"
	indigo = "#5D63CD"
)

func firstWord(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}

// letter is a short branded email: who it's from, a card with what it
// says, a button, and why they're getting it.
func letter(brand, preview, heading string, paragraphs []string, buttonURL, buttonLabel, reason string) string {
	esc := html.EscapeString
	var b strings.Builder
	b.WriteString(`<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"></head>`)
	b.WriteString(`<body style="margin:0;padding:0;background:#F5F6FA;font-family:Manrope,-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">`)
	b.WriteString(`<div style="display:none;max-height:0;overflow:hidden;">` + esc(preview) + `</div>`)
	b.WriteString(`<div style="max-width:560px;margin:0 auto;padding:32px 20px;">`)
	b.WriteString(`<p style="color:` + ink + `;font-size:15px;font-weight:700;margin:0 0 20px;">` + esc(brand) + `</p>`)
	b.WriteString(`<div style="background:#ffffff;border:1px solid ` + line + `;border-radius:12px;padding:28px;">`)
	b.WriteString(`<p style="color:` + ink + `;font-size:20px;font-weight:700;letter-spacing:-0.01em;margin:0 0 16px;">` + esc(heading) + `</p>`)
	for _, p := range paragraphs {
		b.WriteString(`<p style="color:` + ink + `;font-size:15px;line-height:1.55;margin:0 0 14px;white-space:pre-line;">` + esc(p) + `</p>`)
	}
	if buttonURL != "" {
		b.WriteString(`<p style="margin:20px 0 0;"><a href="` + esc(buttonURL) + `" style="display:inline-block;padding:12px 22px;border-radius:8px;background:` + indigo +
			`;color:#ffffff;font-size:15px;font-weight:600;text-decoration:none;">` + esc(buttonLabel) + `</a></p>`)
	}
	b.WriteString(`</div><p style="color:` + slate + `;font-size:12px;line-height:1.5;margin:16px 4px 0;">` + esc(reason) + `</p></div></body></html>`)
	return b.String()
}

// mailToSign sends a contact the document, its PDF and their own link.
func mailToSign(ctx context.Context, api *plugin.API, d *Doc, contact map[string]any, tok string, pdf []byte) error {
	site, err := api.Site(ctx)
	if err != nil {
		return err
	}
	link := site.URL + "/agreements/sign/" + tok
	hi := "Hi"
	if n := firstWord(str(contact["name"])); n != "" {
		hi += " " + n
	}
	about := d.clientName()
	if d.Work != nil {
		about = str(d.Work["title"])
	}
	intro := fmt.Sprintf("%s, here’s %s, our %s for %s. The PDF is attached.", hi, d.Title, strings.ToLower(kindLabels[d.Kind]), about)
	ask, subject, button := "Read it here:", "For you to read: "+d.Title, "Read it"
	reason := fmt.Sprintf("You’re getting this because you work with us at %s.", d.clientName())
	if d.SignatureRequired {
		ask, subject, button = "Read it, then sign by typing or drawing your signature, or tell us what you’d change:", "Please review and sign: "+d.Title, "Review and sign"
		reason = fmt.Sprintf("You’re getting this because you can approve for %s.", d.clientName())
	}
	paragraphs := []string{intro}
	if p := d.PriceText(); p != "" {
		paragraphs = append(paragraphs, "Investment: "+p+".")
	}
	paragraphs = append(paragraphs, ask)
	lifetime := "The link is yours alone and works for 30 days."
	text := strings.Join(append(paragraphs, link, "", lifetime), "\n\n")
	return api.Mail(ctx, mail.Message{
		FromName: site.Name, To: []string{fmt.Sprintf("%q <%s>", str(contact["name"]), str(contact["email"]))}, Subject: subject,
		Text: text, HTML: letter(site.Name, intro, d.Title, paragraphs, link, button, lifetime+" "+reason),
		Attachments: []mail.Attachment{{Filename: filename(d, false), ContentType: "application/pdf", Data: pdf}},
	})
}

// mailSigned sends the signed copy to the signer and to whoever sent it.
func mailSigned(ctx context.Context, api *plugin.API, d *Doc, signed []byte) error {
	site, err := api.Site(ctx)
	if err != nil {
		return err
	}
	var to []string
	if d.SignedContactID != 0 {
		if c, err := api.Records(ctx, plugin.Query{Type: "Contact", ID: d.SignedContactID}); err == nil && len(c) > 0 && str(c[0]["email"]) != "" {
			to = append(to, fmt.Sprintf("%q <%s>", str(c[0]["name"]), str(c[0]["email"])))
		}
	}
	if d.SentByID != 0 {
		if u, err := api.Records(ctx, plugin.Query{Type: "User", ID: d.SentByID}); err == nil && len(u) > 0 && str(u[0]["email_address"]) != "" {
			to = append(to, str(u[0]["email_address"]))
		}
	}
	if len(to) == 0 {
		return nil
	}
	when := signedText(ctx, api, d)
	paragraphs := []string{fmt.Sprintf("%s was signed by %s on %s.", d.Title, d.SignedName, when), d.forLine()}
	if p := d.PriceText(); p != "" {
		paragraphs = append(paragraphs, "Investment: "+p+".")
	}
	paragraphs = append(paragraphs, "The signed PDF is attached for your records.")
	m := mail.Message{FromName: site.Name, To: to, Subject: "Signed: " + d.Title, Text: strings.Join(paragraphs, "\n\n"),
		HTML: letter(site.Name, "Signed by "+d.SignedName, "Signed: "+d.Title, paragraphs, "", "", "You’re getting this because you signed this agreement or sent it.")}
	if signed != nil {
		m.Attachments = []mail.Attachment{{Filename: filename(d, true), ContentType: "application/pdf", Data: signed}}
	}
	return api.Mail(ctx, m)
}

// mailDeclined tells whoever sent it what the client would change.
func mailDeclined(ctx context.Context, api *plugin.API, d *Doc, who string) error {
	if d.SentByID == 0 {
		return nil
	}
	u, err := api.Records(ctx, plugin.Query{Type: "User", ID: d.SentByID})
	if err != nil || len(u) == 0 || str(u[0]["email_address"]) == "" {
		return err
	}
	site, err := api.Site(ctx)
	if err != nil {
		return err
	}
	link := fmt.Sprintf("%s/agreements/%d", site.URL, d.ID)
	paragraphs := []string{fmt.Sprintf("%s declined %s and said:", who, d.Title), "“" + d.DeclinedReason + "”",
		"Duplicate it, change what they asked, and send the new one."}
	return api.Mail(ctx, mail.Message{FromName: site.Name, To: []string{str(u[0]["email_address"])}, Subject: "Declined: " + d.Title,
		Text: strings.Join(append(paragraphs, link), "\n\n"),
		HTML: letter(site.Name, who+" declined "+d.Title, "Declined: "+d.Title, paragraphs, link, "Open it", "You’re getting this because you sent this agreement.")})
}

// ensure the status line reads as used where a handler answers it.
var _ = http.StatusOK
