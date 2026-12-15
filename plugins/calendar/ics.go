package calendar

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// iCalendar (RFC 5545), both ways: written for a person's private feed, and
// read from a public holiday calendar.

// ---- writing ---------------------------------------------------------------------

// icsEvent is an all-day event, from one day to another.
type icsEvent struct {
	uid, starts, ends, summary, description, url string
}

// writeICS is the calendar's text: each event keeps its UID across fetches,
// so a calendar app updates it in place rather than adding it again.
func writeICS(name, host string, events []icsEvent) string {
	lines := []string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Runwell//Calendar 1.0.0//EN", "CALSCALE:GREGORIAN",
		"METHOD:PUBLISH", "X-WR-CALNAME:" + escapeICS(name), "X-PUBLISHED-TTL:PT1H"}
	stamp := time.Now().UTC().Format("20060102T150405Z")
	for _, e := range events {
		start, _ := parseDay(e.starts)
		end, _ := parseDay(e.ends)
		lines = append(lines, "BEGIN:VEVENT", "UID:"+e.uid+"@"+host, "DTSTAMP:"+stamp,
			"DTSTART;VALUE=DATE:"+start.Format("20060102"), "DTEND;VALUE=DATE:"+end.AddDate(0, 0, 1).Format("20060102"),
			"SUMMARY:"+escapeICS(e.summary))
		if e.description != "" {
			lines = append(lines, "DESCRIPTION:"+escapeICS(e.description))
		}
		if e.url != "" {
			lines = append(lines, "URL:"+e.url)
		}
		lines = append(lines, "TRANSP:TRANSPARENT", "END:VEVENT")
	}
	lines = append(lines, "END:VCALENDAR")
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(foldICS(l))
		b.WriteString("\r\n")
	}
	return b.String()
}

// escapeICS escapes a text value's backslashes, semicolons, commas and
// newlines.
func escapeICS(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, ";", `\;`)
	s = strings.ReplaceAll(s, ",", `\,`)
	s = strings.ReplaceAll(s, "\r\n", `\n`)
	return strings.ReplaceAll(s, "\n", `\n`)
}

// foldICS breaks a line longer than 75 octets, each part after the first
// starting with a space.
func foldICS(line string) string {
	if len(line) <= 75 {
		return line
	}
	var parts []string
	var cur strings.Builder
	for _, r := range line {
		limit := 75
		if len(parts) > 0 {
			limit = 74
		}
		if cur.Len()+len(string(r)) > limit {
			parts = append(parts, cur.String())
			cur.Reset()
		}
		cur.WriteRune(r)
	}
	parts = append(parts, cur.String())
	return strings.Join(parts, "\r\n ")
}

// ---- reading ---------------------------------------------------------------------

// readEvent is an event read from a calendar: all day by its dates, or
// timed (its dates the days it touches).
type readEvent struct {
	title            string
	startsOn, endsOn string
	allDay, free     bool
}

var icsDays = map[string]time.Weekday{"MO": time.Monday, "TU": time.Tuesday, "WE": time.Wednesday, "TH": time.Thursday, "FR": time.Friday, "SA": time.Saturday, "SU": time.Sunday}

var icsLine = regexp.MustCompile(`^([A-Z-]+)((?:;[^:]*)?):(.*)$`)

const maxOccurrences = 20000

type icsProp struct {
	params map[string]string
	value  string
}

