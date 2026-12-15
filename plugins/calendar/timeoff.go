package calendar

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// Time off: who's out, whole days from starts_on to ends_on or half of a
// single day. Anyone adds, changes and removes their own; whoever may
// manage time off (owners and managers) does anyone's. There's no approval:
// it says who's away, not who allowed it. The note is private to the person
// and those who manage time off, so a reason never lands on everyone's
// calendar.
type timeOff struct {
	ID          int64
	UserID      int64
	StartsOn    string
	EndsOn      string
	HalfDay     bool
	Note        string
	CreatedByID int64
}

func (o *timeOff) covers(d string) bool { return o.StartsOn <= d && d <= o.EndsOn }

// state is where it stands today, from its dates: upcoming, current (out
// now) or past.
func (o *timeOff) state(today string) string {
	switch {
	case o.covers(today):
		return "current"
	case o.StartsOn > today:
		return "upcoming"
	}
	return "past"
}

// label is "Out" or "Out (half day)", as the calendar says it.
func (o *timeOff) label() string {
	if o.HalfDay {
		return "Out (half day)"
	}
	return "Out"
}

// span is "Nov 20", "Nov 20 – 24" or "Nov 30 – Dec 2".
func (o *timeOff) span() string {
	if o.StartsOn == o.EndsOn {
		return short(o.StartsOn)
	}
	a, _ := parseDay(o.StartsOn)
	b, _ := parseDay(o.EndsOn)
	if a.Month() == b.Month() && a.Year() == b.Year() {
		return fmt.Sprintf("%s – %d", a.Format("Jan 2"), b.Day())
	}
	return a.Format("Jan 2") + " – " + b.Format("Jan 2")
}

// json is the time off as the tools show it, its note only to whoever may
// change it. today is worked out by the caller's clock: state is the
// tools' word for upcoming, out now or past.
func (o *timeOff) json(caller *plugin.Caller) map[string]any {
	j := map[string]any{"id": o.ID, "starts_on": o.StartsOn, "ends_on": o.EndsOn, "half_day": o.HalfDay, "label": o.label(),
		"span": o.span(), "removable": canManage(caller, o.UserID)}
	if canManage(caller, o.UserID) && o.Note != "" {
		j["note"] = o.Note
	}
	return j
}

const timeOffColumns = `id, user_id, starts_on, ends_on, half_day, COALESCE(note, ''), COALESCE(created_by_id, 0)`

func scanTimeOff(r interface{ Scan(...any) error }) (*timeOff, error) {
	var o timeOff
	err := r.Scan(&o.ID, &o.UserID, &o.StartsOn, &o.EndsOn, &o.HalfDay, &o.Note, &o.CreatedByID)
	o.StartsOn, o.EndsOn = dateOnly(o.StartsOn), dateOnly(o.EndsOn)
	return &o, err
}

// dateOnly is a date column's day (a Rails database may hold a time after it).
func dateOnly(s string) string {
	if len(s) > 10 {
		return s[:10]
	}
	return s
}

// timeOffsBetween is the time off with any day from one day to another
// (anyone's, or one person's), in order.
func timeOffsBetween(ctx context.Context, api *plugin.API, from, to string, userID int64) ([]*timeOff, error) {
	q := `SELECT ` + timeOffColumns + ` FROM calendar_time_offs WHERE starts_on <= ? AND ends_on >= ?`
	args := []any{to, from}
	if userID != 0 {
		q += ` AND user_id = ?`
		args = append(args, userID)
	}
	return queryTimeOffs(ctx, api, q+` ORDER BY starts_on, ends_on, id`, args...)
}

