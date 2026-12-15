// Package agreements is Agreements: the documents a business sends its
// clients (proposals, contracts, work orders, change orders, agreements and
// letters) on a client or one of its pieces of work, ported from the Rails
// plugin (github.com/Martin-Business-Consultants/runwell-agreements), whose
// tables it keeps so a Rails install's documents carry over.
//
// Each starts from a template (its words, copied and reworked as you like)
// and is drawn in a look (a style: layout, colour, font, logo, header and
// footer lines, custom CSS). Sending freezes it (the HTML as sent, its
// SHA-256, a PDF) and emails the client's people the PDF and a link to read
// it and, when it asks for one, sign it by typing or drawing a signature, or
// decline saying what to change. A signed PDF goes back to both sides.
//
// Unlike the Rails plugin, a document can carry a price (an amount, how
// often, a deposit): signed on a piece of work, it approves that work at
// that price through the core (Agree), so what the client signed is what
// invoicing bills. Without a piece of work or a price, a yes is recorded,
// nothing more.
package agreements

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// Key is the plugin's key.
const Key = "agreements"

// Permissions: sending, withdrawing and recording a signature are the
// core's send_agreements; templates and looks are the plugin's own.
const (
	sendPerm      = "send_agreements"
	templatesPerm = Key + ":manage_templates"
)

// schema is the Rails plugin's tables as its 2.0 migration left them
// (an agreement on a client and, by work_id, one of its engagements), and
// what the Go plugin adds: a price, and each recipient's link token.
const schema = `
CREATE TABLE IF NOT EXISTS agreements_agreements (
	id integer PRIMARY KEY AUTOINCREMENT NOT NULL,
	work_id integer,
	client_id integer,
	kind varchar DEFAULT 'agreement' NOT NULL,
	title varchar NOT NULL,
	body text,
	style_id integer,
	template_id integer,
	signature_required boolean DEFAULT 1 NOT NULL,
	created_by_id integer,
	sent_at datetime(6),
	sent_by_id integer,
	sent_html text,
	sent_digest varchar,
	withdrawn_at datetime(6),
	withdrawn_by_id integer,
	signed_at datetime(6),
	signed_name varchar,
	signed_contact_id integer,
	signed_ip varchar,
	signed_user_agent varchar,
	signed_method varchar,
	signed_kind varchar,
	signed_note text,
	recorded_by_id integer,
	declined_at datetime(6),
	declined_contact_id integer,
	declined_reason text,
	duplicated_from_id integer,
	imported_version_id integer,
	created_at datetime(6) NOT NULL,
	updated_at datetime(6) NOT NULL
);
CREATE INDEX IF NOT EXISTS index_agreements_agreements_on_work_id ON agreements_agreements (work_id);
CREATE INDEX IF NOT EXISTS index_agreements_agreements_on_client_id ON agreements_agreements (client_id);
ALTER TABLE agreements_agreements ADD COLUMN amount_cents integer;
ALTER TABLE agreements_agreements ADD COLUMN cadence varchar;
ALTER TABLE agreements_agreements ADD COLUMN deposit_percent integer;
ALTER TABLE agreements_agreements ADD COLUMN agreed_version_id integer;
ALTER TABLE agreements_agreements ADD COLUMN agree_error text;
CREATE TABLE IF NOT EXISTS agreements_recipients (
	id integer PRIMARY KEY AUTOINCREMENT NOT NULL,
	agreement_id integer NOT NULL,
	contact_id integer NOT NULL,
	sent_at datetime(6),
	opened_at datetime(6),
	created_at datetime(6) NOT NULL,
	updated_at datetime(6) NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS index_agreements_recipients_on_agreement_id_and_contact_id ON agreements_recipients (agreement_id, contact_id);
ALTER TABLE agreements_recipients ADD COLUMN token varchar;
CREATE UNIQUE INDEX IF NOT EXISTS index_agreements_recipients_on_token ON agreements_recipients (token);
CREATE TABLE IF NOT EXISTS agreements_styles (
	id integer PRIMARY KEY AUTOINCREMENT NOT NULL,
	name varchar NOT NULL,
	layout varchar DEFAULT 'classic' NOT NULL,
	accent_color varchar DEFAULT '#3B47C4' NOT NULL,
	font varchar DEFAULT 'sans' NOT NULL,
	logo_position varchar DEFAULT 'left' NOT NULL,
	header_text varchar,
	footer_text varchar,
	custom_css text,
	"default" boolean DEFAULT 0 NOT NULL,
	copied_from_id integer,
	archived_at datetime(6),
	created_at datetime(6) NOT NULL,
	updated_at datetime(6) NOT NULL
);
CREATE TABLE IF NOT EXISTS agreements_templates (
	id integer PRIMARY KEY AUTOINCREMENT NOT NULL,
	name varchar NOT NULL,
	kind varchar DEFAULT 'agreement' NOT NULL,
	description varchar,
	title varchar NOT NULL,
	body text,
	style_id integer,
	signature_required boolean DEFAULT 1 NOT NULL,
	copied_from_id integer,
	created_by_id integer,
	archived_at datetime(6),
	created_at datetime(6) NOT NULL,
	updated_at datetime(6) NOT NULL
);
`

