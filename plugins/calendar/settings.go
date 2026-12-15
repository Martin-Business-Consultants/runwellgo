package calendar

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// The calendar's settings for the install (Settings › Calendar), one row:
// how much open work due in a day is too much for one person, whether
// everyone gets a Monday look-ahead, and a public holiday calendar to
// follow. Holidays are days off for everyone, added by hand or read from
// that calendar; on one everyone counts as out.
type settingsRow struct {
	ID              int64
	WorkloadLimit   int
	LookAhead       bool
	LookAheadSentOn string
	HolidaysURL     string
	HolidaysSynced  string
	HolidaysError   string
}

// loadSettings is the row, made with its defaults the first time.
func loadSettings(ctx context.Context, api *plugin.API) (*settingsRow, error) {
	var s settingsRow
	err := api.QueryRow(ctx, `SELECT id, workload_limit, look_ahead, COALESCE(look_ahead_sent_on, ''), COALESCE(holidays_url, ''), COALESCE(holidays_synced_at, ''), COALESCE(holidays_error, '')
		FROM calendar_settings ORDER BY id LIMIT 1`).Scan(&s.ID, &s.WorkloadLimit, &s.LookAhead, &s.LookAheadSentOn, &s.HolidaysURL, &s.HolidaysSynced, &s.HolidaysError)
	if errors.Is(err, sql.ErrNoRows) {
		now := stamp()
		res, err := api.Exec(ctx, `INSERT INTO calendar_settings (workload_limit, look_ahead, created_at, updated_at) VALUES (5, 0, ?, ?)`, now, now)
		if err != nil {
			return nil, err
		}
		id, _ := res.LastInsertId()
		return &settingsRow{ID: id, WorkloadLimit: 5}, nil
	}
	s.LookAheadSentOn = dateOnly(s.LookAheadSentOn)
	return &s, err
}

// holiday is a day off for everyone: by hand (manual) or from the holiday
// calendar (feed).
type holiday struct {
	ID     int64
	Date   string
	Name   string
	Source string
}

func (h *holiday) json() map[string]any {
	return map[string]any{"id": h.ID, "date": h.Date, "name": h.Name, "source": h.Source}
}

