package agreements

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// A document (Agreement): a proposal, contract, work order, change order,
// agreement or letter, on a client and, when it's about one, a piece of
// work. A draft until sent; sending freezes what it says (sent_html, its
// digest and a PDF) and emails the client's contacts a link to read it and,
// if it asks for one, sign it. Signed or declined is final. Unsigned, it can
// be withdrawn; to change a sent one, duplicate it into a new draft. Its
// state is derived from those timestamps, never typed in.

var (
	kinds      = []string{"proposal", "contract", "work_order", "change_order", "agreement", "letter"}
	kindLabels = map[string]string{"proposal": "Proposal", "contract": "Contract", "work_order": "Work order",
		"change_order": "Change order", "agreement": "Agreement", "letter": "Letter"}
	states      = []string{"draft", "awaiting", "sent", "signed", "declined", "withdrawn"}
	stateLabels = map[string]string{"draft": "Draft", "awaiting": "Awaiting signature", "sent": "Sent", "signed": "Signed",
		"declined": "Declined", "withdrawn": "Withdrawn"}
	cadences     = []string{"weekly", "monthly", "quarterly"}
	cadenceWords = map[string]string{"weekly": "a week", "monthly": "a month", "quarterly": "a quarter"}
)

func kindOptions() []map[string]any { return options(kinds, kindLabels) }

// Doc is a document.
type Doc struct {
	ID                int64
	WorkID            int64
	ClientID          int64
	Kind              string
	Title             string
	Body              string
	StyleID           int64
	TemplateID        int64
	SignatureRequired bool
	CreatedByID       int64
	SentAt            string
	SentByID          int64
	SentHTML          string
	SentDigest        string
	WithdrawnAt       string
	WithdrawnByID     int64
	SignedAt          string
	SignedName        string
	SignedContactID   int64
	SignedIP          string
	SignedUserAgent   string
	SignedMethod      string
	SignedKind        string
	SignedNote        string
	RecordedByID      int64
	DeclinedAt        string
	DeclinedContactID int64
	DeclinedReason    string
	DuplicatedFromID  int64
	HasPrice          bool
	AmountCents       int64
	Cadence           string
	DepositPercent    int64
	AgreedVersionID   int64
	AgreeError        string
	CreatedAt         string
	UpdatedAt         string

	// What it's on, as Records answers them (loaded with it).
	Client map[string]any
	Work   map[string]any
}

const docColumns = `id, COALESCE(work_id, 0), COALESCE(client_id, 0), kind, title, COALESCE(body, ''), COALESCE(style_id, 0), COALESCE(template_id, 0),
	signature_required, COALESCE(created_by_id, 0), COALESCE(sent_at, ''), COALESCE(sent_by_id, 0), COALESCE(sent_html, ''), COALESCE(sent_digest, ''),
	COALESCE(withdrawn_at, ''), COALESCE(withdrawn_by_id, 0), COALESCE(signed_at, ''), COALESCE(signed_name, ''), COALESCE(signed_contact_id, 0),
	COALESCE(signed_ip, ''), COALESCE(signed_user_agent, ''), COALESCE(signed_method, ''), COALESCE(signed_kind, ''), COALESCE(signed_note, ''),
	COALESCE(recorded_by_id, 0), COALESCE(declined_at, ''), COALESCE(declined_contact_id, 0), COALESCE(declined_reason, ''), COALESCE(duplicated_from_id, 0),
	amount_cents IS NOT NULL, COALESCE(amount_cents, 0), COALESCE(cadence, ''), COALESCE(deposit_percent, 0), COALESCE(agreed_version_id, 0), COALESCE(agree_error, ''),
	created_at, updated_at`

func scanDoc(r interface{ Scan(...any) error }) (*Doc, error) {
	var d Doc
	err := r.Scan(&d.ID, &d.WorkID, &d.ClientID, &d.Kind, &d.Title, &d.Body, &d.StyleID, &d.TemplateID,
		&d.SignatureRequired, &d.CreatedByID, &d.SentAt, &d.SentByID, &d.SentHTML, &d.SentDigest,
		&d.WithdrawnAt, &d.WithdrawnByID, &d.SignedAt, &d.SignedName, &d.SignedContactID,
		&d.SignedIP, &d.SignedUserAgent, &d.SignedMethod, &d.SignedKind, &d.SignedNote,
		&d.RecordedByID, &d.DeclinedAt, &d.DeclinedContactID, &d.DeclinedReason, &d.DuplicatedFromID,
		&d.HasPrice, &d.AmountCents, &d.Cadence, &d.DepositPercent, &d.AgreedVersionID, &d.AgreeError,
		&d.CreatedAt, &d.UpdatedAt)
	return &d, err
}

// State is draft, awaiting (a signature), sent (to read), signed, declined
// or withdrawn.
func (d *Doc) State() string {
	switch {
	case d.SignedAt != "":
		return "signed"
	case d.DeclinedAt != "":
		return "declined"
	case d.WithdrawnAt != "":
		return "withdrawn"
	case d.SentAt != "" && d.SignatureRequired:
		return "awaiting"
	case d.SentAt != "":
		return "sent"
	}
	return "draft"
}

// HTML is what the client reads: the frozen HTML once sent, the draft's before.
func (d *Doc) HTML() string {
	if d.SentAt != "" {
		return d.SentHTML
	}
	return d.Body
}

// Subject is the record its events go on: its piece of work, or its client.
func (d *Doc) Subject() string {
	if d.WorkID != 0 {
		return fmt.Sprintf("Engagement:%d", d.WorkID)
	}
	return fmt.Sprintf("Client:%d", d.ClientID)
}

func (d *Doc) clientName() string { return str(d.Client["name"]) }

// forLine is who it's for: the client, and the piece of work.
func (d *Doc) forLine() string {
	if d.Work != nil {
		return d.clientName() + " · " + str(d.Work["title"])
	}
	return d.clientName()
}

