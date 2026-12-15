// Package invoicing is Invoicing: simple invoices made and sent from Runwell,
// kept in QuickBooks. Runwell drafts each invoice when it's due (a service's
// amount at the start of each period, fixed-price work in full, as a
// deposit, or what's left when it closes); someone reviews the drafts and
// sends them with one click (or an agent does). Sending posts the invoice to
// QuickBooks (its number, its books, its pay page through QuickBooks
// Payments) and emails the client Runwell's own invoice: a short email with
// a link to a page they can pay from, print or save. The hourly sync reads
// what's been paid back from QuickBooks.
//
// What it bills is what the client agreed (the engagement's approved
// agreement: fixed scope's total, or a service's amount per period), unless
// someone sets another price on the engagement's Invoices tab, or another
// plugin bills it by usage (Ads: each final month's ad fee, usage.go).
//
// The QuickBooks side follows the Rails plugin
// (github.com/Martin-Business-Consultants/runwell-quickbooks): the install's
// own Intuit app, OAuth with rotating refresh tokens, one product or service
// behind every line, and writes kept to a few named calls (create a
// customer, create an invoice). Nothing here deletes or voids in the books:
// a sent invoice is voided in QuickBooks, and the sync sees it.
//
// It reads Runwell through the plugin API alone (metrics for what's agreed,
// records for clients, contacts and engagements) and keeps its invoices in
// its own tables. With it off, Runwell is as it was.
package invoicing

