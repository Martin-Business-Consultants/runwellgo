package leads

import (
	"context"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/mail"
	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// fill puts the lead's and the writer's words into a template's text.
func fill(text string, l *Lead, me, business string) string {
	myFirst := me
	if f := strings.Fields(me); len(f) > 0 {
		myFirst = f[0]
	}
	return strings.NewReplacer(
		"{{first_name}}", l.FirstName(), "{{name}}", orDefault(l.Name, l.DisplayName()), "{{company}}", orDefault(l.Company, "your business"),
		"{{my_first_name}}", myFirst, "{{my_name}}", me, "{{business}}", business,
	).Replace(text)
}

// pickTemplate is the template asked for, else the one named in the
// lead's follow-up, else the first.
func pickTemplate(list []Template, id int64, l *Lead) *Template {
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	if id != 0 {
		return nil
	}
	step := strings.ToLower(l.NextStep)
	for i := range list {
		if step != "" && strings.Contains(step, strings.ToLower(list[i].Name)) {
			return &list[i]
		}
	}
	if len(list) > 0 {
		return &list[0]
	}
	return nil
}

func draftEmail(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	l, err := loadLead(ctx, api, id)
	if err != nil {
		return nil, err
	}
	if l.Email == "" {
		return nil, refused(l.DisplayName() + " has no email address: add one first.")
	}
	tpls, err := loadTemplates(ctx, api)
	if err != nil {
		return nil, err
	}
	tid, _ := num(req.Query.Get("template_id"))
	t := pickTemplate(tpls, tid, l)
	if t == nil && tid != 0 {
		return nil, notFound("that template")
	}
	site, _ := api.Site(ctx)
	me := ""
	if req.Actor != nil {
		me = req.Actor.Name
	}
	out := map[string]any{"to": l.Email, "subject": "", "body": "", "template_id": nil, "templates": templatesJSON(tpls)}
	if t != nil {
		out["subject"], out["body"], out["template_id"] = fill(t.Subject, l, me, site.Name), fill(t.Body, l, me, site.Name), t.ID
	}
	out["summary"] = "To " + l.Email + ": " + str(out["subject"])
	return out, nil
}

// sendEmail sends a lead an email from the writer: the install's address
// under their name, replies to them and a copy in their inbox, so the
// conversation carries on there. It's logged on the lead.
func sendEmail(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	var sent mail.Message
	out, err := change(ctx, api, req, "email", func(w *world, l *Lead, b map[string]any) (map[string]bool, also, error) {
		if l.Email == "" {
			return nil, nil, refused(l.DisplayName() + " has no email address: add one first.")
		}
		if l.State == "won" {
			return nil, nil, refused("It's a client now: write to them from the client.")
		}
		site, _ := api.Site(ctx)
		me, myEmail := req.Actor.Name, ""
		if u, err := api.Records(ctx, plugin.Query{Type: "User", ID: req.Actor.ID}); err == nil && len(u) > 0 {
			myEmail = str(u[0]["email_address"])
		}
		subject := fill(str(b["subject"]), l, me, site.Name)
		text := strings.TrimSpace(fill(fmt.Sprint(orNil(b["body"])), l, me, site.Name))
		errs := fieldErrors{}
		if subject == "" {
			errs.add("subject", "can't be blank")
		}
		if text == "" {
			errs.add("body", "can't be blank")
		}
		if err := errs.err(); err != nil {
			return nil, nil, err
		}
		sent = mail.Message{FromName: me, ReplyTo: myEmail, To: []string{l.Email}, Subject: subject, Text: text, HTML: plainHTML(text)}
		if myEmail != "" {
			sent.Bcc = []string{myEmail}
		}
		done := ""
		_, newStep := b["next_step"]
		if truthy(b["done"]) && l.NextStep != "" {
			done = l.NextStep
			if !newStep {
				l.NextStep, l.NextStepOn = "", ""
			}
		}
		changed, err := w.apply(req, l, pick(b, "next_step", "next_step_on"))
		if err != nil {
			return nil, nil, err
		}
		if done != "" {
			changed["next_step"] = true
		}
		l.LastActivityAt = now()
		by := actorID(req)
		tid, _ := num(b["template_id"])
		return changed, func(tx plugin.Querier) error {
			if done != "" {
				if err := logLine(ctx, tx, l.ID, by, "step_done", "", map[string]any{"step": done}); err != nil {
					return err
				}
			}
			// Sent only once the history has it, so a failed write sends nothing;
			// a failed send leaves no history (the transaction rolls back).
			if err := logLine(ctx, tx, l.ID, by, "email", text, map[string]any{"sent": now(), "to": []string{l.Email}, "subject": subject, "template_id": nullID(tid)}); err != nil {
				return err
			}
			return api.Mail(ctx, sent)
		}, nil
	})
	if err != nil {
		return nil, err
	}
	if m, ok := out.(map[string]any); ok {
		m["summary"] = "Emailed " + strings.Join(sent.To, ", ") + ": “" + sent.Subject + "”."
	}
	return out, nil
}

// plainHTML is a plain email as HTML: its paragraphs, nothing more, so it
// reads like one a person wrote.
func plainHTML(text string) string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html><body style="font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:15px;line-height:1.55;color:#1B1E2E;">`)
	for p := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n") {
		b.WriteString(`<p style="margin:0 0 14px;">` + strings.ReplaceAll(html.EscapeString(p), "\n", "<br>") + `</p>`)
	}
	b.WriteString(`</body></html>`)
	return b.String()
}

// ---- the morning email ------------------------------------------------------------------

// digestTask sends the morning email at the settings' hour, once a day:
// each person with open leads hears which are due today or late and which
// are going cold; whoever's told of new leads also hears which nobody has.
func digestTask(ctx context.Context, api *plugin.API) error {
	w, err := load(ctx, api)
	if err != nil {
		return err
	}
	if !w.settings.DigestHour.Valid {
		return nil
	}
	local := time.Now().In(w.loc)
	if local.Hour() < int(w.settings.DigestHour.Int64) {
		return nil
	}
	// The day's mark goes in first, so a slow send isn't sent twice.
	if last, _, err := api.KVGet(ctx, "digest_sent_on"); err != nil || last == w.today {
		return err
	}
	if err := api.KVSet(ctx, "digest_sent_on", w.today); err != nil {
		return err
	}
	people := map[int64]bool{}
	for _, id := range w.notified(ctx, api) {
		people[id] = true
	}
	err = each(ctx, api, func(scan func(...any) error) error {
		var id int64
		err := scan(&id)
		people[id] = true
		return err
	}, `SELECT DISTINCT owner_id FROM leads_leads WHERE state = 'open' AND owner_id IS NOT NULL`)
	if err != nil {
		return err
	}
	for id := range people {
		if err := w.digestFor(ctx, api, id, false); err != nil {
			api.Log("leads digest: " + err.Error())
		}
	}
	return nil
}

func sendDigest(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	w, err := load(ctx, api)
	if err != nil {
		return nil, err
	}
	if err := w.digestFor(ctx, api, req.Actor.ID, true); err != nil {
		return nil, err
	}
	return map[string]any{"summary": "Sent you your leads."}, nil
}

// digestFor emails one person their leads; nothing when there's nothing,
// unless they asked.
func (w *world) digestFor(ctx context.Context, api *plugin.API, userID int64, asked bool) error {
	u, err := api.Records(ctx, plugin.Query{Type: "User", ID: userID})
	if err != nil || len(u) == 0 || str(u[0]["email_address"]) == "" || u[0]["active"] == false {
		return err
	}
	open, err := leadsWhere(ctx, api, `state = 'open' AND (owner_id = ? OR owner_id IS NULL) ORDER BY next_step_on IS NULL, next_step_on, created_at`, userID)
	if err != nil {
		return err
	}
	var due, cold, nobody []*Lead
	for _, l := range open {
		mine := l.OwnerID == userID
		switch {
		case mine && l.NextStepOn != "" && l.NextStepOn <= w.today:
			due = append(due, l)
		case mine && l.Attention(w.today, w.firstStage(), w.cold) == "going_cold":
			cold = append(cold, l)
		case !mine:
			nobody = append(nobody, l)
		}
	}
	told := false
	for _, id := range w.notified(ctx, api) {
		told = told || id == userID
	}
	if !told {
		nobody = nil
	}
	if len(due)+len(cold)+len(nobody) == 0 && !asked {
		return nil
	}
	site, _ := api.Site(ctx)
	base := strings.TrimRight(site.URL, "/")
	var text, body strings.Builder
	section := func(title string, list []*Lead, line func(*Lead) string) {
		if len(list) == 0 {
			return
		}
		text.WriteString(title + "\n")
		body.WriteString(`<p style="margin:20px 0 6px;font-weight:700;">` + html.EscapeString(title) + `</p><ul style="margin:0;padding-left:18px;">`)
		for _, l := range list {
			link := fmt.Sprintf("%s/leads/%d", base, l.ID)
			text.WriteString("- " + l.DisplayName() + ": " + line(l) + " " + link + "\n")
			body.WriteString(`<li style="margin:0 0 6px;"><a href="` + html.EscapeString(link) + `" style="color:#5D63CD;font-weight:600;">` +
				html.EscapeString(l.DisplayName()) + `</a>: ` + html.EscapeString(line(l)) + `</li>`)
		}
		text.WriteString("\n")
		body.WriteString(`</ul>`)
	}
	section("Due today or late", due, func(l *Lead) string {
		when := "today"
		if l.NextStepOn < w.today {
			when = "late, due " + shortDate(l.NextStepOn)
		}
		return orDefault(l.NextStep, "Follow up") + " (" + when + ")"
	})
	section("Going cold", cold, func(l *Lead) string {
		return "nobody in touch since " + l.lastTouch().In(w.loc).Format("Jan 2")
	})
	section("Nobody has these yet", nobody, func(l *Lead) string {
		if l.Source != "" {
			return "from " + l.Source + ", " + w.day(l.CreatedAt)
		}
		return "came in " + w.day(l.CreatedAt)
	})
	if len(due)+len(cold)+len(nobody) == 0 {
		text.WriteString("Nothing's due and nothing's going cold. ")
		body.WriteString(`<p>Nothing's due and nothing's going cold.</p>`)
	}
	subject := "Your leads today"
	if n := len(due); n > 0 {
		subject = strconv.Itoa(n) + " " + plural(n, "lead", "leads") + " to follow up today"
	}
	m := mail.Message{FromName: site.Name, To: []string{str(u[0]["email_address"])}, Subject: subject, Text: text.String(),
		HTML: `<!doctype html><html><body style="font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:15px;line-height:1.55;color:#1B1E2E;max-width:560px;margin:0 auto;padding:24px 16px;">` +
			`<p style="font-size:20px;font-weight:700;margin:0 0 4px;">` + html.EscapeString(subject) + `</p>` + body.String() +
			`<p style="margin:24px 0 0;color:#5B6175;font-size:12px;">Sent each morning by Leads in ` + html.EscapeString(site.Name) + `. <a href="` + html.EscapeString(base) + `/settings/leads" style="color:#5B6175;">Change when</a></p></body></html>`}
	return api.Mail(ctx, m)
}