func (d *Doc) recurring() bool { return d.Cadence != "" }

// DepositCents is the deposit due on signing, of a one-off price.
func (d *Doc) DepositCents() int64 {
	if !d.HasPrice || d.recurring() || d.DepositPercent <= 0 {
		return 0
	}
	return (d.AmountCents*d.DepositPercent + 50) / 100
}

// PriceText is the price in words: "$1,500.00 a month", "$4,800.00, with a
// 50% deposit ($2,400.00) on signing".
func (d *Doc) PriceText() string {
	if !d.HasPrice {
		return ""
	}
	if d.recurring() {
		return money(d.AmountCents) + " " + cadenceWords[d.Cadence]
	}
	if dep := d.DepositCents(); dep > 0 && d.DepositPercent < 100 {
		return fmt.Sprintf("%s, with a %d%% deposit (%s) on signing", money(d.AmountCents), d.DepositPercent, money(dep))
	}
	if d.DepositPercent >= 100 {
		return money(d.AmountCents) + ", in full on signing"
	}
	return money(d.AmountCents)
}

func (d *Doc) priceJSON() any {
	if !d.HasPrice {
		return nil
	}
	return map[string]any{"amount_cents": d.AmountCents, "amount": money(d.AmountCents), "cadence": nullStr(d.Cadence),
		"deposit_percent": nullID(d.DepositPercent), "deposit_cents": d.DepositCents(), "deposit": money(d.DepositCents()), "text": d.PriceText()}
}

// ---- loading -----------------------------------------------------------------------

// docs reads documents and what they're on: one query for them, one each
// for their clients and pieces of work.
func docs(ctx context.Context, api *plugin.API, where string, args ...any) ([]*Doc, error) {
	rows, err := api.Query(ctx, `SELECT `+docColumns+` FROM agreements_agreements WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	list, err := scanDocs(rows)
	if err != nil || len(list) == 0 {
		return list, err
	}
	var clientIDs, workIDs []int64
	for _, d := range list {
		clientIDs = append(clientIDs, d.ClientID)
		if d.WorkID != 0 {
			workIDs = append(workIDs, d.WorkID)
		}
	}
	clients, err := recordsByID(ctx, api, "Client", clientIDs)
	if err != nil {
		return nil, err
	}
	works, err := recordsByID(ctx, api, "Engagement", workIDs)
	if err != nil {
		return nil, err
	}
	for _, d := range list {
		d.Client = clients[d.ClientID]
		if d.Client == nil {
			d.Client = map[string]any{"id": d.ClientID, "name": "A former client", "record": fmt.Sprintf("Client:%d", d.ClientID)}
		}
		d.Work = works[d.WorkID]
	}
	return list, nil
}

func scanDocs(rows *sql.Rows) ([]*Doc, error) {
	defer rows.Close()
	var list []*Doc
	for rows.Next() {
		d, err := scanDoc(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

func docByID(ctx context.Context, api *plugin.API, id int64) (*Doc, error) {
	list, err := docs(ctx, api, `id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, notFound("that document")
	}
	return list[0], nil
}

// recordsByID reads records of one type by id, at most 500 at a time.
func recordsByID(ctx context.Context, api *plugin.API, typ string, ids []int64) (map[int64]map[string]any, error) {
	out := map[int64]map[string]any{}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	for len(ids) > 0 {
		chunk := ids[:min(len(ids), 500)]
		ids = ids[len(chunk):]
		list, err := api.Records(ctx, plugin.Query{Type: typ, IDs: chunk, Limit: 500})
		if err != nil {
			return nil, err
		}
		for _, r := range list {
			id, _ := num(r["id"])
			out[id] = r
		}
	}
	return out, nil
}

// recipient is who a document was sent to.
type recipient struct {
	ID        int64
	DocID     int64
	ContactID int64
	Token     string
	SentAt    string
	OpenedAt  string
}