func queryHolidays(ctx context.Context, api *plugin.API, where string, limit int, args ...any) ([]*holiday, error) {
	rows, err := api.Query(ctx, `SELECT id, date, name, source FROM calendar_holidays WHERE `+where+` ORDER BY date, name LIMIT `+strconv.Itoa(limit), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*holiday
	for rows.Next() {
		var h holiday
		if err := rows.Scan(&h.ID, &h.Date, &h.Name, &h.Source); err != nil {
			return nil, err
		}
		h.Date = dateOnly(h.Date)
		out = append(out, &h)
	}
	return out, rows.Err()
}

func holidaysBetween(ctx context.Context, api *plugin.API, from, to string) ([]*holiday, error) {
	return queryHolidays(ctx, api, `date >= ? AND date <= ?`, 1000, from, to)
}

// settingsJSON is show_calendar_settings: the settings and the holidays
// coming up.
func settingsJSON(ctx context.Context, api *plugin.API) (map[string]any, error) {
	s, err := loadSettings(ctx, api)
	if err != nil {
		return nil, err
	}
	upcoming, err := queryHolidays(ctx, api, `date >= ?`, 60, today(ctx, api))
	if err != nil {
		return nil, err
	}
	list := []map[string]any{}
	for _, h := range upcoming {
		list = append(list, h.json())
	}
	on, following := "off", "no holiday calendar"
	if s.LookAhead {
		on = "on"
	}
	if s.HolidaysURL != "" {
		following = "following a holiday calendar"
	}
	out := map[string]any{
		"summary":        fmt.Sprintf("Workload limit %d a day; Monday look-ahead %s; %s; %d holidays coming up.", s.WorkloadLimit, on, following, len(list)),
		"workload_limit": s.WorkloadLimit, "look_ahead": s.LookAhead, "holidays_url": nullStr(s.HolidaysURL), "holidays": list,
		"holidays_synced_at": nullStr(s.HolidaysSynced),
	}
	if s.HolidaysError != "" {
		out["holidays_error"] = s.HolidaysError
	}
	return out, nil
}

func showSettings(ctx context.Context, api *plugin.API, _ *plugin.Request) (any, error) {
	return settingsJSON(ctx, api)
}

var calendarLink = regexp.MustCompile(`(?i)^(https|webcal)://\S+$`)

// saveSettings is update_calendar_settings; a new holiday calendar is read
// in the background.
func saveSettings(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	b, err := body(req, "setting")
	if err != nil {
		return nil, err
	}
	s, err := loadSettings(ctx, api)
	if err != nil {
		return nil, err
	}
	was := s.HolidaysURL
	inv := invalid{}
	if v, ok := b["workload_limit"]; ok {
		n := asInt(v)
		if str(v) == "" || n < 1 || n > 50 || strconv.FormatInt(n, 10) != str(v) {
			inv.add("workload_limit", "must be in 1..50")
		}
		s.WorkloadLimit = int(n)
	}
	if v, ok := b["look_ahead"]; ok {
		s.LookAhead = truthy(v)
	}
	if v, ok := b["holidays_url"]; ok {
		s.HolidaysURL = str(v)
		if s.HolidaysURL != "" && !calendarLink.MatchString(s.HolidaysURL) {
			inv.add("holidays_url", "should start with https://")
		}
	}
	if err := inv.err(); err != nil {
		return nil, err
	}
	if _, err := api.Exec(ctx, `UPDATE calendar_settings SET workload_limit = ?, look_ahead = ?, holidays_url = ?, updated_at = ? WHERE id = ?`,
		s.WorkloadLimit, s.LookAhead, nullStr(s.HolidaysURL), stamp(), s.ID); err != nil {
		return nil, err
	}
	reading := ""
	if s.HolidaysURL != was {
		if err := api.Background("calendar.holidays", func(ctx context.Context, api *plugin.API) { syncHolidays(ctx, api) }); err != nil {
			return nil, err
		}
		if s.HolidaysURL != "" {
			reading = "; reading the holiday calendar now"
		}
	}
	out, err := settingsJSON(ctx, api)
	if err != nil {
		return nil, err
	}
	out["summary"] = "The calendar’s settings are saved" + reading + "."
	return out, nil
}

// addHoliday is add_holiday: a day off for everyone, by hand.
func addHoliday(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	b, err := body(req, "holiday")
	if err != nil {
		return nil, err
	}
	name := strings.Join(strings.Fields(str(b["name"])), " ")
	if utf8.RuneCountInString(name) > 80 {
		name = string([]rune(name)[:79]) + "…"
	}
	inv := invalid{}
	d, ok := parseDay(str(b["date"]))
	switch {
	case str(b["date"]) == "":
		inv.add("date", "can't be blank")
	case !ok:
		inv.add("date", "is not a date")
	}
	if name == "" {
		inv.add("name", "can't be blank")
	}
	if err := inv.err(); err != nil {
		return nil, err
	}
	now := stamp()
	res, err := api.Exec(ctx, `INSERT INTO calendar_holidays (date, name, source, created_at, updated_at) VALUES (?, ?, 'manual', ?, ?)`, d.Format(day), name, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	h := &holiday{ID: id, Date: d.Format(day), Name: name, Source: "manual"}
	return map[string]any{"summary": fmt.Sprintf("%s, %s, is a day off for everyone.", name, long(h.Date)), "holiday": h.json()}, nil
}

// removeHoliday is remove_holiday: only one added by hand (the holiday
// calendar's come and go with it).
func removeHoliday(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := idParam(req)
	if err != nil {
		return nil, err
	}
	list, err := queryHolidays(ctx, api, `id = ?`, 1, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, notFound("that holiday")
	}
	h := list[0]
	if h.Source != "manual" {
		return nil, &answerError{status: 409, code: "refused", msg: h.Name + " comes from the holiday calendar; stop following it to remove it."}
	}
	if _, err := api.Exec(ctx, `DELETE FROM calendar_holidays WHERE id = ?`, h.ID); err != nil {
		return nil, err
	}
	return map[string]any{"summary": "Removed " + h.Name + "."}, nil
}

// syncHolidays reads the holiday calendar again, replacing the holidays it
// gave before (this year to two years ahead), and records the error, in
// words, when it can't. With no calendar followed, its holidays go.
func syncHolidays(ctx context.Context, api *plugin.API) {
	s, err := loadSettings(ctx, api)
	if err != nil {
		api.Log("holidays: " + err.Error())
		return
	}
	if s.HolidaysURL == "" {
		_, _ = api.Exec(ctx, `DELETE FROM calendar_holidays WHERE source = 'feed'`)
		_, _ = api.Exec(ctx, `UPDATE calendar_settings SET holidays_synced_at = NULL, holidays_error = NULL WHERE id = ?`, s.ID)
		return
	}
	text, err := fetchCalendar(ctx, api, s.HolidaysURL)
	if err != nil {
		_, _ = api.Exec(ctx, `UPDATE calendar_settings SET holidays_error = ?, updated_at = ? WHERE id = ?`, err.Error(), stamp(), s.ID)
		return
	}
	now := today(ctx, api)
	start, _ := parseDay(now)
	from := fmt.Sprintf("%d-01-01", start.Year())
	events := readICS(text, from, addDays(now, 731))
	err = api.Tx(ctx, func(tx plugin.Querier) error {
		if _, err := tx.Exec(ctx, `DELETE FROM calendar_holidays WHERE source = 'feed'`); err != nil {
			return err
		}
		at := stamp()
		for _, e := range events {
			if !e.allDay {
				continue
			}
			name := e.title
			if utf8.RuneCountInString(name) > 80 {
				name = string([]rune(name)[:79]) + "…"
			}
			for _, d := range days(e.startsOn, e.endsOn) {
				if _, err := tx.Exec(ctx, `INSERT INTO calendar_holidays (date, name, source, created_at, updated_at) VALUES (?, ?, 'feed', ?, ?)`, d, name, at, at); err != nil {
					return err
				}
			}
		}
		_, err := tx.Exec(ctx, `UPDATE calendar_settings SET holidays_synced_at = ?, holidays_error = NULL, updated_at = ? WHERE id = ?`, at, at, s.ID)
		return err
	})
	if err != nil {
		api.Log("holidays: " + err.Error())
	}
}