// readICS is the events of a calendar's text with any day from one day to
// another. Repeating events are expanded for the rules calendars use most
// (daily, weekly, monthly or yearly; INTERVAL, BYDAY, COUNT, UNTIL) less
// their exceptions (EXDATE); rarer rules give their first occurrence.
// Cancelled events are left out.
func readICS(text, from, to string) []readEvent {
	text = strings.NewReplacer("\r\n ", "", "\r\n\t", "", "\n ", "", "\n\t", "").Replace(text)
	var events []map[string][]icsProp
	var cur map[string][]icsProp
	for line := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimRight(line, "\r")
		switch line {
		case "BEGIN:VEVENT":
			cur = map[string][]icsProp{}
			continue
		case "END:VEVENT":
			if cur != nil {
				events = append(events, cur)
			}
			cur = nil
			continue
		}
		m := icsLine.FindStringSubmatch(line)
		if cur == nil || m == nil {
			continue
		}
		params := map[string]string{}
		for p := range strings.SplitSeq(strings.TrimPrefix(m[2], ";"), ";") {
			if k, v, ok := strings.Cut(p, "="); ok {
				params[k] = v
			}
		}
		if m[1] == "EXDATE" {
			for v := range strings.SplitSeq(m[3], ",") {
				cur["EXDATE"] = append(cur["EXDATE"], icsProp{params, v})
			}
		} else if _, seen := cur[m[1]]; !seen {
			cur[m[1]] = []icsProp{{params, m[3]}}
		}
	}
	var out []readEvent
	for _, e := range events {
		if first(e, "STATUS").value == "CANCELLED" || len(e["DTSTART"]) == 0 {
			continue
		}
		for _, ev := range occurrences(e, from) {
			if ev.startsOn <= to && ev.endsOn >= from {
				out = append(out, ev)
			}
		}
	}
	return out
}

func first(e map[string][]icsProp, name string) icsProp {
	if list := e[name]; len(list) > 0 {
		return list[0]
	}
	return icsProp{}
}

// moment reads a DTSTART, DTEND or EXDATE: a date (VALUE=DATE, or a bare
// yyyymmdd), else a time (its day is what counts here).
func moment(p icsProp) (time.Time, bool, bool) {
	v := strings.TrimSpace(p.value)
	if p.params["VALUE"] == "DATE" || len(v) == 8 {
		if len(v) < 8 {
			return time.Time{}, false, false
		}
		t, err := time.Parse("20060102", v[:8])
		return t, true, err == nil
	}
	loc := time.UTC
	if tz := p.params["TZID"]; tz != "" {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}
	t, err := time.ParseInLocation("20060102T150405", strings.TrimSuffix(v, "Z"), loc)
	return t, false, err == nil
}

func occurrences(e map[string][]icsProp, from string) []readEvent {
	start, allDay, ok := moment(first(e, "DTSTART"))
	if !ok {
		return nil
	}
	length := time.Duration(0)
	if allDay {
		length = 24 * time.Hour
	}
	if end, _, ok := moment(first(e, "DTEND")); ok && end.After(start) {
		length = end.Sub(start)
	}
	title := unescapeICS(first(e, "SUMMARY").value)
	if title == "" {
		title = "Busy"
	}
	free := first(e, "TRANSP").value == "TRANSPARENT"
	excluded := map[string]bool{}
	for _, p := range e["EXDATE"] {
		if t, _, ok := moment(p); ok {
			excluded[t.Format(day)] = true
		}
	}
	var out []readEvent
	for _, s := range starts(start, first(e, "RRULE").value, from) {
		if excluded[s.Format(day)] {
			continue
		}
		end := s.Add(length)
		ev := readEvent{title: title, startsOn: s.Format(day), allDay: allDay, free: free}
		if allDay {
			ev.endsOn = max(end.AddDate(0, 0, -1).Format(day), ev.startsOn)
		} else {
			ev.endsOn = max(end.Format(day), ev.startsOn)
		}
		out = append(out, ev)
	}
	return out
}

