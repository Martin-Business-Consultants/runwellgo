package leads

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

var emailPattern = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

// textFields are a lead's own words, as a form or a person gives them.
var textFields = []string{"name", "email", "phone", "company", "website", "source", "message", "referrer_name", "referrer_email"}

// apply reads body's fields onto l (a new lead when l.ID is 0), checked
// as the Rails model checks them, and says what changed of the things its
// history records.
func (w *world) apply(req *plugin.Request, l *Lead, b map[string]any) (map[string]bool, error) {
	errs := fieldErrors{}
	changed := map[string]bool{}
	applyText(l, b, errs)
	if l.Name == "" && l.Email == "" && l.Company == "" {
		errs.add("name", "can't be blank: give a name, email or company")
	}
	if v, ok := b["value_cents"]; ok {
		old := l.ValueCents
		if v == nil || str(v) == "" {
			l.ValueCents.Valid = false
		} else if n, ok := num(v); !ok || n < 0 {
			errs.add("value_cents", "must be a whole number of cents, 0 or more")
		} else {
			l.ValueCents.Int64, l.ValueCents.Valid = n, true
		}
		changed["value"] = old != l.ValueCents
	}
	if v, ok := b["stage_id"]; ok && str(v) != "" {
		id, _ := num(v)
		if w.stage(id) == nil {
			errs.add("stage_id", "isn't one of the stages")
		} else if id != l.StageID {
			l.StageID, changed["stage"] = id, true
		}
	}
	if v, ok := b["owner_id"]; ok {
		var id int64
		if v != nil && str(v) != "" {
			var err error
			if id, err = w.resolvePerson(req, str(v)); err != nil {
				errs.add("owner_id", "isn't someone on the team")
			}
		}
		if id != l.OwnerID {
			l.OwnerID, changed["owner"] = id, true
		}
	}
	changed["next_step"] = applyFollowUp(l, b, errs)
	if l.StageID == 0 {
		l.StageID = w.firstStage()
	}
	// Arriving at a stage with no follow-up: the stage's own.
	if (changed["stage"] || l.ID == 0) && l.NextStep == "" && l.NextStepOn == "" {
		if s := w.stage(l.StageID); s != nil && s.FollowUp != "" {
			l.NextStep = s.FollowUp
			l.NextStepOn = w.daysOn(s.FollowUpDays)
			changed["next_step"] = true
		}
	}
	return changed, errs.err()
}

// applyText reads the lead's own words.
func applyText(l *Lead, b map[string]any, errs fieldErrors) {
	dst := map[string]*string{"name": &l.Name, "email": &l.Email, "phone": &l.Phone, "company": &l.Company, "website": &l.Website,
		"source": &l.Source, "message": &l.Message, "referrer_name": &l.ReferrerName, "referrer_email": &l.ReferrerEmail}
	for _, f := range textFields {
		if _, ok := b[f]; !ok {
			continue
		}
		v := str(b[f])
		switch f {
		case "email", "referrer_email":
			v = strings.ToLower(v)
			if v != "" && !emailPattern.MatchString(v) {
				errs.add(f, "is invalid")
			}
		case "message":
			v = strings.TrimSpace(fmt.Sprint(orNil(b[f])))
		}
		*dst[f] = v
	}
}

// applyFollowUp reads the next follow-up: what (next_step; blank clears
// it) and by when (next_step_on). A date alone is "Follow up".
func applyFollowUp(l *Lead, b map[string]any, errs fieldErrors) bool {
	_, hasStep := b["next_step"]
	_, hasOn := b["next_step_on"]
	if !hasStep && !hasOn {
		return false
	}
	step, on := l.NextStep, l.NextStepOn
	if hasStep {
		step = str(b["next_step"])
		if step == "" && !hasOn {
			on = ""
		}
	}
	if hasOn {
		on = str(b["next_step_on"])
	}
	if _, err := time.Parse(time.DateOnly, on); on != "" && err != nil {
		errs.add("next_step_on", "must be a date (YYYY-MM-DD)")
	}
	if on != "" && step == "" {
		step = "Follow up"
	}
	if step == l.NextStep && on == l.NextStepOn {
		return false
	}
	l.NextStep, l.NextStepOn = step, on
	return true
}

func orNil(v any) any {
	if v == nil {
		return ""
	}
	return v
}

func (w *world) daysOn(days int) string {
	return time.Now().In(w.loc).AddDate(0, 0, days).Format(time.DateOnly)
}