// Module is the plugin, compiled in.
func Module() *plugin.Module {
	idParam := param("id", "integer", "The document's id.", true)
	tplID := param("id", "integer", "The template's id.", true)
	styleID := param("id", "integer", "The look's id.", true)
	return &plugin.Module{
		Manifest: plugin.Manifest{
			Key:         Key,
			Name:        "Agreements",
			Version:     "2.1.0",
			Author:      "Runwell",
			Homepage:    "https://github.com/Martin-Business-Consultants/runwell-agreements",
			Description: "Proposals, contracts, work orders and letters for your clients, from templates you copy and rework, in looks of your own, sent as a PDF and signed by typed or drawn signature. Signed with a price, it approves the work at that price.",
			Permissions: plugin.Grants{Tables: true, RecordsRead: true, RecordsWrite: true, Mail: true, Files: true},
			Capabilities: []plugin.Capability{
				{Key: templatesPerm, Label: "Change agreement templates and looks", Roles: []string{"owner", "manager"}},
			},
			Schema: schema,
			Routes: []plugin.Route{
				staff("GET", "/documents", "list", "", &plugin.Tool{Name: "list_agreements", Title: "List agreements: proposals, contracts, work orders…",
					Description: "Each with its kind, client, piece of work, price, state (draft, awaiting signature, sent, signed, declined, withdrawn) and who signed. Filter by kind, state, client_id or work (a ref like WO-12).",
					Query: []plugin.ToolParam{
						param("kind", "", "proposal, contract, work_order, change_order, agreement or letter.", false),
						param("state", "", "draft, awaiting, sent, signed, declined or withdrawn.", false),
						param("client_id", "integer", "Only this client's.", false),
						param("work", "", "Only this piece of work's: its ref (WO-12) or id.", false),
					}}),
				staff("GET", "/documents/{id}", "show", "", &plugin.Tool{Name: "show_agreement", Title: "Show an agreement",
					Description: "Its title, text (body is the HTML, to change a draft with update_agreement), kind, look, price, state, who it was sent to, and the signature or the reason it was declined.",
					Query:       []plugin.ToolParam{idParam}}),
				staff("POST", "/documents", "create", "", &plugin.Tool{Name: "create_agreement", Title: "Write a draft agreement, proposal, contract or work order",
					Description: "On a client (client_id) or one of its pieces of work (work: a ref like P-3). template_id starts it from a template (list_agreement_templates, show_agreement_template); title and body then override it. Placeholders ({{client}}, {{work}}, {{contact}}, {{today}}, {{business}}, {{description}}, {{sections}}) in either are filled in. body is HTML. " +
						"The price goes in amount_cents, cadence and deposit_percent, never only in the text: the document shows it, and once signed on a piece of work it approves the work at that price (what invoicing bills). " +
						"From call notes: find or create the client (create_client) and, when it's about one, the piece of work; pick the template (the person's standard one for the kind, from list_agreement_templates) and read it (show_agreement_template); write body by keeping the template's headings and order and its voice, filled with what the notes say: the client's goals, what we'll do, timing. Don't invent prices, dates or promises the notes don't give: leave the template's [brackets] for the person to fill. " +
						"It stays a draft: tell the person what's in it and give them its url to review, then send it with send_agreement_document once they agree.",
					Wrap:   "agreement",
					Body:   `{client_id (required unless work), work (a ref like WO-12, or its id), kind: proposal|contract|work_order|change_order|agreement|letter, title, body (HTML), style_id, signature_required (false sends it to read only), amount_cents (the price: a service's per period), cadence (weekly|monthly|quarterly for a service; leave out for one price), deposit_percent (of a one-off price, due on signing)}`,
					Params: []plugin.ToolParam{param("template_id", "integer", "The template to start from.", false)}}),
				staff("PATCH", "/documents/{id}", "update", "", &plugin.Tool{Name: "update_agreement", Title: "Change a draft agreement",
					Description: "Only a draft changes; a sent one is frozen (duplicate it instead). Fields left out stay as they are.",
					Query:       []plugin.ToolParam{idParam},
					Wrap:        "agreement",
					Body:        `{title, body (HTML), kind, work (a ref, or "" for the client's own), style_id, signature_required, amount_cents (null for no price), cadence, deposit_percent}`}),
				staff("DELETE", "/documents/{id}", "destroy", "", &plugin.Tool{Name: "delete_agreement", Title: "Delete a draft agreement",
					Description: "Only drafts can be deleted, by whoever wrote it or someone who may delete records.",
					Query:       []plugin.ToolParam{idParam}}),
				staff("POST", "/documents/{id}/duplicate", "duplicate", "", &plugin.Tool{Name: "duplicate_agreement", Title: "Copy an agreement into a new draft",
					Description: "The way to change a sent agreement, or to start from one you like: copy it, edit the draft, send that.",
					Query:       []plugin.ToolParam{idParam}}),
				staff("POST", "/documents/{id}/send", "send", sendPerm, &plugin.Tool{Name: "send_agreement_document", Title: "Send an agreement to the client",
					Description: "Freezes the draft, makes its PDF and emails it to the chosen contacts (contact_ids: the client's contacts with an email address, who can approve when it asks for a signature; blank means all of them), each with a link to read it and sign by typing or drawing their signature. (send_agreement is the core's, for agreement versions.)",
					Query:       []plugin.ToolParam{idParam},
					Params: []plugin.ToolParam{
						param("contact_ids", "array", "The contacts to send it to; blank for all who may get it.", false),
					},
					Confirm: "Emails the agreement, with its PDF and a link to sign, to the client's contacts (show_agreement lists who: possible_recipients) and freezes it."}),
				staff("POST", "/documents/{id}/withdraw", "withdraw", sendPerm, &plugin.Tool{Name: "withdraw_agreement", Title: "Withdraw a sent agreement",
					Description: "Only one still waiting for a signature, or sent to read. Its links stop working; duplicate it to send a changed one.",
					Query:       []plugin.ToolParam{idParam}}),
				staff("POST", "/documents/{id}/signature", "recordSignature", sendPerm, &plugin.Tool{Name: "record_agreement_signature", Title: "Record a signature given another way",
					Description: "For an agreement signed on paper or by email: name is who signed, note how (required), contact_id the client contact if one of them. With a price on a piece of work, it approves the work at that price, as signing online does.",
					Query:       []plugin.ToolParam{idParam},
					Wrap:        "signature", Body: `{name (required), note (required: how it was signed), contact_id}`}),
				staff("GET", "/documents/{id}/pdf", "pdf", "", nil),

				staff("GET", "/templates", "templates", "", &plugin.Tool{Name: "list_agreement_templates", Title: "List agreement templates",
					Description: "The templates a document can start from (create_agreement's template_id): name, what it's for, kind, title, look, whether it asks for a signature, and the placeholders their text may use. archived: true lists archived ones instead.",
					Query:       []plugin.ToolParam{param("archived", "boolean", "List archived templates instead.", false)}}),
				staff("GET", "/templates/{id}", "template", "", &plugin.Tool{Name: "show_agreement_template", Title: "Show an agreement template",
					Description: "Its words (body, HTML with placeholders), title, kind, look and whether it asks for a signature: read it before writing a document from it.",
					Query:       []plugin.ToolParam{tplID}}),
				staff("POST", "/templates", "createTemplate", templatesPerm, &plugin.Tool{Name: "create_agreement_template", Title: "Write an agreement template",
					Description: "name (what it's listed as), kind, title and body (HTML), with placeholders {{client}}, {{work}}, {{contact}}, {{today}}, {{business}}, {{description}}, {{sections}} filled in when a document starts from it. style_id its look.",
					Wrap:        "template", Body: `{name (required), kind, description, title (required), body (HTML), style_id, signature_required}`}),
				staff("PATCH", "/templates/{id}", "updateTemplate", templatesPerm, &plugin.Tool{Name: "update_agreement_template", Title: "Change an agreement template",
					Description: "Changes what new documents start from; documents already started keep their own words.",
					Query:       []plugin.ToolParam{tplID},
					Wrap:        "template", Body: `{name, kind, description, title, body (HTML), style_id, signature_required}`}),
				staff("DELETE", "/templates/{id}", "deleteTemplate", templatesPerm, &plugin.Tool{Name: "delete_agreement_template", Title: "Delete an agreement template",
					Description: "Only one no document started from; archive it otherwise.",
					Query:       []plugin.ToolParam{tplID}}),
				staff("POST", "/templates/{id}/copy", "copyTemplate", templatesPerm, &plugin.Tool{Name: "copy_agreement_template", Title: "Copy an agreement template",
					Description: "A new template with the same kind, words and look, to change. name names the copy.",
					Query:       []plugin.ToolParam{tplID},
					Params:      []plugin.ToolParam{param("name", "", "The copy's name.", false)}}),
				staff("POST", "/templates/{id}/archive", "archiveTemplate", templatesPerm, &plugin.Tool{Name: "archive_agreement_template", Title: "Archive an agreement template",
					Description: "Takes it off the list new documents start from; documents already started keep their words.",
					Query:       []plugin.ToolParam{tplID}}),
				staff("DELETE", "/templates/{id}/archive", "restoreTemplate", templatesPerm, &plugin.Tool{Name: "restore_agreement_template", Title: "Restore an archived agreement template",
					Query: []plugin.ToolParam{tplID}}),

				staff("GET", "/styles", "styles", "", &plugin.Tool{Name: "list_agreement_styles", Title: "List agreement looks",
					Description: "The looks a document or template can use (style_id): name, layout, accent colour, font, logo position, header and footer lines, whether it's the default."}),
				staff("POST", "/styles", "createStyle", templatesPerm, &plugin.Tool{Name: "create_agreement_style", Title: "Make an agreement look",
					Description: "layout: classic, modern or minimal; accent_color like #3b47c4; font: sans or serif; logo_position: left, center or right; header_text (a line under the logo: an address) and footer_text (every page's foot); custom_css (CSS for the page only, scoped to the document; the PDF follows the other settings). default: true makes it the default for new documents.",
					Wrap:        "style", Body: `{name (required), layout, accent_color, font, logo_position, header_text, footer_text, custom_css, default}`}),
				staff("PATCH", "/styles/{id}", "updateStyle", templatesPerm, &plugin.Tool{Name: "update_agreement_style", Title: "Change an agreement look",
					Description: "Drafts and new documents follow it at once; a sent document keeps the PDF it was sent with.",
					Query:       []plugin.ToolParam{styleID},
					Wrap:        "style", Body: `{name, layout, accent_color, font, logo_position, header_text, footer_text, custom_css, default}`}),
				staff("DELETE", "/styles/{id}", "deleteStyle", templatesPerm, &plugin.Tool{Name: "delete_agreement_style", Title: "Delete an agreement look",
					Description: "Only one no document or template uses, and never the default; archive it otherwise.",
					Query:       []plugin.ToolParam{styleID}}),
				staff("POST", "/styles/{id}/copy", "copyStyle", templatesPerm, &plugin.Tool{Name: "copy_agreement_style", Title: "Copy an agreement look",
					Description: "A new look with the same settings, to change. name names the copy.",
					Query:       []plugin.ToolParam{styleID},
					Params:      []plugin.ToolParam{param("name", "", "The copy's name.", false)}}),
				staff("POST", "/styles/{id}/archive", "archiveStyle", templatesPerm, &plugin.Tool{Name: "archive_agreement_style", Title: "Archive an agreement look",
					Description: "Not the default. Documents and templates using it keep it.",
					Query:       []plugin.ToolParam{styleID}}),
				staff("DELETE", "/styles/{id}/archive", "restoreStyle", templatesPerm, &plugin.Tool{Name: "restore_agreement_style", Title: "Restore an archived agreement look",
					Query: []plugin.ToolParam{styleID}}),
				staff("GET", "/styles/{id}/preview", "previewStyle", "", nil),

				// The client's emailed link, opened without signing in: a token, never an id.
				{Method: "GET", Path: "/sign/{token}", Export: "signing", Public: true},
				{Method: "GET", Path: "/sign/{token}/pdf", Export: "signingPDF", Public: true},
				{Method: "POST", Path: "/sign/{token}", Export: "sign", Public: true, MaxBody: 1 << 20},
				{Method: "POST", Path: "/sign/{token}/decline", Export: "decline", Public: true},
			},
			Nav: &plugin.NavPage{Label: "Proposals", Path: "/agreements", Icon: "file-pen-line"},
		},
		Handlers: map[string]plugin.Handler{
			"list": list, "show": show, "create": create, "update": update, "destroy": destroy, "duplicate": duplicate,
			"send": send, "withdraw": withdraw, "recordSignature": recordSignature, "pdf": documentPDF,
			"templates": templates, "template": showTemplate, "createTemplate": createTemplate, "updateTemplate": updateTemplate,
			"deleteTemplate": deleteTemplate, "copyTemplate": copyTemplate, "archiveTemplate": archiveTemplate, "restoreTemplate": restoreTemplate,
			"styles": styles, "createStyle": createStyle, "updateStyle": updateStyle, "deleteStyle": deleteStyle,
			"copyStyle": copyStyle, "archiveStyle": archiveStyle, "restoreStyle": restoreStyle, "previewStyle": previewStyle,
			"signing": signing, "signingPDF": signingPDF, "sign": sign, "decline": decline,
		},
	}
}

