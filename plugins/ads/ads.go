// Package ads is Ads: what each ad service costs, kept current. A piece of
// work (an engagement) is tagged as PPC on its Ads tab and linked to its
// LuminAds accounts; its cost is read from LuminAds every night: spend this
// month so far, the management fee it comes to ($1,000 a month or 20% of
// spend, whichever is greater, by default; Settings › Ads, and each service
// may have its own terms) and where the month is heading at its pace. Last
// month is read again until it's final, on the run day (the 3rd: ad
// platforms settle late).
//
// Ported from the Rails plugin
// (github.com/Martin-Business-Consultants/runwell-ads), whose tables it keeps
// so a Rails install's services and months carry over. One thing changed on
// purpose: the Rails plugin drafted its own invoices in QuickBooks. Here
// invoices are the Invoicing plugin's (Runwell sends invoices, QuickBooks
// keeps the books), so a month that becomes final is recorded as
// ads.month_final on its engagement, and Invoicing hears it and drafts the
// fee for review and one-click send like every other draft (and answers
// invoicing.drafted, which marks the month drafted here). Ads itself never
// talks to QuickBooks.
//
// It reads Runwell through the plugin API alone (records for engagements and
// clients) and keeps its own tables. With it off, Runwell is as it was.
package ads

import (
	"context"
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
const Key = "ads"

// manage is the permission to tag ad services and see what they cost (the
// Rails :manage_ads).
const manage = Key + ":manage_ads"

// schema is the Rails plugin's tables (ads_settings, ads_plans,
// ads_statements; its QuickBooks connection isn't ported), and what the Go
// plugin adds: the Invoicing draft a month became.
const schema = `
CREATE TABLE IF NOT EXISTS ads_settings (
	id integer PRIMARY KEY AUTOINCREMENT NOT NULL,
	luminads_url varchar,
	luminads_token text,
	default_rule varchar DEFAULT 'greater_of' NOT NULL,
	default_minimum_cents integer DEFAULT 100000 NOT NULL,
	default_percent decimal(6,2) DEFAULT 20 NOT NULL,
	run_on_day integer DEFAULT 3 NOT NULL,
	invoicing boolean DEFAULT 0 NOT NULL,
	reviewer_id integer,
	quickbooks_item_id varchar,
	quickbooks_item_name varchar,
	created_at datetime(6) NOT NULL,
	updated_at datetime(6) NOT NULL
);
CREATE TABLE IF NOT EXISTS ads_plans (
	id integer PRIMARY KEY AUTOINCREMENT NOT NULL,
	work_id integer NOT NULL,
	client_id integer NOT NULL,
	kind varchar DEFAULT 'ppc' NOT NULL,
	luminads_accounts json DEFAULT '[]' NOT NULL,
	rule varchar,
	minimum_cents integer,
	percent decimal(6,2),
	starts_on date NOT NULL,
	active boolean DEFAULT 1 NOT NULL,
	quickbooks_customer_id varchar,
	quickbooks_customer_name varchar,
	reviewer_id integer,
	last_error text,
	created_at datetime(6) NOT NULL,
	updated_at datetime(6) NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS index_ads_plans_on_work_id ON ads_plans (work_id);
CREATE INDEX IF NOT EXISTS index_ads_plans_on_client_id ON ads_plans (client_id);
CREATE TABLE IF NOT EXISTS ads_statements (
	id integer PRIMARY KEY AUTOINCREMENT NOT NULL,
	plan_id integer NOT NULL,
	work_id integer NOT NULL,
	client_id integer NOT NULL,
	period_on date NOT NULL,
	through_on date NOT NULL,
	state varchar DEFAULT 'running' NOT NULL,
	spend_cents integer DEFAULT 0 NOT NULL,
	spend_detail json DEFAULT '[]' NOT NULL,
	rule varchar NOT NULL,
	minimum_cents integer NOT NULL,
	percent decimal(6,2) NOT NULL,
	fee_cents integer NOT NULL,
	basis varchar NOT NULL,
	refreshed_at datetime(6) NOT NULL,
	task_id integer,
	invoice_requested_at datetime(6),
	invoice_qbo_id varchar,
	invoice_doc_number varchar,
	invoiced_at datetime(6),
	invoiced_by_id integer,
	skipped_at datetime(6),
	skipped_by_id integer,
	skip_reason varchar,
	last_error text,
	created_at datetime(6) NOT NULL,
	updated_at datetime(6) NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS index_ads_statements_on_plan_id_and_period_on ON ads_statements (plan_id, period_on);
CREATE INDEX IF NOT EXISTS index_ads_statements_on_period_on ON ads_statements (period_on);
CREATE INDEX IF NOT EXISTS index_ads_statements_on_work_id ON ads_statements (work_id);
ALTER TABLE ads_statements ADD COLUMN invoice_id integer;
`

func param(name, typ, desc string, required bool) plugin.ToolParam {
	return plugin.ToolParam{Name: name, Type: typ, Description: desc, Required: required}
}

// Module is the plugin, for the core to register.
func Module() *plugin.Module {
	staff := func(method, path, export string, tool *plugin.Tool) plugin.Route {
		return plugin.Route{Method: method, Path: path, Export: export, Capability: manage, Tool: tool}
	}
	return &plugin.Module{
		Manifest: plugin.Manifest{
			Key:         Key,
			Name:        "Ads",
			Version:     "0.5.0",
			Author:      "Martin Business Consultants",
			Homepage:    "https://github.com/Martin-Business-Consultants/runwell-ads",
			Description: "Ad services, tagged as PPC and linked to LuminAds: what each costs this month so far, its management fee (a minimum or a share of spend, whichever is greater) and where the month is heading, kept current every night. Each final month's fee becomes a draft in Invoicing.",
			// LuminAds' address is the owner's (a workspace of their own), so
			// it's reached as any public address; ticking "Reach this
			// server's network" reaches one run beside Runwell.
			Permissions: plugin.Grants{Tables: true, RecordsRead: true, RecordsWrite: true, Secrets: true, PublicHTTP: true, PrivateHTTP: true},
			Hooks:       []string{"invoicing.drafted", "invoicing.not_drafted", "invoicing.discarded", "engagement.erased", "client.deleted"},
			Capabilities: []plugin.Capability{
				{Key: manage, Label: "Tag ad services and see what they cost", Roles: []string{"owner", "manager"}},
			},
			Schema: schema,
			Tasks:  []plugin.TaskSpec{{Name: "refresh", Every: "nightly"}},
			Routes: []plugin.Route{
				{Method: "GET", Path: "/settings", Export: "settings", Capability: "manage_settings", Tool: &plugin.Tool{Name: "show_ads_settings", Title: "Show the Ads settings",
					Description: "The default fee terms (rule, minimum, share of spend), the day last month's figure becomes final, and whether LuminAds is connected. Each final month's fee is drafted in Invoicing."}},
				{Method: "PATCH", Path: "/settings", Export: "saveSettings", Capability: "manage_settings", Tool: &plugin.Tool{Name: "update_ads_settings", Title: "Change the default ad fee terms",
					Description: "default_rule: greater_of (the minimum or the share of spend, whichever is greater), flat (the minimum only) or percent (the share only). default_minimum_cents: whole cents (100000 is $1,000). default_percent: the share of spend, 20 for 20%. run_on_day: 1 to 28, the day last month's figure becomes final. A plan's own terms override these.",
					Wrap:        "setting", Body: `{default_rule: greater_of|flat|percent, default_minimum_cents, default_percent, run_on_day}`}},
				// LuminAds' address and token: a person in the browser, never an agent.
				{Method: "PATCH", Path: "/connection", Export: "connection", Capability: "manage_settings"},
				staff("GET", "/choices", "choices", &plugin.Tool{Name: "list_ads_choices", Title: "List the LuminAds accounts a plan can use",
					Description: "The ids tag_ppc_service takes: luminads_account_ids from luminads_accounts."}),
				staff("GET", "/work/{work_ref}", "showPlan", &plugin.Tool{Name: "show_ppc_service", Title: "Show a piece of work's ad service and what it costs",
					Description: "work_ref: the work (its ref, id or title). Whether it's tagged PPC, its LuminAds accounts and fee terms (its own or the defaults), this month so far with where it's heading, and each month's figure."}),
				staff("PATCH", "/work/{work_ref}", "tag", &plugin.Tool{Name: "tag_ppc_service", Title: "Tag a piece of work as a PPC service, or change its ad settings",
					Description: "work_ref: the work. kind: ppc. luminads_account_ids: the LuminAds ad accounts whose spend counts (list_ads_choices shows them). rule: greater_of, flat or percent; minimum_cents (whole cents, 100000 is $1,000) and percent (20 for 20%): leave any blank for the install's default. starts_on: the first month counted (YYYY-MM-DD, any day of it). active: false pauses it, keeping its months. A tagged service is billed by its ad fee (drafted in Invoicing each final month), not a flat amount each period.",
					Wrap:        "plan", Body: `{kind: ppc, luminads_account_ids: [integer], rule: ""|greater_of|flat|percent, minimum_cents, percent, starts_on: YYYY-MM-DD, active: boolean}`}),
				staff("DELETE", "/work/{work_ref}", "untag", &plugin.Tool{Name: "untag_ppc_service", Title: "Untag a piece of work as an ad service",
					Description: "Removes its ad settings and its months' figures here. Invoices already drafted stay in Invoicing."}),
				staff("POST", "/refresh", "refresh", &plugin.Tool{Name: "refresh_ad_costs", Title: "Read ad services' costs again from LuminAds now",
					Description: "period: any date in the month (default: this month). work_id: just this work (its id or ref; default: every active ad service). Reads spend in the background and works out each fee; list_ad_costs shows the result a moment later. Months already drafted or skipped are left alone.",
					Params: []plugin.ToolParam{
						param("period", "", "Any date in the month, YYYY-MM-DD.", false),
						param("work_id", "", "Just this work: its id or ref.", false),
					}}),
				staff("GET", "/statements", "statements", &plugin.Tool{Name: "list_ad_costs", Title: "List what ad services cost",
					Description: "Each ad service's month: spend so far (through which day), its management fee and why (minimum, flat fee or share of spend), and, for a month still running, where it's heading at its pace. Also the services that couldn't be read, and why.",
					Query: []plugin.ToolParam{
						param("period", "", `YYYY-MM (default: this month; "all" for every month).`, false),
						param("state", "", "running, final, invoiced (drafted in Invoicing) or skipped.", false),
					}}),
				staff("POST", "/statements/{statement_id}/invoice", "draftInvoice", &plugin.Tool{Name: "draft_ad_invoice", Title: "Draft a month's ad fee invoice in Invoicing",
					Description: "statement_id: from list_ad_costs or show_ppc_service. Only for a final month not yet drafted or skipped (a month is drafted by itself the day it becomes final; this drafts it again after it was skipped and restored, or if Invoicing was off). The draft waits in Invoicing for someone to review and send it."}),
				staff("POST", "/statements/{statement_id}/skip", "skip", &plugin.Tool{Name: "skip_ad_month", Title: "Don't bill a month's ad fee",
					Description: "statement_id; reason: why, kept on it. A month still running isn't drafted when it becomes final; a drafted one's draft is discarded in Invoicing (unless it was already sent).",
					Params:      []plugin.ToolParam{param("reason", "", "Why it isn't billed.", false)}}),
				staff("DELETE", "/statements/{statement_id}/skip", "restore", &plugin.Tool{Name: "restore_ad_month", Title: "Bill a skipped month after all",
					Description: "statement_id. Puts it back: a final month is drafted in Invoicing again, a running one when it becomes final."}),
				// Which engagements are tagged, for the PPC marker on their tab.
				staff("GET", "/tagged", "tagged", nil),
			},
			Nav: &plugin.NavPage{Label: "Ads", Path: "/ads", Icon: "megaphone"},
		},
		Handlers: map[string]plugin.Handler{
			"settings": showSettings, "saveSettings": saveSettings, "connection": saveConnection, "choices": choices,
			"showPlan": showPlan, "tag": tagPlan, "untag": untagPlan, "refresh": refresh, "statements": listStatements,
			"draftInvoice": draftInvoice, "skip": skip, "restore": restore, "tagged": tagged,
		},
		Tasks:   map[string]plugin.Task{"refresh": nightly},
		OnEvent: onEvent,
	}
}

// ---- small helpers -------------------------------------------------------------

const day = "2006-01-02"

// railsTime is how Rails wrote a datetime(6) to SQLite.
const railsTime = "2006-01-02 15:04:05.999999"

func now() string { return time.Now().UTC().Format(railsTime) }

// parseTime reads a timestamp as Rails or the Go plugin wrote it.
func parseTime(s string) (time.Time, bool) {
	for _, f := range []string{railsTime, time.RFC3339Nano, "2006-01-02T15:04:05"} {
		if t, err := time.Parse(f, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// iso is a stored timestamp in ISO 8601, or nil.
func iso(s string) any {
	if t, ok := parseTime(s); ok {
		return t.Format(time.RFC3339)
	}
	return nil
}

// today is the install's date (midnight, UTC-dated).
func today(ctx context.Context, api *plugin.API) time.Time {
	loc := time.UTC
	if site, err := api.Site(ctx); err == nil && site.Location != nil {
		loc = site.Location
	}
	t := time.Now().In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func monthStart(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}
func monthEnd(t time.Time) time.Time { return monthStart(t).AddDate(0, 1, -1) }

// parseDay reads YYYY-MM-DD (or the date part of a timestamp).
func parseDay(s string) (time.Time, bool) {
	if len(s) >= 10 {
		s = s[:10]
	}
	t, err := time.Parse(day, s)
	return t, err == nil
}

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

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// body reads the request's JSON body, unwrapping wrap ({"plan": {…}}) when
// it's there.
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
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n, err == nil
	}
	return 0, false
}

func decimal(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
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

// refused is a verb the state doesn't allow (the Rails Statement::Refused).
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
