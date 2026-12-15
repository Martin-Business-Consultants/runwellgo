package leads

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// standard are the fields every form has, with the usual other spellings
// (Capture::STANDARD).
var standard = []struct {
	field string
	names []string
}{
	{"name", []string{"name", "full_name"}}, {"email", []string{"email", "email_address"}}, {"phone", []string{"phone", "phone_number", "tel"}},
	{"company", []string{"company", "business", "organization", "organisation"}}, {"website", []string{"website", "website_url", "url"}},
	{"message", []string{"message", "comments", "notes", "body"}}, {"source", []string{"source", "form"}},
	{"external_id", []string{"external_id", "submission_id"}},
}

var referralFields = []string{"referral_company", "referral_contact", "referral_website", "referral_email", "referral_phone", "referral_services"}

var fieldName = regexp.MustCompile(`^[\w.-]{1,60}$`)

const (
	maxDetails = 60
	maxValue   = 2000
)

func captureAnswer(status int, b map[string]any) (*plugin.Response, error) {
	return plugin.JSON(status, b), nil
}

// capture is where a website's form posts (POST /leads/capture/<key>, JSON
// or form fields, no sign-in). It answers 201 {ok, id, outcome} for a new
// lead, 200 when it joined one (again, returned, duplicate), 422 when
// there's no name, email or company and 404 for a form that's gone (the
// host answers 429 past 30 a minute from one address, as every public
// route).
func capture(ctx context.Context, api *plugin.API, req *plugin.Request) (*plugin.Response, error) {
	if err := ensure(ctx, api); err != nil {
		return nil, err
	}
	var formID int64
	var formName string
	if err := api.QueryRow(ctx, `SELECT id, name FROM leads_capture_keys WHERE token = ?`, req.Params["token"]).Scan(&formID, &formName); err != nil {
		return captureAnswer(http.StatusNotFound, map[string]any{"ok": false, "errors": []string{"There's no form at this address."}})
	}
	fields := formFields(req)
	attrs, details := captureAttributes(fields)
	if attrs["source"] == "" {
		attrs["source"] = formName
	}
	w, err := load(ctx, api)
	if err != nil {
		return nil, err
	}
	var lead *Lead
	outcome := "created"
	err = api.Tx(ctx, func(tx plugin.Querier) error {
		if ext := attrs["external_id"]; ext != "" {
			var id int64
			if tx.QueryRow(ctx, `SELECT id FROM leads_leads WHERE external_id = ?`, ext).Scan(&id) == nil {
				lead, outcome = &Lead{ID: id}, "duplicate"
				return nil
			}
		}
		if email := strings.ToLower(attrs["email"]); email != "" {
			var id int64
			if tx.QueryRow(ctx, `SELECT id FROM leads_leads WHERE email = ? AND state != 'won' ORDER BY created_at DESC, id DESC LIMIT 1`, email).Scan(&id) == nil {
				l, err := loadLead(ctx, tx, id)
				if err != nil {
					return err
				}
				lead, outcome = l, "again"
				if l.State == "lost" {
					outcome = "returned"
				}
				return w.cameBack(ctx, tx, l, attrs, details)
			}
		}
		l := &Lead{State: "open", Details: details, Submissions: 1, LastSubmittedAt: now()}
		b := map[string]any{}
		for k, v := range attrs {
			if k != "external_id" {
				b[k] = v
			}
		}
		l.ExternalID = attrs["external_id"]
		changed, err := w.apply(req, l, b)
		if err != nil {
			return err
		}
		lead = l
		return w.save(ctx, tx, l, changed, 0)
	})
	if err != nil {
		if res, aerr := answer(err); aerr == nil && res.Status == http.StatusUnprocessableEntity {
			return captureAnswer(http.StatusUnprocessableEntity, map[string]any{"ok": false, "errors": []string{"Give a name, an email or a company."}})
		}
		return nil, err
	}
	if outcome != "duplicate" {
		_, _ = api.Exec(ctx, `UPDATE leads_capture_keys SET leads_count = leads_count + 1, last_used_at = ? WHERE id = ?`, now(), formID)
	}
	if outcome == "created" || outcome == "returned" {
		w.announce(ctx, api, lead, outcome == "returned")
	}
	status := http.StatusOK
	if outcome == "created" {
		status = http.StatusCreated
	}
	return captureAnswer(status, map[string]any{"ok": true, "id": lead.ID, "outcome": outcome})
}