func staff(method, path, export, capability string, tool *plugin.Tool) plugin.Route {
	return plugin.Route{Method: method, Path: path, Export: export, Capability: capability, Tool: tool}
}

func param(name, typ, description string, required bool) plugin.ToolParam {
	return plugin.ToolParam{Name: name, Type: typ, Description: description, Required: required}
}

// ---- small things ---------------------------------------------------------------

func now() string { return time.Now().UTC().Format("2006-01-02 15:04:05.000000") }

// zone is where dates are said: the client's, else the install's.
func zone(ctx context.Context, api *plugin.API, clientTZ string) *time.Location {
	if clientTZ != "" {
		if loc, err := time.LoadLocation(clientTZ); err == nil {
			return loc
		}
	}
	if site, err := api.Site(ctx); err == nil && site.Location != nil {
		return site.Location
	}
	return time.UTC
}

// parseTime reads a timestamp as SQLite keeps it.
func parseTime(s string) time.Time {
	for _, layout := range []string{"2006-01-02 15:04:05.999999", time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05.999999"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// iso is a stored timestamp as JSON shows them, or nil.
func iso(s string) any {
	if s == "" {
		return nil
	}
	if t := parseTime(s); !t.IsZero() {
		return t.Format(time.RFC3339)
	}
	return s
}

func money(cents int64) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	whole := strconv.FormatInt(cents/100, 10)
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return fmt.Sprintf("%s$%s.%02d", sign, b.String(), cents%100)
}

func token() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func intParam(req *plugin.Request, name string) (int64, error) {
	s := req.Params[name]
	if s == "" {
		s = req.Query.Get(name)
	}
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0, notFound("that")
	}
	return id, nil
}