func recipientsOf(ctx context.Context, api *plugin.API, ids []int64) (map[int64][]*recipient, error) {
	out := map[int64][]*recipient{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := api.Query(ctx, `SELECT id, agreement_id, contact_id, COALESCE(token, ''), COALESCE(sent_at, ''), COALESCE(opened_at, '')
		FROM agreements_recipients WHERE agreement_id IN (`+placeholders(len(ids))+`) ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r recipient
		if err := rows.Scan(&r.ID, &r.DocID, &r.ContactID, &r.Token, &r.SentAt, &r.OpenedAt); err != nil {
			return nil, err
		}
		out[r.DocID] = append(out[r.DocID], &r)
	}
	return out, rows.Err()
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?, ", n), ", ") }

// possibleRecipients are who it can be sent to: the client's people who
// can approve when it asks for a signature, anyone of theirs with an email
// address when it doesn't.
func possibleRecipients(ctx context.Context, api *plugin.API, d *Doc) ([]map[string]any, error) {
	all, err := api.Records(ctx, plugin.Query{Type: "Contact", ClientID: d.ClientID, Limit: 500})
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for _, c := range all {
		if str(c["email"]) == "" || (d.SignatureRequired && !truthy(c["can_approve"])) {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

// ---- answers -----------------------------------------------------------------------

// refs are what a list of documents names besides themselves: people and
// contacts by id, recipients by document.
type refs struct {
	users      map[int64]map[string]any
	contacts   map[int64]map[string]any
	recipients map[int64][]*recipient
	site       plugin.Site
}

func loadRefs(ctx context.Context, api *plugin.API, list []*Doc) (*refs, error) {
	var userIDs, contactIDs, docIDs []int64
	for _, d := range list {
		docIDs = append(docIDs, d.ID)
		for _, id := range []int64{d.CreatedByID, d.SentByID, d.WithdrawnByID, d.RecordedByID} {
			if id != 0 {
				userIDs = append(userIDs, id)
			}
		}
		for _, id := range []int64{d.SignedContactID, d.DeclinedContactID} {
			if id != 0 {
				contactIDs = append(contactIDs, id)
			}
		}
	}
	rs, err := recipientsOf(ctx, api, docIDs)
	if err != nil {
		return nil, err
	}
	for _, list := range rs {
		for _, r := range list {
			contactIDs = append(contactIDs, r.ContactID)
		}
	}
	users, err := recordsByID(ctx, api, "User", userIDs)
	if err != nil {
		return nil, err
	}
	contacts, err := recordsByID(ctx, api, "Contact", contactIDs)
	if err != nil {
		return nil, err
	}
	site, err := api.Site(ctx)
	if err != nil {
		return nil, err
	}
	return &refs{users: users, contacts: contacts, recipients: rs, site: site}, nil
}

func (r *refs) userName(id int64) any {
	if u := r.users[id]; u != nil {
		return str(u["name"])
	}
	return nil
}

func (r *refs) contactName(id int64) string {
	if c := r.contacts[id]; c != nil {
		return str(c["name"])
	}
	return "a former contact"
}

func shortRef(rec map[string]any) any {
	if rec == nil {
		return nil
	}
	out := map[string]any{"id": rec["id"], "record": rec["record"], "name": rec["display_name"]}
	if rec["ref"] != nil {
		out["ref"], out["title"], out["shape"] = rec["ref"], rec["title"], rec["shape"]
	}
	if rec["name"] != nil {
		out["name"] = rec["name"]
	}
	return out
}

// docJSON is a document as the Rails jbuilder shows one, and what the app
// needs beside: its price and who did what.
func docJSON(d *Doc, r *refs) map[string]any {
	path := fmt.Sprintf("/agreements/%d", d.ID)
	sentTo := []map[string]any{}
	for _, rc := range r.recipients[d.ID] {
		var email any
		if c := r.contacts[rc.ContactID]; c != nil {
			email = c["email"]
		}
		sentTo = append(sentTo, map[string]any{"contact_id": rc.ContactID, "name": r.contactName(rc.ContactID), "email": email,
			"opened": rc.OpenedAt != "", "opened_at": iso(rc.OpenedAt)})
	}
	o := map[string]any{
		"type": "Agreements::Agreement", "id": d.ID, "record": fmt.Sprintf("Agreements::Agreement:%d", d.ID), "display_name": d.Title,
		"url": r.site.URL + path, "path": path,
		"title": d.Title, "kind": d.Kind, "kind_label": kindLabels[d.Kind], "state": d.State(), "state_label": stateLabels[d.State()],
		"signature_required": d.SignatureRequired, "sent_at": iso(d.SentAt), "signed_at": iso(d.SignedAt), "signed_name": nullStr(d.SignedName),
		"signed_method": nullStr(d.SignedMethod), "signed_kind": nullStr(d.SignedKind), "declined_at": iso(d.DeclinedAt),
		"declined_reason": nullStr(d.DeclinedReason), "withdrawn_at": iso(d.WithdrawnAt), "style_id": nullID(d.StyleID), "template_id": nullID(d.TemplateID),
		"client": shortRef(d.Client), "work": shortRef(d.Work), "sent_to": sentTo,
		"pdf_url": fmt.Sprintf("%s/api/x/%s/documents/%d/pdf", r.site.URL, Key, d.ID),
		"price":   d.priceJSON(), "created_by": r.userName(d.CreatedByID), "sent_by": r.userName(d.SentByID),
		"created_at": iso(d.CreatedAt), "updated_at": iso(d.UpdatedAt),
	}
	if d.AgreedVersionID != 0 {
		o["agreed_version"] = fmt.Sprintf("AgreementVersion:%d", d.AgreedVersionID)
	}
	if d.AgreeError != "" {
		o["agree_error"] = d.AgreeError
	}
	return o
}

// showJSON is one document in full: its words, look and signature.
func showJSON(ctx context.Context, api *plugin.API, d *Doc) (map[string]any, error) {
	r, err := loadRefs(ctx, api, []*Doc{d})
	if err != nil {
		return nil, err
	}
	o := docJSON(d, r)
	o["body"] = d.Body
	o["html"] = d.HTML()
	o["text"] = plainText(d.HTML())
	o["sent_digest"] = nullStr(d.SentDigest)
	s, err := look(ctx, api, d.StyleID)
	if err != nil {
		return nil, err
	}
	o["style"] = styleJSON(s, 0)
	o["brand"] = map[string]any{"name": r.site.Name, "logo_url": nullStr(r.site.LogoURL)}
	o["date"] = nullStr(dateText(ctx, api, d))
	if d.SignedAt != "" {
		sig := map[string]any{"name": d.SignedName, "at": iso(d.SignedAt), "at_text": signedText(ctx, api, d), "method": d.SignedMethod,
			"kind": nullStr(d.SignedKind), "note": nullStr(d.SignedNote), "ip": nullStr(d.SignedIP), "recorded_by": r.userName(d.RecordedByID)}
		if d.SignedContactID != 0 {
			sig["contact"] = r.contactName(d.SignedContactID)
		}
		if png, err := signaturePNG(ctx, api, d); err == nil && png != nil {
			sig["image"] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
		}
		o["signature"] = sig
	}
	if d.DeclinedContactID != 0 {
		o["declined_by"] = r.contactName(d.DeclinedContactID)
	}
	if d.State() == "draft" {
		people, err := possibleRecipients(ctx, api, d)
		if err != nil {
			return nil, err
		}
		list := make([]map[string]any, 0, len(people))
		for _, c := range people {
			list = append(list, map[string]any{"id": c["id"], "name": c["name"], "email": c["email"]})
		}
		o["possible_recipients"] = list
	}
	return o, nil
}

func dateText(ctx context.Context, api *plugin.API, d *Doc) string {
	if d.SentAt == "" {
		return ""
	}
	return parseTime(d.SentAt).In(zone(ctx, api, str(d.Client["time_zone"]))).Format("January 2, 2006")
}

func signedText(ctx context.Context, api *plugin.API, d *Doc) string {
	return parseTime(d.SignedAt).In(zone(ctx, api, str(d.Client["time_zone"]))).Format("January 2, 2006 at 3:04 PM MST")
}

func docAnswer(ctx context.Context, api *plugin.API, id int64, status int, summary string) (any, error) {
	d, err := docByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	o, err := showJSON(ctx, api, d)
	if err != nil {
		return nil, err
	}
	if summary == "" {
		summary = fmt.Sprintf("%s for %s, %s: %s", kindLabels[d.Kind], d.clientName(), d.Title, strings.ToLower(stateLabels[d.State()]))
	}
	return plugin.JSON(status, map[string]any{"summary": summary, "agreement": o}), nil
}

// ---- reading what's written ---------------------------------------------------------

// findWork is a piece of work by its ref (WO-12) or id, as Records has it.
func findWork(ctx context.Context, api *plugin.API, v any) (map[string]any, error) {
	s := str(v)
	if s == "" {
		return nil, nil
	}
	q := plugin.Query{Type: "Engagement", Ref: strings.ToUpper(s)}
	if id, err := strconv.ParseInt(s, 10, 64); err == nil {
		q = plugin.Query{Type: "Engagement", ID: id}
	}
	list, err := api.Records(ctx, q)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, invalidField("work", "isn’t a piece of work here (give its ref, like WO-12)")
	}
	return list[0], nil
}

func invalidField(field, msg string) error {
	f := fieldErrors{}
	f.add(field, msg)
	return f.err()
}

// apply sets the fields in on d, checking them: the Rails model's rules,
// and a price that fits its piece of work.
func apply(ctx context.Context, api *plugin.API, d *Doc, in map[string]any, values map[string]string) error {
	errs := fieldErrors{}
	if v, ok := in["title"]; ok {
		d.Title = strings.Join(strings.Fields(fill(str(v), values, false)), " ")
	}
	if v, ok := in["body"]; ok {
		d.Body = api.RichText(fill(fmt.Sprint(nilString(v)), values, true)).HTML
	}
	if v, ok := in["kind"]; ok {
		d.Kind = str(v)
	}
	if v, ok := in["style_id"]; ok {
		d.StyleID, _ = num(v)
	}
	if v, ok := in["signature_required"]; ok {
		d.SignatureRequired = truthy(v)
	}
	if v, ok := in["amount_cents"]; ok {
		if v == nil || str(v) == "" {
			d.HasPrice, d.AmountCents = false, 0
		} else if n, ok := num(v); ok {
			d.HasPrice, d.AmountCents = true, n
		} else {
			errs.add("amount_cents", "is not a number")
		}
	}
	if v, ok := in["cadence"]; ok {
		d.Cadence = str(v)
		if d.Cadence == "once" || d.Cadence == "one_off" {
			d.Cadence = ""
		}
	}
	if v, ok := in["deposit_percent"]; ok {
		d.DepositPercent, _ = num(v)
	}
	check(ctx, api, d, errs)
	if !d.HasPrice {
		d.Cadence, d.DepositPercent = "", 0
	}
	return errs.err()
}

// check adds what's wrong with d to errs: the Rails model's rules, and a
// price that fits its piece of work.
func check(ctx context.Context, api *plugin.API, d *Doc, errs fieldErrors) {
	switch {
	case d.Title == "":
		errs.add("title", "can't be blank")
	case len([]rune(d.Title)) > 200:
		errs.add("title", "is too long (maximum is 200 characters)")
	}
	if _, ok := kindLabels[d.Kind]; !ok {
		errs.add("kind", "is not included in the list")
	}
	if d.StyleID != 0 {
		if _, err := styleByID(ctx, api, d.StyleID); err != nil {
			errs.add("style_id", "isn’t a look here")
		}
	}
	if d.HasPrice && d.AmountCents < 0 {
		errs.add("amount_cents", "must be greater than or equal to 0")
	}
	if d.Cadence != "" && !slices.Contains(cadences, d.Cadence) {
		errs.add("cadence", "must be weekly, monthly or quarterly, or left out for one price")
	}
	if d.DepositPercent < 0 || d.DepositPercent > 100 {
		errs.add("deposit_percent", "must be between 0 and 100")
	}
	if d.DepositPercent > 0 && d.Cadence != "" {
		errs.add("deposit_percent", "only goes with one price, not one billed each period")
	}
	if d.Work != nil && d.HasPrice {
		recurring := str(d.Work["shape"]) == "recurring"
		if recurring && d.Cadence == "" {
			errs.add("cadence", str(d.Work["ref"])+" is a service: say how often it’s billed (weekly, monthly or quarterly)")
		}
		if !recurring && d.Cadence != "" {
			errs.add("cadence", str(d.Work["ref"])+" has one price, not one each period: leave it out")
		}
	}
}

// save writes d (new when its ID is 0). Only a draft changes.
func save(ctx context.Context, api *plugin.API, d *Doc) error {
	t := now()
	var amount any
	if d.HasPrice {
		amount = d.AmountCents
	}
	if d.ID == 0 {
		res, err := api.Exec(ctx, `INSERT INTO agreements_agreements (client_id, work_id, kind, title, body, style_id, template_id, signature_required, created_by_id,
			duplicated_from_id, amount_cents, cadence, deposit_percent, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			d.ClientID, nullID(d.WorkID), d.Kind, d.Title, d.Body, nullID(d.StyleID), nullID(d.TemplateID), d.SignatureRequired, nullID(d.CreatedByID),
			nullID(d.DuplicatedFromID), amount, nullStr(d.Cadence), nullID(d.DepositPercent), t, t)
		if err != nil {
			return err
		}
		d.ID, _ = res.LastInsertId()
		return nil
	}
	res, err := api.Exec(ctx, `UPDATE agreements_agreements SET client_id = ?, work_id = ?, kind = ?, title = ?, body = ?, style_id = ?, signature_required = ?,
		amount_cents = ?, cadence = ?, deposit_percent = ?, updated_at = ? WHERE id = ? AND sent_at IS NULL`,
		d.ClientID, nullID(d.WorkID), d.Kind, d.Title, d.Body, nullID(d.StyleID), d.SignatureRequired, amount, nullStr(d.Cadence), nullID(d.DepositPercent), t, d.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return refused("It’s been sent, so it can’t change. Duplicate it to send a changed one.")
	}
	return nil
}

var tagPattern = regexp.MustCompile(`<[^>]*>`)

// plainText is HTML's words, in one line.
func plainText(s string) string {
	s = tagPattern.ReplaceAllString(strings.NewReplacer("</p>", "\n", "<br>", "\n", "</li>", "\n", "</h2>", "\n", "</h3>", "\n").Replace(s), " ")
	s = html.UnescapeString(s)
	var lines []string
	for l := range strings.SplitSeq(s, "\n") {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "\n")
}

// ---- handlers ----------------------------------------------------------------------

var list = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	where, args := []string{"1 = 1"}, []any{}
	kind := req.Query.Get("kind")
	if _, ok := kindLabels[kind]; ok {
		where, args = append(where, "kind = ?"), append(args, kind)
	} else {
		kind = ""
	}
	state := req.Query.Get("state")
	switch state {
	case "draft":
		where = append(where, "sent_at IS NULL")
	case "awaiting":
		where = append(where, "sent_at IS NOT NULL AND signature_required = 1 AND signed_at IS NULL AND declined_at IS NULL AND withdrawn_at IS NULL")
	case "sent":
		where = append(where, "sent_at IS NOT NULL AND signature_required = 0 AND withdrawn_at IS NULL")
	case "signed":
		where = append(where, "signed_at IS NOT NULL")
	case "declined":
		where = append(where, "declined_at IS NOT NULL")
	case "withdrawn":
		where = append(where, "withdrawn_at IS NOT NULL")
	default:
		state = ""
	}
	if id, _ := strconv.ParseInt(req.Query.Get("client_id"), 10, 64); id > 0 {
		where, args = append(where, "client_id = ?"), append(args, id)
	}
	if w := req.Query.Get("work"); w != "" {
		work, err := findWork(ctx, api, w)
		if err != nil {
			return nil, err
		}
		id, _ := num(work["id"])
		where, args = append(where, "work_id = ?"), append(args, id)
	}
	found, err := docs(ctx, api, strings.Join(where, " AND ")+` ORDER BY created_at DESC, id DESC LIMIT 500`, args...)
	if err != nil {
		return nil, err
	}
	r, err := loadRefs(ctx, api, found)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(found))
	for _, d := range found {
		out = append(out, docJSON(d, r))
	}
	counts := map[string]int{}
	rows, err := api.Query(ctx, `SELECT CASE WHEN signed_at IS NOT NULL THEN 'signed' WHEN declined_at IS NOT NULL THEN 'declined' WHEN withdrawn_at IS NOT NULL THEN 'withdrawn'
		WHEN sent_at IS NOT NULL AND signature_required = 1 THEN 'awaiting' WHEN sent_at IS NOT NULL THEN 'sent' ELSE 'draft' END, count(*) FROM agreements_agreements GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	if err := scanCounts(rows, counts); err != nil {
		return nil, err
	}
	summary := fmt.Sprintf("%d %s", len(out), plural(len(out), "agreement", "agreements"))
	if kind != "" {
		summary += " (" + strings.ToLower(kindLabels[kind]) + "s)"
	}
	if state != "" {
		summary += ", " + strings.ToLower(stateLabels[state])
	}
	can := req.Actor != nil && req.Actor.Can(templatesPerm)
	return map[string]any{"summary": summary, "agreements": out, "counts": counts, "kinds": kindOptions(),
		"states": options(states, stateLabels), "can_manage_templates": can}, nil
})

func scanCounts(rows *sql.Rows, into map[string]int) error {
	defer rows.Close()
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return err
		}
		into[k] = n
	}
	return rows.Err()
}

var show = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	return docAnswer(ctx, api, id, http.StatusOK, "")
})

var create = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	in, err := body(req, "agreement")
	if err != nil {
		return nil, err
	}
	d := &Doc{Kind: "agreement", SignatureRequired: true, CreatedByID: callerID(req)}
	work, err := findWork(ctx, api, firstOf(in, "work", "work_id", "ref"))
	if err != nil {
		return nil, err
	}
	clientID, _ := num(in["client_id"])
	if work != nil {
		d.Work = work
		d.WorkID, _ = num(work["id"])
		workClient, _ := num(mapOf(work["client"])["id"])
		if clientID != 0 && clientID != workClient {
			return nil, invalidField("work", "belongs to another client")
		}
		clientID = workClient
	}
	if clientID == 0 {
		return nil, invalidField("client_id", "can't be blank")
	}
	clients, err := api.Records(ctx, plugin.Query{Type: "Client", ID: clientID})
	if err != nil {
		return nil, err
	}
	if len(clients) == 0 {
		return nil, invalidField("client_id", "isn’t a client here")
	}
	d.ClientID, d.Client = clientID, clients[0]
	values, err := placeholderValues(ctx, api, d.Client, d.Work)
	if err != nil {
		return nil, err
	}
	if tid, _ := num(in["template_id"]); tid != 0 {
		t, err := templateByID(ctx, api, tid)
		if err != nil {
			return nil, err
		}
		d.TemplateID, d.Kind, d.StyleID, d.SignatureRequired = t.ID, t.Kind, t.StyleID, t.SignatureRequired
		d.Title = strings.Join(strings.Fields(fill(t.Title, values, false)), " ")
		if d.Title == "" {
			d.Title = t.Name
		}
		d.Body = api.RichText(fill(t.Body, values, true)).HTML
	}
	if err := apply(ctx, api, d, in, values); err != nil {
		return nil, err
	}
	if err := save(ctx, api, d); err != nil {
		return nil, err
	}
	return docAnswer(ctx, api, d.ID, http.StatusCreated, fmt.Sprintf("Wrote a draft %s for %s: %s. It goes nowhere until it’s sent.",
		strings.ToLower(kindLabels[d.Kind]), d.clientName(), d.Title))
})

func firstOf(in map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := in[k]; ok && str(v) != "" {
			return v
		}
	}
	return nil
}

func mapOf(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

var update = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	d, err := docByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	if d.State() != "draft" {
		return nil, refused("It’s been sent, so it can’t change. Duplicate it to send a changed one.")
	}
	in, err := body(req, "agreement")
	if err != nil {
		return nil, err
	}
	if _, ok := in["work"]; ok {
		work, err := findWork(ctx, api, in["work"])
		if err != nil {
			return nil, err
		}
		if work == nil {
			d.Work, d.WorkID = nil, 0
		} else {
			if wc, _ := num(mapOf(work["client"])["id"]); wc != d.ClientID {
				return nil, invalidField("work", "belongs to another client")
			}
			d.Work = work
			d.WorkID, _ = num(work["id"])
		}
	}
	values, err := placeholderValues(ctx, api, d.Client, d.Work)
	if err != nil {
		return nil, err
	}
	if err := apply(ctx, api, d, in, values); err != nil {
		return nil, err
	}
	if err := save(ctx, api, d); err != nil {
		return nil, err
	}
	return docAnswer(ctx, api, d.ID, http.StatusOK, "Saved the draft.")
})

var destroy = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	d, err := docByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	if d.State() != "draft" {
		return nil, refused("Only a draft can be deleted: a sent one is kept for the record.")
	}
	if callerID(req) != d.CreatedByID && !req.Actor.Can("delete_records") {
		return nil, forbidden("Only whoever wrote it, or someone who may delete records, can delete this draft.")
	}
	if _, err := api.Exec(ctx, `DELETE FROM agreements_agreements WHERE id = ? AND sent_at IS NULL`, d.ID); err != nil {
		return nil, err
	}
	return map[string]any{"summary": "Deleted the draft " + d.Title + "."}, nil
})

var duplicate = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	d, err := docByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	c := &Doc{ClientID: d.ClientID, WorkID: d.WorkID, Client: d.Client, Work: d.Work, Kind: d.Kind, StyleID: d.StyleID, TemplateID: d.TemplateID,
		SignatureRequired: d.SignatureRequired, Title: d.Title, Body: d.HTML(), CreatedByID: callerID(req), DuplicatedFromID: d.ID,
		HasPrice: d.HasPrice, AmountCents: d.AmountCents, Cadence: d.Cadence, DepositPercent: d.DepositPercent}
	if err := save(ctx, api, c); err != nil {
		return nil, err
	}
	return docAnswer(ctx, api, c.ID, http.StatusCreated, "Copied it into a new draft. Change it, then send it.")
})

// ---- sending -------------------------------------------------------------------------

var send = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	d, err := docByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	in, err := body(req, "")
	if err != nil {
		return nil, err
	}
	if d.State() != "draft" {
		return nil, refused("It’s already been sent. Duplicate it to send a changed one.")
	}
	if strings.TrimSpace(plainText(d.Body)) == "" {
		return nil, refused("Write something first: it has no text.")
	}
	if d.Work != nil && d.HasPrice {
		if err := apply(ctx, api, d, map[string]any{}, nil); err != nil {
			return nil, err
		}
	}
	allowed, err := possibleRecipients(ctx, api, d)
	if err != nil {
		return nil, err
	}
	var chosen []map[string]any
	want := idsOf(in["contact_ids"])
	for _, c := range allowed {
		cid, _ := num(c["id"])
		if len(want) == 0 || slices.Contains(want, cid) {
			chosen = append(chosen, c)
		}
	}
	if len(chosen) == 0 {
		who := " with an email address"
		if d.SignatureRequired {
			who = " who can approve, with an email address"
		}
		return nil, refused("Pick at least one " + d.clientName() + " contact" + who + ".")
	}
	s, err := look(ctx, api, d.StyleID)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(d.Body))
	at := now()
	d.SentAt, d.SentByID, d.SentHTML, d.SentDigest, d.StyleID = at, callerID(req), d.Body, hex.EncodeToString(sum[:]), s.ID
	pdf, err := renderPDF(ctx, api, d, false)
	if err != nil {
		return nil, err
	}
	tokens := map[int64]string{}
	err = api.Tx(ctx, func(tx plugin.Querier) error {
		res, err := tx.Exec(ctx, `UPDATE agreements_agreements SET sent_at = ?, sent_by_id = ?, sent_html = ?, sent_digest = ?, style_id = ?, updated_at = ? WHERE id = ? AND sent_at IS NULL`,
			d.SentAt, nullID(d.SentByID), d.SentHTML, d.SentDigest, nullID(s.ID), at, d.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return refused("It’s already been sent.")
		}
		for _, c := range chosen {
			cid, _ := num(c["id"])
			tok := token()
			tokens[cid] = tok
			if _, err := tx.Exec(ctx, `INSERT INTO agreements_recipients (agreement_id, contact_id, token, sent_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)
				ON CONFLICT (agreement_id, contact_id) DO UPDATE SET token = excluded.token, sent_at = excluded.sent_at, updated_at = excluded.updated_at`,
				d.ID, cid, tok, at, at, at); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if _, err := api.Attach(ctx, "Agreements::Agreement", d.ID, "pdf", filename(d, false), "application/pdf", strings.NewReader(string(pdf))); err != nil {
		api.Log("pdf not kept: " + err.Error())
	}
	to := make([]string, 0, len(chosen))
	for _, c := range chosen {
		to = append(to, str(c["name"]))
	}
	_, _ = api.RecordEvent(ctx, plugin.Event{Record: d.Subject(), Kind: "agreements.sent",
		Payload: map[string]any{"agreement_id": d.ID, "title": d.Title, "kind": d.Kind, "to": to}})
	if err := api.Background("send "+strconv.FormatInt(d.ID, 10), func(ctx context.Context, api *plugin.API) {
		for _, c := range chosen {
			cid, _ := num(c["id"])
			if err := mailToSign(ctx, api, d, c, tokens[cid], pdf); err != nil {
				api.Log(fmt.Sprintf("agreement %d to %s: %v", d.ID, str(c["email"]), err))
			}
		}
	}); err != nil {
		api.Log("sending: " + err.Error())
	}
	return docAnswer(ctx, api, d.ID, http.StatusOK, fmt.Sprintf("Sent %q to %s, with its PDF and a link to %s.", d.Title, strings.Join(to, ", "),
		map[bool]string{true: "sign", false: "read it"}[d.SignatureRequired]))
})

func idsOf(v any) []int64 {
	var out []int64
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if n, ok := num(e); ok && n > 0 {
				out = append(out, n)
			}
		}
	case string:
		for p := range strings.SplitSeq(x, ",") {
			if n, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64); err == nil && n > 0 {
				out = append(out, n)
			}
		}
	case float64:
		out = append(out, int64(x))
	}
	return out
}

var withdraw = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	d, err := docByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	if s := d.State(); s != "awaiting" && s != "sent" {
		return nil, refused("Only a sent one nobody has signed can be withdrawn.")
	}
	res, err := api.Exec(ctx, `UPDATE agreements_agreements SET withdrawn_at = ?, withdrawn_by_id = ?, updated_at = ? WHERE id = ? AND signed_at IS NULL AND declined_at IS NULL AND withdrawn_at IS NULL`,
		now(), nullID(callerID(req)), now(), d.ID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, refused("It was answered a moment ago: look again.")
	}
	_, _ = api.RecordEvent(ctx, plugin.Event{Record: d.Subject(), Kind: "agreements.withdrawn", Payload: map[string]any{"agreement_id": d.ID, "title": d.Title}})
	return docAnswer(ctx, api, d.ID, http.StatusOK, "Withdrew it: its links no longer work.")
})

// recordSignature is a signature given another way (on paper, by email),
// recorded by staff with a note.
var recordSignature = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	d, err := docByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	in, err := body(req, "signature")
	if err != nil {
		return nil, err
	}
	if d.State() != "awaiting" {
		return nil, refused("It isn’t waiting for a signature.")
	}
	name, note := strings.Join(strings.Fields(str(in["name"])), " "), str(in["note"])
	if len([]rune(name)) < 2 {
		return nil, invalidField("name", "Give the name of who signed.")
	}
	if note == "" {
		return nil, invalidField("note", "Say how it was signed (on paper, by email…).")
	}
	contactID, _ := num(in["contact_id"])
	if contactID != 0 {
		c, err := api.Records(ctx, plugin.Query{Type: "Contact", ID: contactID})
		if err != nil {
			return nil, err
		}
		if len(c) == 0 || num64(mapOf(c[0]["client"])["id"]) != d.ClientID {
			return nil, invalidField("contact_id", "isn’t one of "+d.clientName()+"’s contacts")
		}
	}
	at := now()
	res, err := api.Exec(ctx, `UPDATE agreements_agreements SET signed_at = ?, signed_name = ?, signed_contact_id = ?, signed_method = 'recorded', signed_note = ?,
		recorded_by_id = ?, updated_at = ? WHERE id = ? AND signed_at IS NULL AND declined_at IS NULL AND withdrawn_at IS NULL`,
		at, name, nullID(contactID), note, nullID(callerID(req)), at, d.ID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, refused("It was answered a moment ago: look again.")
	}
	d, err = docByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	agreed := afterSigned(ctx, api, d, nil)
	summary := "Recorded the signature."
	if agreed != "" {
		summary += " " + agreed
	}
	return docAnswer(ctx, api, d.ID, http.StatusOK, summary)
})

func num64(v any) int64 {
	n, _ := num(v)
	return n
}

// afterSigned is what a signature sets going: the work approved at the
// price it was signed at, the signed PDF, the event, and the signed copy
// to both sides. A signature is never undone by any of it failing: what
// fails is kept on the document to see. It answers what happened to the
// work, in words.
func afterSigned(ctx context.Context, api *plugin.API, d *Doc, drawn []byte) string {
	said := ""
	if d.Work != nil && d.HasPrice {
		method := map[string]string{"link": "through their emailed link", "recorded": "on paper or by email, recorded by the team"}[d.SignedMethod]
		evidence := fmt.Sprintf("Signed %q (%s), %s, by %s %s.", d.Title, kindLabels[d.Kind], d.PriceText(), d.SignedName, method)
		if d.SignedNote != "" {
			evidence += " " + d.SignedNote
		}
		if d.SentDigest != "" {
			evidence += " Document fingerprint (SHA-256): " + d.SentDigest + "."
		}
		v, err := api.Agree(ctx, plugin.Agreed{Ref: str(d.Work["ref"]), Summary: d.Title, AmountCents: d.AmountCents, Cadence: d.Cadence,
			ContactID: d.SignedContactID, Name: d.SignedName, Evidence: evidence, IP: d.SignedIP, UserAgent: d.SignedUserAgent})
		if err != nil {
			msg := "The work wasn’t approved at its price: " + err.Error()
			if e, ok := errors.AsType[*answerError](err); ok {
				msg = "The work wasn’t approved at its price: " + e.msg
			}
			_, _ = api.Exec(ctx, `UPDATE agreements_agreements SET agree_error = ? WHERE id = ?`, msg, d.ID)
			d.AgreeError = msg
			said = msg
		} else {
			d.AgreedVersionID = num64(v["id"])
			_, _ = api.Exec(ctx, `UPDATE agreements_agreements SET agreed_version_id = ?, agree_error = NULL WHERE id = ?`, d.AgreedVersionID, d.ID)
			said = fmt.Sprintf("%s is approved at %s.", str(d.Work["ref"]), d.PriceText())
		}
	}
	if drawn != nil {
		if _, err := api.Attach(ctx, "Agreements::Agreement", d.ID, "signature_image", "signature.png", "image/png", strings.NewReader(string(drawn))); err != nil {
			api.Log("signature not kept: " + err.Error())
		}
	}
	signed, err := renderPDF(ctx, api, d, true)
	if err != nil {
		api.Log("signed pdf: " + err.Error())
	} else if _, err := api.Attach(ctx, "Agreements::Agreement", d.ID, "signed_pdf", filename(d, true), "application/pdf", strings.NewReader(string(signed))); err != nil {
		api.Log("signed pdf not kept: " + err.Error())
	}
	payload := map[string]any{"agreement_id": d.ID, "title": d.Title, "kind": d.Kind, "name": d.SignedName, "method": d.SignedMethod, "drawn": d.SignedKind == "drawn"}
	if d.HasPrice {
		payload["amount_cents"], payload["cadence"], payload["deposit_percent"] = d.AmountCents, nullStr(d.Cadence), d.DepositPercent
	}
	if d.AgreedVersionID != 0 {
		payload["agreement_version_id"] = d.AgreedVersionID
	}
	if _, err := api.RecordEvent(ctx, plugin.Event{Record: d.Subject(), Kind: "agreements.signed", Payload: payload}); err != nil {
		api.Log("signed event: " + err.Error())
	}
	if err := api.Background(fmt.Sprintf("signed %d", d.ID), func(ctx context.Context, api *plugin.API) {
		if err := mailSigned(ctx, api, d, signed); err != nil {
			api.Log(fmt.Sprintf("signed copy of %d: %v", d.ID, err))
		}
	}); err != nil {
		api.Log("signed copy: " + err.Error())
	}
	return said
}

// ---- files ---------------------------------------------------------------------------

func filename(d *Doc, signed bool) string {
	base := slug(d.clientName() + " " + d.Title)
	if len(base) > 80 {
		base = strings.Trim(base[:80], "-")
	}
	if signed {
		base += "-signed"
	}
	return base + ".pdf"
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	s = nonSlug.ReplaceAllString(strings.ToLower(s), "-")
	s = strings.Trim(s, "-")
	if s == "" {
		return "agreement"
	}
	return s
}

// storedFile is the newest file of the document's under name, or nil.
func storedFile(ctx context.Context, api *plugin.API, d *Doc, name string) ([]byte, error) {
	files, err := api.Attachments(ctx, "Agreements::Agreement", d.ID, name)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	f := files[len(files)-1]
	rc, _, err := api.OpenFile(ctx, "Agreements::Agreement", d.ID, f.ID)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// signaturePNG is the drawn signature, when it was drawn.
func signaturePNG(ctx context.Context, api *plugin.API, d *Doc) ([]byte, error) {
	if d.SignedKind != "drawn" {
		return nil, nil
	}
	return storedFile(ctx, api, d, "signature_image")
}

// documentPDF is the PDF as it stands: kept once sent (and once signed),
// made the first time someone asks for one that has none (one from the
// Rails plugin's 1.x); a draft's is a preview, made each time.
func documentPDF(ctx context.Context, api *plugin.API, req *plugin.Request) (*plugin.Response, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return answer(err)
	}
	d, err := docByID(ctx, api, id)
	if err != nil {
		return answer(err)
	}
	pdf, err := pdfFor(ctx, api, d)
	if err != nil {
		return answer(err)
	}
	return pdfResponse(pdf, filename(d, d.SignedAt != "")), nil
}

func pdfFor(ctx context.Context, api *plugin.API, d *Doc) ([]byte, error) {
	switch {
	case d.SignedAt != "":
		if b, err := storedFile(ctx, api, d, "signed_pdf"); err != nil || b != nil {
			return b, err
		}
		b, err := renderPDF(ctx, api, d, true)
		if err == nil {
			_, _ = api.Attach(ctx, "Agreements::Agreement", d.ID, "signed_pdf", filename(d, true), "application/pdf", strings.NewReader(string(b)))
		}
		return b, err
	case d.SentAt != "":
		if b, err := storedFile(ctx, api, d, "pdf"); err != nil || b != nil {
			return b, err
		}
		b, err := renderPDF(ctx, api, d, false)
		if err == nil {
			_, _ = api.Attach(ctx, "Agreements::Agreement", d.ID, "pdf", filename(d, false), "application/pdf", strings.NewReader(string(b)))
		}
		return b, err
	}
	return renderPDF(ctx, api, d, false)
}

func pdfResponse(pdf []byte, name string) *plugin.Response {
	return &plugin.Response{Status: http.StatusOK, Body: pdf, Headers: map[string]string{
		"Content-Type":        "application/pdf",
		"Content-Disposition": fmt.Sprintf("inline; filename=%q", name),
		"Cache-Control":       "private, no-store",
	}}
}