import (
	"context"
	"crypto/rand"
	"database/sql"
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
const Key = "invoicing"

// manage is the permission to see and send invoices.
const manage = Key + ":manage"

// Intuit's hosts: the token endpoint, revoking, and the two API hosts.
const (
	intuitTokens  = "oauth.platform.intuit.com" //nolint:gosec // a host name, not a credential
	intuitRevoke  = "developer.api.intuit.com"
	qboProduction = "quickbooks.api.intuit.com"
	qboSandbox    = "sandbox-quickbooks.api.intuit.com"
)

const schema = `
CREATE TABLE IF NOT EXISTS "invoicing_settings" ("key" varchar PRIMARY KEY NOT NULL, "value" text NOT NULL, "updated_at" varchar NOT NULL);
CREATE TABLE IF NOT EXISTS "invoicing_customers" ("client_id" integer PRIMARY KEY NOT NULL, "qbo_id" varchar, "display_name" varchar, "contact_id" integer, "updated_at" varchar NOT NULL);
CREATE TABLE IF NOT EXISTS "invoicing_prices" ("engagement_id" integer PRIMARY KEY NOT NULL, "amount_cents" integer NOT NULL, "cadence" varchar, "set_by" varchar, "updated_at" varchar NOT NULL);
CREATE TABLE IF NOT EXISTS "invoicing_invoices" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "client_id" integer NOT NULL, "engagement_id" integer, "kind" varchar NOT NULL, "number" varchar, "issued_on" varchar, "due_on" varchar, "period_start" varchar, "period_end" varchar, "total_cents" integer DEFAULT 0 NOT NULL, "balance_cents" integer DEFAULT 0 NOT NULL, "contact_id" integer, "sent_to" varchar, "sent_at" varchar, "sent_by" varchar, "viewed_at" varchar, "paid_at" varchar, "voided_at" varchar, "discarded_at" varchar, "token" varchar NOT NULL, "qbo_id" varchar, "payment_link" varchar, "memo" text, "last_error" varchar, "created_by" varchar, "created_at" varchar NOT NULL, "updated_at" varchar NOT NULL);
CREATE INDEX IF NOT EXISTS "index_invoicing_invoices_on_client_id" ON "invoicing_invoices" ("client_id");
CREATE INDEX IF NOT EXISTS "index_invoicing_invoices_on_engagement_id" ON "invoicing_invoices" ("engagement_id");
CREATE UNIQUE INDEX IF NOT EXISTS "index_invoicing_invoices_on_token" ON "invoicing_invoices" ("token");
CREATE UNIQUE INDEX IF NOT EXISTS "index_invoicing_invoices_on_period" ON "invoicing_invoices" ("engagement_id", "period_start");
CREATE TABLE IF NOT EXISTS "invoicing_lines" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "invoice_id" integer NOT NULL, "position" integer NOT NULL, "description" text NOT NULL, "amount_cents" integer NOT NULL);
CREATE INDEX IF NOT EXISTS "index_invoicing_lines_on_invoice_id" ON "invoicing_lines" ("invoice_id");
CREATE TABLE IF NOT EXISTS "invoicing_usage" ("engagement_id" integer PRIMARY KEY NOT NULL, "billed_by" varchar NOT NULL, "updated_at" varchar NOT NULL);
`

func param(name, typ, desc string, required bool) plugin.ToolParam {
	return plugin.ToolParam{Name: name, Type: typ, Description: desc, Required: required}
}

var idParam = param("id", "integer", "The invoice's id.", true)

// Module is the plugin, for the core to register.
func Module() *plugin.Module {
	staff := func(method, path, export string, tool *plugin.Tool) plugin.Route {
		return plugin.Route{Method: method, Path: path, Export: export, Capability: manage, Tool: tool}
	}
	return &plugin.Module{
		Manifest: plugin.Manifest{
			Key:         Key,
			Name:        "Invoicing",
			Version:     "0.1.0",
			Author:      "Runwell",
			Description: "Simple invoices drafted from what clients agreed, reviewed and sent from Runwell with a QuickBooks pay link, and kept in QuickBooks.",
			Permissions: plugin.Grants{
				Tables: true, RecordsRead: true, RecordsWrite: true, Metrics: true, Mail: true, Secrets: true,
				HTTP: []string{intuitTokens, intuitRevoke, qboProduction, qboSandbox},
			},
			Hooks: append([]string{"engagement.closed", "agreements.signed"}, usageHooks...),
			Capabilities: []plugin.Capability{
				{Key: manage, Label: "See and send invoices", Roles: []string{"owner", "manager"}},
			},
			Schema: schema,
			Tasks: []plugin.TaskSpec{
				{Name: "draft", Every: "1h"},
				{Name: "sync", Every: "1h"},
			},
			Routes: []plugin.Route{
				staff("GET", "/invoices", "list", &plugin.Tool{Name: "list_invoices", Title: "List invoices",
					Description: "Drafts waiting to be sent, and what's been sent: open, overdue and paid. Amounts in cents beside formatted money.",
					Query: []plugin.ToolParam{
						param("status", "", "draft, open (sent, not yet paid; the default lists everything), overdue, paid or all.", false),
						param("client_id", "integer", "Only this client's.", false),
						param("engagement_id", "integer", "Only this engagement's.", false),
					}}),
				staff("GET", "/invoices/{id}", "show", &plugin.Tool{Name: "show_invoice", Title: "Show an invoice",
					Description: "Its lines, total, who it goes to, whether it's been sent, viewed and paid, and its QuickBooks number and pay link.",
					Query:       []plugin.ToolParam{idParam}}),
				staff("PATCH", "/invoices/{id}", "update", &plugin.Tool{Name: "update_invoice", Title: "Change a draft invoice",
					Description: "Only a draft. lines replaces every line: [{description, amount_cents}].",
					Query:       []plugin.ToolParam{idParam},
					Wrap:        "invoice", Body: `{lines: [{description, amount_cents}], due_on: YYYY-MM-DD, contact_id: who it's sent to, memo: a note printed on it}`}),
				staff("DELETE", "/invoices/{id}", "discard", &plugin.Tool{Name: "discard_invoice", Title: "Discard a draft invoice",
					Description: "Only a draft. A service's discarded draft isn't made again for that period.",
					Query:       []plugin.ToolParam{idParam}}),
				staff("POST", "/invoices/{id}/send", "send", &plugin.Tool{Name: "send_invoice", Title: "Send an invoice",
					Description: "Posts a draft to QuickBooks and emails it to its contact with the pay link. It reaches the client: preview first, then call again with confirm: true once the person agrees.",
					Query:       []plugin.ToolParam{idParam},
					Params:      []plugin.ToolParam{param("confirm", "boolean", "true to send; without it, answers what would be sent.", false)}}),
				staff("POST", "/invoices/{id}/email", "resend", &plugin.Tool{Name: "resend_invoice", Title: "Email a sent invoice again",
					Description: "Emails a sent invoice to its contact again (a reminder). It reaches the client: call with confirm: true once the person agrees.",
					Query:       []plugin.ToolParam{idParam},
					Params:      []plugin.ToolParam{param("confirm", "boolean", "true to send.", false)}}),
				staff("POST", "/invoices/send", "sendAll", &plugin.Tool{Name: "send_invoices", Title: "Send every draft invoice",
					Description: "Sends every draft that's ready (or the ids given), each posted to QuickBooks and emailed. It reaches clients: preview first, then call again with confirm: true once the person agrees.",
					Params: []plugin.ToolParam{
						param("ids", "array", "Only these drafts.", false),
						param("confirm", "boolean", "true to send; without it, answers what would be sent.", false),
					}}),
				staff("GET", "/engagements/{id}", "engagement", &plugin.Tool{Name: "show_engagement_billing", Title: "Show what an engagement bills",
					Description: "Its price (agreed, or set here), what's been invoiced and paid, what's left, and when a service's next invoice is drafted.",
					Query:       []plugin.ToolParam{param("id", "integer", "The engagement's id.", true)}}),
				staff("POST", "/engagements/{id}/invoices", "draft", &plugin.Tool{Name: "draft_invoice", Title: "Draft an invoice for fixed-price work",
					Description: "portion full: everything agreed not yet invoiced. deposit: percent (or amount_cents) of the price, first, before anything else is invoiced; the rest is drafted when the engagement closes. The draft waits for send_invoice.",
					Query:       []plugin.ToolParam{param("id", "integer", "The engagement's id.", true)},
					Wrap:        "invoice", Body: `{portion (required): full|deposit, percent, amount_cents}`}),
				staff("PUT", "/engagements/{id}/price", "setPrice", &plugin.Tool{Name: "set_invoice_price", Title: "Set what an engagement bills",
					Description: "Overrides what was agreed: amount_cents (fixed work's total, or a service's amount per period) and cadence (weekly, monthly or quarterly, for a service). clear: true goes back to what was agreed.",
					Query:       []plugin.ToolParam{param("id", "integer", "The engagement's id.", true)},
					Wrap:        "price", Body: `{amount_cents, cadence, clear: boolean}`}),
				staff("GET", "/clients/{id}", "client", &plugin.Tool{Name: "show_client_billing", Title: "Show a client's invoices",
					Description: "Their QuickBooks customer, who their invoices go to, and their invoices.",
					Query:       []plugin.ToolParam{param("id", "integer", "The client's id.", true)}}),
				staff("PATCH", "/clients/{id}", "updateClient", &plugin.Tool{Name: "update_client_billing", Title: "Choose who a client's invoices go to",
					Description: "contact_id: the contact their invoices are emailed to. qbo_id: the QuickBooks customer id to link them to (blank unlinks; sending links or makes one by name otherwise).",
					Query:       []plugin.ToolParam{param("id", "integer", "The client's id.", true)},
					Wrap:        "billing", Body: `{contact_id, qbo_id}`}),
				staff("GET", "/counts", "counts", nil),
				// Settings › Invoicing, and the QuickBooks connection (owners and
				// whoever manages settings).
				{Method: "GET", Path: "/settings", Export: "settings", Capability: "manage_settings"},
				{Method: "PATCH", Path: "/settings", Export: "saveSettings", Capability: "manage_settings"},
				{Method: "POST", Path: "/quickbooks/connect", Export: "connect", Capability: "manage_settings"},
				{Method: "GET", Path: "/quickbooks/callback", Export: "callback", Capability: "manage_settings"},
				{Method: "DELETE", Path: "/quickbooks", Export: "disconnect", Capability: "manage_settings"},
				{Method: "GET", Path: "/quickbooks/items", Export: "items", Capability: "manage_settings"},
				{Method: "POST", Path: "/sync", Export: "syncNow", Capability: manage},
				// The invoice a client opens from their email: anyone holding its link.
				{Method: "GET", Path: "/public/{token}", Export: "public", Public: true},
			},
			Nav: &plugin.NavPage{Label: "Invoices", Path: "/invoices", Icon: "receipt", Badge: "/counts"},
		},
		Handlers: map[string]plugin.Handler{
			"list": list, "show": show, "update": update, "discard": discard, "send": send, "resend": resend, "sendAll": sendAll,
			"engagement": engagementBilling, "draft": draftFixed, "setPrice": setPrice, "client": clientBilling, "updateClient": updateClientBilling,
			"counts": counts, "settings": showSettings, "saveSettings": saveSettings, "connect": connect, "callback": callback,
			"disconnect": disconnect, "items": items, "syncNow": syncNow, "public": publicInvoice,
		},
		Tasks:   map[string]plugin.Task{"draft": draftDue, "sync": syncPayments},
		OnEvent: onEvent,
	}
}

// ---- settings ----------------------------------------------------------------

// Settings are how invoices are made and sent.
type Settings struct {
	// TermsDays is how long a client has to pay: the due date is the issue
	// date plus this.
	TermsDays int `json:"terms_days"`
	// InvoiceDay is the day of the month a monthly or quarterly service's
	// invoice is drafted for (1–28); a weekly one is drafted each Monday.
	InvoiceDay int `json:"invoice_day"`
	// ReplyTo is where a client's reply to an invoice goes; blank: the
	// install's own address.
	ReplyTo string `json:"reply_to"`
	// Footer is printed at the foot of every invoice (how else to pay, a
	// thank-you).
	Footer string `json:"footer"`
}

func (s *Settings) normalize() {
	if s.TermsDays <= 0 {
		s.TermsDays = 15
	}
	s.TermsDays = min(s.TermsDays, 120)
	if s.InvoiceDay < 1 || s.InvoiceDay > 28 {
		s.InvoiceDay = 1
	}
}

// readSetting reads one of the plugin's settings into v; v stays as it was
// when there's none.
func readSetting(ctx context.Context, api *plugin.API, key string, v any) error {
	var raw string
	err := api.QueryRow(ctx, `SELECT value FROM invoicing_settings WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), v)
}

func writeSetting(ctx context.Context, api plugin.Querier, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = api.Exec(ctx, `INSERT INTO invoicing_settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, key, string(raw), now())
	return err
}

func loadSettings(ctx context.Context, api *plugin.API) (Settings, error) {
	var s Settings
	err := readSetting(ctx, api, "invoices", &s)
	s.normalize()
	return s, err
}

// ---- small helpers -------------------------------------------------------------

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// today is the install's date.
func today(ctx context.Context, api *plugin.API) time.Time {
	loc := time.UTC
	if site, err := api.Site(ctx); err == nil && site.Location != nil {
		loc = site.Location
	}
	t := time.Now().In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

const day = "2006-01-02"

// money is cents as dollars: $1,200.00.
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

// token is a link's secret: 24 random bytes.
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

// body reads the request's JSON body, unwrapping wrap ({"invoice": {…}})
// when it's there.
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
	}
	return false
}

// ---- answers that aren't the plugin failing ------------------------------------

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
func invalid(field, msg string) error {
	return &answerError{status: http.StatusUnprocessableEntity, code: "invalid", msg: "Check the highlighted fields.", errors: map[string][]string{field: {msg}}}
}

// answer turns a handler's error into its response: one the caller should
// see, or nil (the plugin failed; the core logs it).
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