// body is the request's JSON object; with wrap, what's under it (fields
// beside it fill in what it lacks, as Rails params nest).
func body(req *plugin.Request, wrap string) (map[string]any, error) {
	out := map[string]any{}
	if len(strings.TrimSpace(string(req.Body))) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(req.Body, &out); err != nil {
		return nil, badRequest("The body isn't JSON.")
	}
	if wrap != "" {
		if inner, ok := out[wrap].(map[string]any); ok {
			for k, v := range out {
				if k != wrap {
					if _, has := inner[k]; !has {
						inner[k] = v
					}
				}
			}
			return inner, nil
		}
	}
	return out, nil
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

func num(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		return int64(x), true
	case int64:
		return x, true
	case int:
		return int64(x), true
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n, err == nil
	}
	return 0, false
}

func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x == "true" || x == "1"
	case float64:
		return x != 0
	}
	return false
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// ---- answers -------------------------------------------------------------------

// answerError is an error the caller should see, as the core answers them.
type answerError struct {
	status int
	code   string
	msg    string
	errors map[string][]string
}

func (e *answerError) Error() string { return e.msg }

func notFound(what string) error {
	return &answerError{status: http.StatusNotFound, code: "not_found", msg: "Couldn't find " + what + "."}
}
func badRequest(msg string) error {
	return &answerError{status: http.StatusBadRequest, code: "bad_request", msg: msg}
}
func refused(msg string) error {
	return &answerError{status: http.StatusConflict, code: "refused", msg: msg}
}
func forbidden(msg string) error {
	return &answerError{status: http.StatusForbidden, code: "forbidden", msg: msg}
}

// invalid is a 422 with the fields' messages, the Rails way.
type fieldErrors map[string][]string

func (f fieldErrors) add(field, msg string) { f[field] = append(f[field], msg) }

func (f fieldErrors) err() error {
	if len(f) == 0 {
		return nil
	}
	return &answerError{status: http.StatusUnprocessableEntity, code: "invalid", msg: "Check the highlighted fields.", errors: f}
}

func answer(err error) (*plugin.Response, error) {
	if e, ok := errors.AsType[*answerError](err); ok {
		b := map[string]any{"error": e.code, "message": e.msg}
		if e.errors != nil {
			b["errors"] = e.errors
		}
		return plugin.JSON(e.status, b), nil
	}
	if res := plugin.Answer(err); res != nil {
		return res, nil
	}
	return nil, err
}

// handler wraps a handler so the errors it means for the caller answer them.
func handler(fn func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error)) plugin.Handler {
	return func(ctx context.Context, api *plugin.API, req *plugin.Request) (*plugin.Response, error) {
		out, err := fn(ctx, api, req)
		if err != nil {
			return answer(err)
		}
		if res, ok := out.(*plugin.Response); ok {
			return res, nil
		}
		return plugin.JSON(http.StatusOK, out), nil
	}
}