// cameBack adds a second form to the lead it's from: its history, the
// gaps it fills, and a lost lead reopened.
func (w *world) cameBack(ctx context.Context, tx plugin.Querier, l *Lead, attrs map[string]string, details map[string]any) error {
	returned := l.State == "lost"
	changed := map[string]bool{}
	if returned {
		changed = w.reopen(l, "Reply: they wrote again")
		l.StageID = w.firstStage()
	}
	fill := map[string]*string{"name": &l.Name, "phone": &l.Phone, "company": &l.Company, "website": &l.Website}
	for k, dst := range fill {
		if *dst == "" {
			*dst = attrs[k]
		}
	}
	maps.Copy(l.Details, details)
	l.Submissions++
	l.LastSubmittedAt, l.LastActivityAt = now(), now()
	if err := w.save(ctx, tx, l, changed, 0); err != nil {
		return err
	}
	if returned {
		if err := logLine(ctx, tx, l.ID, 0, "reopened", "", nil); err != nil {
			return err
		}
	}
	data := map[string]any{}
	if s := attrs["source"]; s != "" {
		data["source"] = s
	}
	if e := attrs["external_id"]; e != "" {
		data["external_id"] = e
	}
	return logLine(ctx, tx, l.ID, 0, "submitted", attrs["message"], data)
}

// announce tells whoever hears of new leads that one came in, or came back.
func (w *world) announce(ctx context.Context, api *plugin.API, l *Lead, returned bool) {
	title := "New lead: " + l.DisplayName()
	if returned {
		title = l.DisplayName() + " came back"
	}
	body := l.Message
	if len(body) > 280 {
		body = body[:280] + "…"
	}
	if body == "" {
		body = orDefault(l.Source, "From a form")
	}
	for _, id := range w.notified(ctx, api) {
		_ = api.Notify(ctx, plugin.Notification{UserID: id, Title: title, Body: body, Path: fmt.Sprintf("/leads/%d", l.ID),
			Source: "Leads", Subject: l.DisplayName(), Group: "leads:new", Email: true})
	}
}

// formFields are what the form sent, as JSON or form fields: names of
// letters, digits, dots and dashes, values cut to 2,000 characters.
func formFields(req *plugin.Request) map[string]string {
	out := map[string]string{}
	add := func(k string, v any) {
		if !fieldName.MatchString(k) {
			return
		}
		var s string
		switch x := v.(type) {
		case string:
			s = x
		case float64, bool:
			s = fmt.Sprint(x)
		default:
			return
		}
		if s = strings.TrimSpace(s); s != "" {
			if len(s) > maxValue {
				s = s[:maxValue]
			}
			out[k] = s
		}
	}
	if strings.Contains(req.Headers["Content-Type"], "json") {
		var m map[string]any
		if json.Unmarshal(req.Body, &m) == nil {
			for k, v := range m {
				add(k, v)
			}
		}
		return out
	}
	vals, _ := url.ParseQuery(string(req.Body))
	for k, v := range vals {
		if len(v) > 0 {
			add(k, v[0])
		}
	}
	return out
}

// captureAttributes are the lead's fields and its details: everything else
// the form sent (campaign, click ids, landing page, its own questions). A
// referral is the business referred, with the sender kept as who referred
// them.
func captureAttributes(f map[string]string) (map[string]string, map[string]any) {
	std := map[string]string{}
	used := map[string]bool{"cf-turnstile-response": true}
	for _, s := range standard {
		for _, n := range s.names {
			used[n] = true
			if v := f[n]; v != "" && std[s.field] == "" {
				std[s.field] = v
			}
		}
	}
	attrs := std
	if f["referral_company"] != "" || f["referral_contact"] != "" {
		for _, n := range referralFields {
			used[n] = true
		}
		msg := strings.TrimSpace(strings.Join(slices.DeleteFunc([]string{f["referral_services"], std["message"]}, func(s string) bool { return s == "" }), "\n\n"))
		attrs = map[string]string{"name": f["referral_contact"], "email": f["referral_email"], "phone": f["referral_phone"],
			"company": f["referral_company"], "website": f["referral_website"], "message": msg, "source": std["source"],
			"external_id": std["external_id"], "referrer_name": orDefault(std["name"], std["company"]), "referrer_email": std["email"]}
	}
	details := map[string]any{}
	keys := slices.Sorted(maps.Keys(f))
	for _, k := range keys {
		if !used[k] && len(details) < maxDetails {
			details[k] = f[k]
		}
	}
	for k, v := range attrs {
		if v == "" {
			delete(attrs, k)
		}
	}
	return attrs, details
}
