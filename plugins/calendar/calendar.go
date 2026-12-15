// Package calendar is Calendar: who's out, what's due and every date that
// matters, on one calendar. Work by its due date (open, overdue or done),
// time off (whole days or half of one; anyone their own, owners and
// managers anyone's), holidays (by hand, or read from a public holiday
// calendar), the values of date fields on clients, engagements and work (a
// launch, a renewal) and engagements closed. A clash is someone on a piece
// of work, or on an engagement with a date, who's out that day; someone
// with more open work due in a day than the workload limit is flagged.
//
// It's the Rails plugin (github.com/Martin-Business-Consultants/runwell-calendar)
// ported onto the plugin API: its tables keep their names and columns, so a
// Rails install's time off, holidays and links carry over; its agent tools
// keep their names and parameters. It reads Runwell's records through
// Records and changes work only through ChangeWork (a drag sets a due date
// or who's on it). The page and the tools read the same schedule
// (schedule.go), so a person and an agent always see the same calendar.
//
// Not ported: the 26-week timeline, reading people's own calendars for busy
// time, the owner picker's Out, the notice on a piece of work's page, and
// the client portal's coming-up card.
package calendar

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
const Key = "calendar"

// manageTimeOff is the permission to add, change and remove anyone's time off.
const manageTimeOff = Key + ":manage_time_off"

// The Rails plugin's tables, as its migrations made them (the busy-time ones
// aside), so an imported Rails database's rows are these.
const schema = `
CREATE TABLE IF NOT EXISTS "calendar_time_offs" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "user_id" integer NOT NULL, "starts_on" date NOT NULL, "ends_on" date NOT NULL, "half_day" boolean DEFAULT 0 NOT NULL, "note" varchar, "created_by_id" integer, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE INDEX IF NOT EXISTS "index_calendar_time_offs_on_starts_on_and_ends_on" ON "calendar_time_offs" ("starts_on", "ends_on");
CREATE INDEX IF NOT EXISTS "index_calendar_time_offs_on_user_id" ON "calendar_time_offs" ("user_id");
CREATE TABLE IF NOT EXISTS "calendar_feeds" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "user_id" integer NOT NULL, "token_digest" varchar NOT NULL, "last_fetched_at" datetime(6), "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE UNIQUE INDEX IF NOT EXISTS "index_calendar_feeds_on_user_id" ON "calendar_feeds" ("user_id");
CREATE UNIQUE INDEX IF NOT EXISTS "index_calendar_feeds_on_token_digest" ON "calendar_feeds" ("token_digest");
CREATE TABLE IF NOT EXISTS "calendar_placements" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "task_id" integer NOT NULL, "position" integer NOT NULL, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE UNIQUE INDEX IF NOT EXISTS "index_calendar_placements_on_task_id" ON "calendar_placements" ("task_id");
CREATE TABLE IF NOT EXISTS "calendar_settings" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "workload_limit" integer DEFAULT 5 NOT NULL, "look_ahead" boolean DEFAULT 0 NOT NULL, "look_ahead_sent_on" date, "holidays_url" varchar, "holidays_synced_at" datetime(6), "holidays_error" varchar, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE TABLE IF NOT EXISTS "calendar_holidays" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "date" date NOT NULL, "name" varchar NOT NULL, "source" varchar DEFAULT 'manual' NOT NULL, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE INDEX IF NOT EXISTS "index_calendar_holidays_on_date_and_source" ON "calendar_holidays" ("date", "source");
`

func param(name, typ, desc string) plugin.ToolParam {
	return plugin.ToolParam{Name: name, Type: typ, Description: desc}
}

// The calendar's filters, as list_calendar and show_calendar_day take them.
var filterParams = []plugin.ToolParam{
	param("person", "", "me, anyone (the default), or someone's id or name."),
	param("client", "", "A client's id or name."),
	param("engagement", "", "An engagement's ref, like WO-12 (work is the same, by its Rails name)."),
	param("work", "", "The same as engagement."),
	param("show", "", "all (default), open, overdue, done, time_off, dates or closed."),
	param("q", "", "A search (typos and partial words forgiven) across clients, engagements, work and people."),
}