func queryTimeOffs(ctx context.Context, api *plugin.API, q string, args ...any) ([]*timeOff, error) {
	rows, err := api.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*timeOff
	for rows.Next() {
		o, err := scanTimeOff(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func findTimeOff(ctx context.Context, api *plugin.API, id int64) (*timeOff, error) {
	o, err := scanTimeOff(api.QueryRow(ctx, `SELECT `+timeOffColumns+` FROM calendar_time_offs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, notFound("that time off")
	}
	return o, err
}

// listTimeOff is list_time_off: from today on (or from `from` to `to`),
// soonest first, at most 200.
func listTimeOff(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	t, err := loadTeam(ctx, api)
	if err != nil {
		return nil, err
	}
	who, err := t.find(req.Query.Get("person"), req.Actor)
	if err != nil {
		return nil, err
	}
	now := today(ctx, api)
	from := now
	if d, ok := parseDay(req.Query.Get("from")); ok {
		from = d.Format(day)
	}
	q := `SELECT ` + timeOffColumns + ` FROM calendar_time_offs WHERE ends_on >= ?`
	args := []any{from}
	if d, ok := parseDay(req.Query.Get("to")); ok {
		q += ` AND starts_on <= ?`
		args = append(args, d.Format(day))
	}
	if who != nil {
		q += ` AND user_id = ?`
		args = append(args, who.ID)
	}
	list, err := queryTimeOffs(ctx, api, q+` ORDER BY starts_on, ends_on, id LIMIT 200`, args...)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	var said []string
	for _, o := range list {
		j := o.json(req.Actor)
		j["person"], j["state"] = t.json(o.UserID), o.state(now)
		out = append(out, j)
		if len(said) < 3 {
			said = append(said, t.name(o.UserID)+" "+o.span())
		}
	}
	summary := "No one's out in that time."
	if len(list) > 0 {
		more := ""
		if len(list) > 3 {
			more = "…"
		}
		summary = fmt.Sprintf("%d time off, soonest first: %s%s.", len(list), strings.Join(said, "; "), more)
	}
	return map[string]any{"summary": summary, "time_off": out, "can_manage_time_off": req.Actor.Can(manageTimeOff)}, nil
}

// timeOffInput is what a form or a tool sets, nil where it said nothing.
type timeOffInput struct {
	userID             any
	startsOn, endsOn   *string
	halfDay            *bool
	note               *string
	startsSet, endsSet bool
}

func readTimeOff(b map[string]any) timeOffInput {
	var in timeOffInput
	in.userID = b["user_id"]
	if v, ok := b["starts_on"]; ok {
		s := str(v)
		in.startsOn, in.startsSet = &s, true
	}
	if v, ok := b["ends_on"]; ok {
		s := str(v)
		in.endsOn, in.endsSet = &s, true
	}
	if v, ok := b["half_day"]; ok {
		h := truthy(v)
		in.halfDay = &h
	}
	if v, ok := b["note"]; ok {
		n := str(v)
		in.note = &n
	}
	return in
}

// apply sets what was given on o and checks it holds up (the Rails
// validations and their words).
func (in timeOffInput) apply(o *timeOff) error {
	inv := invalid{}
	if in.startsOn != nil {
		o.StartsOn = *in.startsOn
	}
	if in.endsOn != nil {
		o.EndsOn = *in.endsOn
	}
	// A new start with no end: one day (and an end before a new start is
	// what someone moving their days means to change too).
	if in.startsSet && (!in.endsSet || o.EndsOn == "") {
		o.EndsOn = o.StartsOn
	}
	if in.halfDay != nil {
		o.HalfDay = *in.halfDay
	}
	if in.note != nil {
		o.Note = strings.Join(strings.Fields(*in.note), " ")
	}
	if o.StartsOn == "" {
		inv.add("starts_on", "can't be blank")
	} else if d, ok := parseDay(o.StartsOn); !ok {
		inv.add("starts_on", "is not a date")
	} else {
		o.StartsOn = d.Format(day)
	}
	if o.EndsOn == "" {
		o.EndsOn = o.StartsOn
	}
	if d, ok := parseDay(o.EndsOn); !ok {
		inv.add("ends_on", "is not a date")
	} else {
		o.EndsOn = d.Format(day)
	}
	if len(inv) == 0 && o.EndsOn < o.StartsOn {
		inv.add("ends_on", "can’t be before it starts")
	}
	if o.HalfDay && o.StartsOn != o.EndsOn {
		inv.add("half_day", "is for a single day")
	}
	if utf8.RuneCountInString(o.Note) > 200 {
		inv.add("note", "is too long (maximum is 200 characters)")
	}
	return inv.err()
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// addTimeOff is add_time_off: the caller's own, or anyone's with
// manage_time_off.
func addTimeOff(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	b, err := body(req, "time_off")
	if err != nil {
		return nil, err
	}
	t, err := loadTeam(ctx, api)
	if err != nil {
		return nil, err
	}
	in := readTimeOff(b)
	o := &timeOff{UserID: req.Actor.ID, CreatedByID: req.Actor.ID}
	if v := str(in.userID); v != "" {
		who, err := t.find(v, req.Actor)
		if err != nil {
			return nil, &answerError{status: 422, code: "invalid", msg: "Check the highlighted fields.", errors: invalid{"user": {"must be someone on the team"}}}
		}
		if who != nil {
			o.UserID = who.ID
		}
	}
	if p := t.byID[o.UserID]; p == nil || !p.Active || p.Role == "client" {
		return nil, invalid{"user": {"must be someone on the team"}}.err()
	}
	if !canManage(req.Actor, o.UserID) {
		return nil, refused("You can add only your own time off.")
	}
	if err := in.apply(o); err != nil {
		return nil, err
	}
	now := stamp()
	res, err := api.Exec(ctx, `INSERT INTO calendar_time_offs (user_id, starts_on, ends_on, half_day, note, created_by_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		o.UserID, o.StartsOn, o.EndsOn, o.HalfDay, nullStr(o.Note), o.CreatedByID, now, now)
	if err != nil {
		return nil, err
	}
	o.ID, _ = res.LastInsertId()
	return timeOffAnswer(ctx, api, req, t, o), nil
}

func timeOffAnswer(ctx context.Context, api *plugin.API, req *plugin.Request, t *team, o *timeOff) map[string]any {
	half := ""
	if o.HalfDay {
		half = " (half day)"
	}
	j := o.json(req.Actor)
	j["person"], j["state"] = t.json(o.UserID), o.state(today(ctx, api))
	return map[string]any{"summary": fmt.Sprintf("%s: out %s%s.", t.name(o.UserID), o.span(), half), "time_off": j}
}

// updateTimeOff is update_time_off: only what's given changes.
func updateTimeOff(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := idParam(req)
	if err != nil {
		return nil, err
	}
	o, err := findTimeOff(ctx, api, id)
	if err != nil {
		return nil, err
	}
	if !canManage(req.Actor, o.UserID) {
		return nil, refused("You can change only your own time off.")
	}
	b, err := body(req, "time_off")
	if err != nil {
		return nil, err
	}
	if err := readTimeOff(b).apply(o); err != nil {
		return nil, err
	}
	if _, err := api.Exec(ctx, `UPDATE calendar_time_offs SET starts_on = ?, ends_on = ?, half_day = ?, note = ?, updated_at = ? WHERE id = ?`,
		o.StartsOn, o.EndsOn, o.HalfDay, nullStr(o.Note), stamp(), o.ID); err != nil {
		return nil, err
	}
	t, err := loadTeam(ctx, api)
	if err != nil {
		return nil, err
	}
	return timeOffAnswer(ctx, api, req, t, o), nil
}

// removeTimeOff is remove_time_off.
func removeTimeOff(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := idParam(req)
	if err != nil {
		return nil, err
	}
	o, err := findTimeOff(ctx, api, id)
	if err != nil {
		return nil, err
	}
	if !canManage(req.Actor, o.UserID) {
		return nil, refused("You can remove only your own time off.")
	}
	if _, err := api.Exec(ctx, `DELETE FROM calendar_time_offs WHERE id = ?`, o.ID); err != nil {
		return nil, err
	}
	t, err := loadTeam(ctx, api)
	if err != nil {
		return nil, err
	}
	return map[string]any{"summary": fmt.Sprintf("Removed %s’s time off, %s.", t.name(o.UserID), o.span())}, nil
}
