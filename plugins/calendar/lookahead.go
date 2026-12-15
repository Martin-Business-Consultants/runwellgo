package calendar

import (
	"context"
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/mail"
	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// nightly reads the holiday calendar again and, on Monday (in the install's
// zone, once), sends everyone their week.
func nightly(ctx context.Context, api *plugin.API) error {
	syncHolidays(ctx, api)
	return sendLookAhead(ctx, api, false)
}

// lookAhead is a person's week ahead: their open work due this week (and
// how much is overdue), who's out and the holidays, and any clash (their
// work due on a day they're out).
type lookAhead struct {
	person   *person
	from, to string
	tasks    []*task
	overdue  int
	out      []*timeOff
	holidays []*holiday
}

func (l *lookAhead) clashes() []*task {
	var out []*task
	for _, t := range l.tasks {
		if l.outOn(t.Due) {
			out = append(out, t)
		}
	}
	return out
}

// outOn is whether the person's out on a day: a holiday, or their time off.
func (l *lookAhead) outOn(d string) bool {
	for _, h := range l.holidays {
		if h.Date == d {
			return true
		}
	}
	for _, o := range l.out {
		if o.UserID == l.person.ID && o.covers(d) {
			return true
		}
	}
	return false
}

// worth is whether there's anything in the week: nothing is sent to
// someone with nothing in it.
func (l *lookAhead) worth() bool {
	return len(l.tasks) > 0 || l.overdue > 0 || len(l.out) > 0 || len(l.holidays) > 0
}

func buildLookAhead(ctx context.Context, api *plugin.API, p *person, from string, out []*timeOff, holidays []*holiday) (*lookAhead, error) {
	l := &lookAhead{person: p, from: from, to: addDays(from, 6), out: out, holidays: holidays}
	list, err := api.Records(ctx, plugin.Query{Type: "Todo", OwnerID: p.ID, Open: true, From: l.from, To: l.to, Limit: 500})
	if err != nil {
		return nil, err
	}
	for _, m := range list {
		l.tasks = append(l.tasks, taskFrom(m))
	}
	late, err := api.Records(ctx, plugin.Query{Type: "Todo", OwnerID: p.ID, Open: true, To: addDays(from, -1), Limit: 500})
	if err != nil {
		return nil, err
	}
	l.overdue = len(late)
	return l, nil
}

// sendLookAhead sends the week to everyone with something in it, once each
// Monday when the settings turn it on (force sends it now, whatever the day).
func sendLookAhead(ctx context.Context, api *plugin.API, force bool) error {
	s, err := loadSettings(ctx, api)
	if err != nil {
		return err
	}
	now := today(ctx, api)
	d, _ := parseDay(now)
	if !force && (!s.LookAhead || d.Weekday() != time.Monday || s.LookAheadSentOn == now) {
		return nil
	}
	if _, err := api.Exec(ctx, `UPDATE calendar_settings SET look_ahead_sent_on = ?, updated_at = ? WHERE id = ?`, now, stamp(), s.ID); err != nil {
		return err
	}
	t, err := loadTeam(ctx, api)
	if err != nil {
		return err
	}
	out, err := timeOffsBetween(ctx, api, now, addDays(now, 6), 0)
	if err != nil {
		return err
	}
	holidays, err := holidaysBetween(ctx, api, now, addDays(now, 6))
	if err != nil {
		return err
	}
	site, err := api.Site(ctx)
	if err != nil {
		return err
	}
	for _, p := range t.active {
		if p.Email == "" || p.Role == "client" {
			continue
		}
		l, err := buildLookAhead(ctx, api, p, now, out, holidays)
		if err != nil {
			return err
		}
		if !l.worth() {
			continue
		}
		if err := api.Mail(ctx, l.message(t, site)); err != nil {
			api.Log(fmt.Sprintf("look-ahead to %s: %v", p.Email, err))
		}
	}
	return nil
}

// message is the week as an email.
func (l *lookAhead) message(t *team, site plugin.Site) mail.Message {
	clashes := l.clashes()
	subject := fmt.Sprintf("Your week: %d due", len(l.tasks))
	if len(clashes) > 0 {
		subject += fmt.Sprintf(", %d while you're out", len(clashes))
	}
	first := strings.Fields(l.person.Name)
	name := l.person.Name
	if len(first) > 0 {
		name = first[0]
	}
	link := strings.TrimRight(site.URL, "/") + "/calendar?view=week"

	var text, body strings.Builder
	fmt.Fprintf(&text, "Your week, %s\n", name)
	fmt.Fprintf(&body, `<h1 style="font-size:20px">Your week, %s</h1>`, html.EscapeString(name))
	if len(clashes) > 0 {
		var on []string
		for _, c := range clashes {
			d, _ := parseDay(c.Due)
			on = append(on, fmt.Sprintf("%s (%s)", c.Title, d.Format("Mon")))
		}
		line := "Due on a day you're out: " + sentence(on) + "."
		fmt.Fprintf(&text, "\n%s\n", line)
		fmt.Fprintf(&body, `<p style="color:#C2362B">%s</p>`, html.EscapeString(line))
	}
	text.WriteString("\nDue this week:\n")
	body.WriteString("<p><strong>Due this week</strong></p>")
	if len(l.tasks) == 0 {
		text.WriteString("Nothing of yours is due this week.\n")
		body.WriteString("<p>Nothing of yours is due this week.</p>")
	} else {
		body.WriteString("<ul>")
		for _, task := range l.tasks {
			line := weekday(task.Due) + ": " + task.Title
			if task.ETitle != "" {
				line += " (" + task.ETitle + ")"
			}
			fmt.Fprintf(&text, "- %s\n", line)
			fmt.Fprintf(&body, "<li>%s</li>", html.EscapeString(line))
		}
		body.WriteString("</ul>")
	}
	if l.overdue > 0 {
		fmt.Fprintf(&text, "\n%d overdue from before.\n", l.overdue)
		fmt.Fprintf(&body, "<p>%d overdue from before.</p>", l.overdue)
	}
	if len(l.out) > 0 || len(l.holidays) > 0 {
		text.WriteString("\nAway:\n")
		body.WriteString("<p><strong>Away</strong></p><ul>")
		var lines []string
		for _, h := range l.holidays {
			lines = append(lines, weekday(h.Date)+": "+h.Name+" (everyone)")
		}
		for _, o := range l.out {
			line := t.name(o.UserID) + ": " + o.span()
			if o.HalfDay {
				line += " (half day)"
			}
			lines = append(lines, line)
		}
		for _, line := range lines {
			fmt.Fprintf(&text, "- %s\n", line)
			fmt.Fprintf(&body, "<li>%s</li>", html.EscapeString(line))
		}
		body.WriteString("</ul>")
	}
	fmt.Fprintf(&text, "\nOpen the calendar: %s\n", link)
	fmt.Fprintf(&body, `<p><a href="%s">Open the calendar</a></p>`, html.EscapeString(link))
	return mail.Message{To: []string{l.person.Email}, Subject: subject, Text: text.String(), HTML: body.String()}
}

// sentence joins words as people write them: "a", "a and b", "a, b and c".
func sentence(list []string) string {
	switch len(list) {
	case 0:
		return ""
	case 1:
		return list[0]
	}
	return strings.Join(list[:len(list)-1], ", ") + " and " + list[len(list)-1]
}