// Module is the plugin, for the core to register.
func Module() *plugin.Module {
	settings := func(method, path, export string, tool *plugin.Tool) plugin.Route {
		return plugin.Route{Method: method, Path: path, Export: export, Capability: "manage_settings", Tool: tool}
	}
	return &plugin.Module{
		Manifest: plugin.Manifest{
			Key:     Key,
			Name:    "Calendar",
			Version: "1.0.0",
			Author:  "Martin Business Consultants",
			Description: "Who's out, what's due and every date that matters, on one calendar: work by due date, time off, " +
				"holidays, date fields such as a launch or a renewal, and engagements closed, with the clashes (someone out when " +
				"their work or launch lands). Filters, search, a private feed for Google Calendar or Outlook, a Monday email of " +
				"each person's week, and tools for AI.",
			Permissions: plugin.Grants{Tables: true, RecordsRead: true, RecordsWrite: true, Mail: true, PublicHTTP: true},
			Capabilities: []plugin.Capability{
				{Key: manageTimeOff, Label: "Add and remove anyone’s time off", Roles: []string{"owner", "manager"}},
			},
			Schema: schema,
			Tasks:  []plugin.TaskSpec{{Name: "nightly", Every: "nightly"}},
			Routes: []plugin.Route{
				{Method: "GET", Path: "/calendar", Export: "list", Tool: &plugin.Tool{Name: "list_calendar",
					Title: "Read the calendar: who's out, what's due and every date",
					Description: fmt.Sprintf("Day by day from `from` to `to` (dates, YYYY-MM-DD; default today and the 13 days after; at most %d days): "+
						"work by due date (open, overdue or done, with who's on each, and whether each is movable), who's out (time off, holidays for everyone), "+
						"every date field (an engagement's launch, a client's renewal) and engagements closed. A clash is someone on a piece of work "+
						"or an engagement who's out that day. Overdue work is listed too when the range includes today.", maxDays),
					Query: append([]plugin.ToolParam{param("from", "", "The first day, YYYY-MM-DD (default today)."), param("to", "", "The last day, YYYY-MM-DD.")}, filterParams...)}},
				{Method: "GET", Path: "/days/{date}", Export: "day", Tool: &plugin.Tool{Name: "show_calendar_day", Title: "Read one day of the calendar",
					Description: "date: YYYY-MM-DD. Who's out, work due (with who's on each and any clash: someone on it who's out), " +
						"overdue work when it's today, date fields on it (a launch), engagements closed, and how much open work each person has due. " +
						"Takes the calendar's filters: person, client, engagement, show, q.",
					Query: filterParams}},
				{Method: "GET", Path: "/options", Export: "options"},
				{Method: "GET", Path: "/time-off", Export: "timeOffs", Tool: &plugin.Tool{Name: "list_time_off", Title: "List who's out",
					Description: "Time off from today on (or from `from` to `to`, dates), soonest first. person: me, anyone (default), or someone's id or name. " +
						"Notes show only for your own time off, or everyone's if you may manage time off.",
					Query: []plugin.ToolParam{param("person", "", "me, anyone (default), or someone's id or name."), param("from", "", "YYYY-MM-DD."), param("to", "", "YYYY-MM-DD.")}}},
				{Method: "POST", Path: "/time-off", Export: "addTimeOff", Tool: &plugin.Tool{Name: "add_time_off", Title: "Add time off",
					Description: "Someone out: whole days from starts_on to ends_on (YYYY-MM-DD; ends_on defaults to starts_on), or half of one day (half_day). " +
						"user_id: who (you by default; someone else only if you may manage time off). note: private to them and whoever manages time off.",
					Wrap: "time_off", Body: `{user_id: an id or a name, starts_on (required): YYYY-MM-DD, ends_on: YYYY-MM-DD, half_day: boolean, note}`}},
				{Method: "PATCH", Path: "/time-off/{id}", Export: "updateTimeOff", Tool: &plugin.Tool{Name: "update_time_off", Title: "Change time off",
					Description: "Your own, or anyone's if you may manage time off: its days (starts_on, ends_on), half_day or note. Only what's given changes.",
					Wrap:        "time_off", Body: `{starts_on: YYYY-MM-DD, ends_on: YYYY-MM-DD, half_day: boolean, note}`}},
				{Method: "DELETE", Path: "/time-off/{id}", Export: "removeTimeOff", Tool: &plugin.Tool{Name: "remove_time_off", Title: "Remove time off",
					Description: "Your own, or anyone's if you may manage time off."}},
				settings("GET", "/settings", "settings", &plugin.Tool{Name: "show_calendar_settings", Title: "Show the calendar's settings",
					Description: "The workload limit (open work due in a day before someone counts as overloaded), whether the Monday look-ahead goes out, the holiday calendar followed and the holidays coming up."}),
				settings("PATCH", "/settings", "saveSettings", &plugin.Tool{Name: "update_calendar_settings", Title: "Change the calendar's settings",
					Description: "workload_limit: 1 to 50 open pieces of work due in a day before someone counts as overloaded. look_ahead: email everyone their week each Monday. " +
						"holidays_url: a public holiday calendar's .ics link (https://), read nightly; blank to stop following one.",
					Wrap: "setting", Body: `{workload_limit: integer, look_ahead: boolean, holidays_url}`}),
				settings("POST", "/holidays", "addHoliday", &plugin.Tool{Name: "add_holiday", Title: "Add a holiday (everyone's day off)",
					Description: "date (YYYY-MM-DD) and name. Everyone counts as out that day, so work or launches due then are flagged.",
					Wrap:        "holiday", Body: `{date (required): YYYY-MM-DD, name (required)}`}),
				settings("DELETE", "/holidays/{id}", "removeHoliday", &plugin.Tool{Name: "remove_holiday", Title: "Remove a holiday added by hand"}),
				// The app's own: dragging work, the drawer, the private link.
				{Method: "POST", Path: "/drops", Export: "drop"},
				{Method: "POST", Path: "/undo", Export: "undo"},
				{Method: "GET", Path: "/drawer", Export: "drawer"},
				{Method: "GET", Path: "/subscribe", Export: "feed"},
				{Method: "POST", Path: "/subscribe", Export: "issueFeed"},
				{Method: "DELETE", Path: "/subscribe", Export: "stopFeed"},
				// The .ics a calendar app reads: anyone holding the link.
				{Method: "GET", Path: "/feed/{token}", Export: "subscription", Public: true},
			},
			Nav: &plugin.NavPage{Label: "Calendar", Path: "/calendar", Icon: "calendar"},
		},
		Handlers: map[string]plugin.Handler{
			"list": handler(listCalendar), "day": handler(showDay), "options": handler(options),
			"timeOffs": handler(listTimeOff), "addTimeOff": handler(addTimeOff), "updateTimeOff": handler(updateTimeOff), "removeTimeOff": handler(removeTimeOff),
			"settings": handler(showSettings), "saveSettings": handler(saveSettings), "addHoliday": handler(addHoliday), "removeHoliday": handler(removeHoliday),
			"drop": handler(drop), "undo": handler(undo), "drawer": handler(drawer),
			"feed": handler(showFeed), "issueFeed": handler(issueFeed), "stopFeed": handler(stopFeed), "subscription": subscription,
		},
		Tasks: map[string]plugin.Task{"nightly": nightly},
	}
}