// starts are each start of a repeating event from a month before the
// window on (or the one start of a single event). COUNT counts from the
// first, so a meeting repeated daily for years still reaches today.
func starts(start time.Time, rule, from string) []time.Time {
	if rule == "" {
		return []time.Time{start}
	}
	parts := map[string]string{}
	for p := range strings.SplitSeq(rule, ";") {
		if k, v, ok := strings.Cut(p, "="); ok {
			parts[k] = v
		}
	}
	interval := max(1, int(asInt(parts["INTERVAL"])))
	count, hasCount := 0, parts["COUNT"] != ""
	if hasCount {
		count, _ = strconv.Atoi(parts["COUNT"])
	}
	last := addDays(from, 3*366)
	if u := parts["UNTIL"]; u != "" {
		if t, _, ok := moment(icsProp{params: map[string]string{}, value: u}); ok {
			last = min(last, t.Format(day))
		}
	}
	keepFrom := addDays(from, -31)
	var weekdays []time.Weekday
	for d := range strings.SplitSeq(parts["BYDAY"], ",") {
		if w, ok := icsDays[strings.TrimLeft(d, "+-0123456789")]; ok && !slices.Contains(weekdays, w) {
			weekdays = append(weekdays, w)
		}
	}
	var kept []time.Time
	seen := 0
	take := func(t time.Time) bool {
		d := t.Format(day)
		if d > last || (hasCount && seen >= count) || seen >= maxOccurrences {
			return false
		}
		seen++
		if d >= keepFrom {
			kept = append(kept, t)
		}
		return true
	}
	switch parts["FREQ"] {
	case "DAILY":
		for n := 0; take(start.AddDate(0, 0, n*interval)); n++ {
		}
	case "WEEKLY":
		if len(weekdays) == 0 {
			weekdays = []time.Weekday{start.Weekday()}
		}
		slices.Sort(weekdays)
		weekStart := start.AddDate(0, 0, -int(start.Weekday()))
	weeks:
		for w := 0; ; w++ {
			base := weekStart.AddDate(0, 0, w*7*interval)
			for _, wd := range weekdays {
				c := base.AddDate(0, 0, int(wd))
				if c.Before(start) {
					continue
				}
				if !take(c) {
					break weeks
				}
			}
		}
	case "MONTHLY":
		for n := 0; take(start.AddDate(0, n*interval, 0)); n++ {
		}
	case "YEARLY":
		for n := 0; take(start.AddDate(n*interval, 0, 0)); n++ {
		}
	default:
		kept = append(kept, start)
	}
	return kept
}

var icsEscaped = regexp.MustCompile(`\\([,;\\])`)

func unescapeICS(s string) string {
	s = strings.ReplaceAll(s, `\n`, " ")
	s = strings.ReplaceAll(s, `\N`, " ")
	s = icsEscaped.ReplaceAllString(s, "$1")
	return strings.Join(strings.Fields(s), " ")
}

// words is an error said for people to read.
type words string

func (w words) Error() string { return string(w) }

// fetchCalendar reads a calendar from its link: https only (webcal:// is
// read as https://), at most 2 MB, and a calendar it must be. Its errors
// are in words, for the settings page.
func fetchCalendar(ctx context.Context, api *plugin.API, link string) (string, error) {
	link = strings.TrimSpace(link)
	if strings.HasPrefix(strings.ToLower(link), "webcal://") {
		link = "https://" + link[len("webcal://"):]
	}
	u, err := url.Parse(link)
	if err != nil {
		return "", words("That isn't a link")
	}
	if u.Scheme != "https" || u.Host == "" {
		return "", words("The link should start with https://")
	}
	client, err := api.PublicHTTP()
	if err != nil {
		return "", words("The calendar can’t reach other sites: grant it Reach public sites in Settings › Plugins")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", words("That isn't a link")
	}
	req.Header.Set("User-Agent", "Runwell Calendar/1.0.0")
	req.Header.Set("Accept", "text/calendar")
	res, err := client.Do(req)
	if err != nil {
		return "", words("The calendar couldn’t be reached")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return "", words("The calendar answered " + res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 2<<20+1))
	if err != nil {
		return "", words("The calendar couldn’t be read")
	}
	if len(b) > 2<<20 {
		return "", words("The calendar is over 2 MB")
	}
	if !strings.Contains(string(b), "BEGIN:VCALENDAR") {
		return "", words("That link isn't a calendar (.ics)")
	}
	return strings.ToValidUTF8(string(b), "�"), nil
}