// save writes l and records in its history what changed.
func (w *world) save(ctx context.Context, tx plugin.Querier, l *Lead, changed map[string]bool, by int64) error {
	ts := now()
	details, _ := json.Marshal(l.Details)
	var value any
	if l.ValueCents.Valid {
		value = l.ValueCents.Int64
	}
	args := []any{nullStr(l.Name), nullStr(l.Email), nullStr(l.Phone), nullStr(l.Company), nullStr(l.Website), nullStr(l.Message),
		nullStr(l.Source), nullStr(l.ExternalID), string(details), nullStr(l.ReferrerName), nullStr(l.ReferrerEmail), l.State,
		nullID(l.StageID), nullID(l.OwnerID), value, nullStr(l.NextStep), nullStr(l.NextStepOn), nullStr(l.LostReason),
		nullID(l.ClientID), nullStr(l.ClosedAt), l.Submissions, nullStr(l.LastSubmittedAt), nullStr(l.LastActivityAt), ts}
	if l.ID == 0 {
		res, err := tx.Exec(ctx, `INSERT INTO leads_leads (name, email, phone, company, website, message, source, external_id, details,
			referrer_name, referrer_email, state, stage_id, owner_id, value_cents, next_step, next_step_on, lost_reason, client_id, closed_at,
			submissions_count, last_submitted_at, last_activity_at, updated_at, created_by_id, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, append(args, nullID(by), ts)...)
		if err != nil {
			return err
		}
		l.ID, _ = res.LastInsertId()
		l.CreatedAt, l.UpdatedAt = ts, ts
		data := map[string]any{}
		if l.Source != "" {
			data["source"] = l.Source
		}
		// A new lead's history starts with its arrival; where it starts (its
		// stage, owner, follow-up) shows on the lead.
		return logLine(ctx, tx, l.ID, by, "created", "", data)
	} else if _, err := tx.Exec(ctx, `UPDATE leads_leads SET name = ?, email = ?, phone = ?, company = ?, website = ?, message = ?, source = ?,
			external_id = ?, details = ?, referrer_name = ?, referrer_email = ?, state = ?, stage_id = ?, owner_id = ?, value_cents = ?,
			next_step = ?, next_step_on = ?, lost_reason = ?, client_id = ?, closed_at = ?, submissions_count = ?, last_submitted_at = ?,
			last_activity_at = ?, updated_at = ? WHERE id = ?`, append(args, l.ID)...); err != nil {
		return err
	}
	l.UpdatedAt = ts
	if changed["owner"] {
		if err := logLine(ctx, tx, l.ID, by, "owner", "", map[string]any{"to": nullID(l.OwnerID)}); err != nil {
			return err
		}
	}
	if changed["stage"] {
		if err := logLine(ctx, tx, l.ID, by, "stage", "", map[string]any{"to": l.StageID}); err != nil {
			return err
		}
	}
	if changed["next_step"] {
		if err := logLine(ctx, tx, l.ID, by, "next_step", "", map[string]any{"step": nullStr(l.NextStep), "on": nullStr(l.NextStepOn)}); err != nil {
			return err
		}
	}
	if changed["value"] {
		var cents any
		if l.ValueCents.Valid {
			cents = l.ValueCents.Int64
		}
		if err := logLine(ctx, tx, l.ID, by, "value", "", map[string]any{"cents": cents}); err != nil {
			return err
		}
	}
	return nil
}

// afterSave tells whoever a lead was given to, unless they gave it to
// themselves.
func (w *world) afterSave(ctx context.Context, api *plugin.API, l *Lead, changed map[string]bool, by int64) {
	if changed["owner"] && l.OwnerID != 0 && l.OwnerID != by {
		who := orDefault(w.names[by], "Someone")
		_ = api.Notify(ctx, plugin.Notification{UserID: l.OwnerID, FromID: by, Title: who + " gave you a lead: " + l.DisplayName(),
			Body: orDefault(l.NextStep, "No follow-up yet."), Path: fmt.Sprintf("/leads/%d", l.ID), Source: "Leads", Subject: l.DisplayName(), Email: true})
	}
}

func create(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	b, err := body(req, "lead")
	if err != nil {
		return nil, err
	}
	w, err := load(ctx, api)
	if err != nil {
		return nil, err
	}
	l := &Lead{State: "open", Details: map[string]any{}, Submissions: 1}
	changed, err := w.apply(req, l, b)
	if err != nil {
		return nil, err
	}
	by := actorID(req)
	if err := api.Tx(ctx, func(tx plugin.Querier) error { return w.save(ctx, tx, l, changed, by) }); err != nil {
		return nil, err
	}
	w.afterSave(ctx, api, l, changed, by)
	out, err := w.showJSON(ctx, api, req, l)
	if err != nil {
		return nil, err
	}
	out["summary"] = "Added " + l.DisplayName() + "."
	return plugin.JSON(201, out), nil
}

func update(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	return change(ctx, api, req, "lead", func(w *world, l *Lead, b map[string]any) (map[string]bool, also, error) {
		if l.State != "open" {
			return nil, nil, refused("It's " + l.State + ": reopen it to change it.")
		}
		// done: the follow-up it had is done (and next_step, when given, is the next).
		done := ""
		if truthy(b["done"]) && l.NextStep != "" {
			done = l.NextStep
			if _, ok := b["next_step"]; !ok {
				l.NextStep, l.NextStepOn = "", ""
			}
		}
		changed, err := w.apply(req, l, b)
		if err != nil || done == "" {
			return changed, nil, err
		}
		changed["next_step"] = true
		l.LastActivityAt = now()
		by := actorID(req)
		return changed, func(tx plugin.Querier) error {
			return logLine(ctx, tx, l.ID, by, "step_done", "", map[string]any{"step": done})
		}, nil
	})
}

// also is more to write with a change, in its transaction.
type also func(tx plugin.Querier) error

// change loads the lead, lets fn change it, and saves it (and what fn
// says to write with it) in one go.
func change(ctx context.Context, api *plugin.API, req *plugin.Request, wrap string,
	fn func(w *world, l *Lead, b map[string]any) (map[string]bool, also, error)) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	b, err := body(req, wrap)
	if err != nil {
		return nil, err
	}
	w, err := load(ctx, api)
	if err != nil {
		return nil, err
	}
	l, err := loadLead(ctx, api, id)
	if err != nil {
		return nil, err
	}
	changed, more, err := fn(w, l, b)
	if err != nil {
		return nil, err
	}
	by := actorID(req)
	if err := api.Tx(ctx, func(tx plugin.Querier) error {
		if err := w.save(ctx, tx, l, changed, by); err != nil {
			return err
		}
		if more != nil {
			return more(tx)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	w.afterSave(ctx, api, l, changed, by)
	return w.showJSON(ctx, api, req, l)
}