// ---- days ------------------------------------------------------------------------

const day = "2006-01-02"

// today is the install's date, YYYY-MM-DD.
func today(ctx context.Context, api *plugin.API) string {
	return time.Now().In(zone(ctx, api)).Format(day)
}

func zone(ctx context.Context, api *plugin.API) *time.Location {
	if site, err := api.Site(ctx); err == nil && site.Location != nil {
		return site.Location
	}
	return time.UTC
}

// parseDay reads YYYY-MM-DD, at midnight UTC (dates, never moments).
func parseDay(s string) (time.Time, bool) {
	t, err := time.Parse(day, strings.TrimSpace(s))
	return t, err == nil
}

// addDays is the day n days after d (YYYY-MM-DD).
func addDays(d string, n int) string {
	t, ok := parseDay(d)
	if !ok {
		return d
	}
	return t.AddDate(0, 0, n).Format(day)
}

// days are each day from one to another, both included.
func days(from, to string) []string {
	var out []string
	for d := from; d <= to && len(out) < 1000; d = addDays(d, 1) {
		out = append(out, d)
	}
	return out
}

// short is "Nov 20"; long "November 20, 2026"; weekday "Tue Nov 10".
func short(d string) string   { t, _ := parseDay(d); return t.Format("Jan 2") }
func long(d string) string    { t, _ := parseDay(d); return t.Format("January 2, 2006") }
func weekday(d string) string { t, _ := parseDay(d); return t.Format("Mon Jan 2") }

// stamp is now as Rails writes a timestamp to SQLite.
func stamp() string { return time.Now().UTC().Format("2006-01-02 15:04:05.000000") }

// ---- values from records and bodies ----------------------------------------------

func asInt(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case json.Number:
		n, _ := x.Int64()
		return n
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	}
	return 0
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

func obj(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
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

// body reads the request's JSON body, unwrapping wrap ({"time_off": {…}})
// when it's there.
func body(req *plugin.Request, wrap string) (map[string]any, error) {
	out := map[string]any{}
	if len(strings.TrimSpace(string(req.Body))) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(req.Body, &out); err != nil {
		return nil, badRequest("The body isn't JSON.")
	}
	if inner, ok := out[wrap].(map[string]any); ok && wrap != "" {
		return inner, nil
	}
	return out, nil
}

func idParam(req *plugin.Request) (int64, error) {
	id, err := strconv.ParseInt(req.Params["id"], 10, 64)
	if err != nil || id <= 0 {
		return 0, notFound("that")
	}
	return id, nil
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
	return &answerError{status: http.StatusForbidden, code: "forbidden", msg: msg}
}

// invalid is a 422 naming the fields, with the Rails messages.
type invalid map[string][]string

func (v invalid) add(field, msg string) { v[field] = append(v[field], msg) }
func (v invalid) err() error {
	if len(v) == 0 {
		return nil
	}
	return &answerError{status: http.StatusUnprocessableEntity, code: "invalid", msg: "Check the highlighted fields.", errors: v}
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
