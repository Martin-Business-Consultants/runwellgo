package leads

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// Settings are the one row of leads_settings.
type Settings struct {
	ID            int64
	NotifyUserIDs []int64
	DigestHour    sql.NullInt64
	ColdAfterDays int
}

func loadSettings(ctx context.Context, q plugin.Querier) (Settings, error) {
	var s Settings
	var ids string
	var cold sql.NullInt64
	err := q.QueryRow(ctx, `SELECT id, COALESCE(notify_user_ids, '[]'), digest_hour, cold_after_days FROM leads_settings ORDER BY id LIMIT 1`).Scan(&s.ID, &ids, &s.DigestHour, &cold)
	if err != nil {
		return s, err
	}
	_ = json.Unmarshal([]byte(ids), &s.NotifyUserIDs)
	s.ColdAfterDays = int(cold.Int64)
	return s, nil
}

// Stage is a step of the way to won (leads_stages), with the follow-up a
// lead arriving there gets.
type Stage struct {
	ID           int64
	Name         string
	Position     int
	FollowUp     string
	FollowUpDays int
}

func loadStages(ctx context.Context, q plugin.Querier) ([]Stage, error) {
	rows, err := q.Query(ctx, `SELECT id, name, position, COALESCE(follow_up, ''), COALESCE(follow_up_days, 0) FROM leads_stages ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Stage
	for rows.Next() {
		var s Stage
		if err := rows.Scan(&s.ID, &s.Name, &s.Position, &s.FollowUp, &s.FollowUpDays); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (w *world) stagesJSON(open map[int64]int) []map[string]any {
	out := []map[string]any{}
	for _, s := range w.stages {
		o := map[string]any{"id": s.ID, "name": s.Name, "position": s.Position, "follow_up": nullStr(s.FollowUp), "follow_up_days": s.FollowUpDays}
		if open != nil {
			o["open_leads"] = open[s.ID]
		}
		out = append(out, o)
	}
	return out
}

// Template is an email to start from (leads_templates).
type Template struct {
	ID                  int64
	Name, Subject, Body string
	Position            int
}

func loadTemplates(ctx context.Context, q plugin.Querier) ([]Template, error) {
	rows, err := q.Query(ctx, `SELECT id, name, subject, COALESCE(body, ''), position FROM leads_templates ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Template
	for rows.Next() {
		var t Template
		if err := rows.Scan(&t.ID, &t.Name, &t.Subject, &t.Body, &t.Position); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func templatesJSON(list []Template) []map[string]any {
	out := []map[string]any{}
	for _, t := range list {
		out = append(out, map[string]any{"id": t.ID, "name": t.Name, "subject": t.Subject, "body": t.Body, "position": t.Position})
	}
	return out
}

// ---- show and change ----------------------------------------------------------------

func showSettings(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	w, err := load(ctx, api)
	if err != nil {
		return nil, err
	}
	open := map[int64]int{}
	err = each(ctx, api, func(scan func(...any) error) error {
		var id int64
		var n int
		err := scan(&id, &n)
		open[id] = n
		return err
	}, `SELECT stage_id, count(*) FROM leads_leads WHERE state = 'open' AND stage_id IS NOT NULL GROUP BY stage_id`)
	if err != nil {
		return nil, err
	}
	tpls, err := loadTemplates(ctx, api)
	if err != nil {
		return nil, err
	}
	forms, err := formsJSON(ctx, api, req)
	if err != nil {
		return nil, err
	}
	notified := []map[string]any{}
	for _, id := range w.notified(ctx, api) {
		notified = append(notified, map[string]any{"id": id, "name": w.names[id]})
	}
	var hour any
	if w.settings.DigestHour.Valid {
		hour = w.settings.DigestHour.Int64
	}
	who := "every owner and manager"
	if len(w.settings.NotifyUserIDs) > 0 {
		who = fmt.Sprintf("%d %s", len(notified), plural(len(notified), "person", "people"))
	}
	summary := fmt.Sprintf("%d stages, %d templates; new leads go to %s; %d %s send leads in", len(w.stages), len(tpls), who, len(forms), plural(len(forms), "form", "forms"))
	return map[string]any{
		"notify_user_ids": w.settings.NotifyUserIDs, "notified": notified, "digest_hour": hour, "cold_after_days": w.settings.ColdAfterDays,
		"stages": w.stagesJSON(open), "templates": templatesJSON(tpls), "forms": forms, "people": w.peopleJSON(),
		"can_change": req.Actor.Can(settingsPerm), "summary": summary,
	}, nil
}

// notified are who hear of a new lead: those picked, else every owner
// and manager.
func (w *world) notified(ctx context.Context, api *plugin.API) []int64 {
	if len(w.settings.NotifyUserIDs) > 0 {
		return w.settings.NotifyUserIDs
	}
	people, err := api.Records(ctx, plugin.Query{Type: "User", Open: true})
	if err != nil {
		return nil
	}
	var out []int64
	for _, p := range people {
		if r := str(p["role"]); r == "owner" || r == "manager" {
			id, _ := num(p["id"])
			out = append(out, id)
		}
	}
	return out
}

func updateSettings(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	b, err := body(req, "settings")
	if err != nil {
		return nil, err
	}
	w, err := load(ctx, api)
	if err != nil {
		return nil, err
	}
	s := w.settings
	errs := fieldErrors{}
	if v, ok := b["notify_user_ids"]; ok {
		s.NotifyUserIDs = []int64{}
		list, _ := v.([]any)
		for _, x := range list {
			id, _ := num(x)
			if _, ok := w.names[id]; !ok {
				errs.add("notify_user_ids", "has someone who isn't on the team")
				continue
			}
			s.NotifyUserIDs = append(s.NotifyUserIDs, id)
		}
	}
	if v, ok := b["digest_hour"]; ok {
		if v == nil || str(v) == "" {
			s.DigestHour.Valid = false
		} else if h, ok := num(v); !ok || h < 0 || h > 23 {
			errs.add("digest_hour", "is an hour from 0 to 23")
		} else {
			s.DigestHour.Int64, s.DigestHour.Valid = h, true
		}
	}
	if v, ok := b["cold_after_days"]; ok {
		if d, ok := num(v); !ok || d < 0 || d > 365 {
			errs.add("cold_after_days", "is a number of days, 0 for never")
		} else {
			s.ColdAfterDays = int(d)
		}
	}
	if err := errs.err(); err != nil {
		return nil, err
	}
	ids, _ := json.Marshal(s.NotifyUserIDs)
	var hour any
	if s.DigestHour.Valid {
		hour = s.DigestHour.Int64
	}
	if _, err := api.Exec(ctx, `UPDATE leads_settings SET notify_user_ids = ?, digest_hour = ?, cold_after_days = ?, updated_at = ? WHERE id = ?`,
		string(ids), hour, s.ColdAfterDays, now(), s.ID); err != nil {
		return nil, err
	}
	return showSettings(ctx, api, req)
}

// ---- stages -----------------------------------------------------------------------------

func stageFields(b map[string]any, s *Stage, isNew bool) error {
	errs := fieldErrors{}
	if _, ok := b["name"]; ok || isNew {
		s.Name = str(b["name"])
		if s.Name == "" {
			errs.add("name", "can't be blank")
		}
	}
	if _, ok := b["follow_up"]; ok {
		s.FollowUp = str(b["follow_up"])
	}
	if v, ok := b["follow_up_days"]; ok {
		if d, ok := num(v); ok && d >= 0 && d <= 365 {
			s.FollowUpDays = int(d)
		} else if v != nil && str(v) != "" {
			errs.add("follow_up_days", "is a number of days")
		}
	}
	return errs.err()
}

func createStage(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	b, err := body(req, "stage")
	if err != nil {
		return nil, err
	}
	if err := ensure(ctx, api); err != nil {
		return nil, err
	}
	var s Stage
	if err := stageFields(b, &s, true); err != nil {
		return nil, err
	}
	ts := now()
	err = api.Tx(ctx, func(tx plugin.Querier) error {
		res, err := tx.Exec(ctx, `INSERT INTO leads_stages (name, position, follow_up, follow_up_days, created_at, updated_at) VALUES (?, (SELECT COALESCE(MAX(position), -1) + 1 FROM leads_stages), ?, ?, ?, ?)`,
			s.Name, nullStr(s.FollowUp), s.FollowUpDays, ts, ts)
		if err != nil {
			return err
		}
		s.ID, _ = res.LastInsertId()
		if p, ok := num(b["position"]); ok {
			return moveStage(ctx, tx, s.ID, int(p))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return showSettings(ctx, api, req)
}

// moveStage puts a stage at position (0 first) and numbers the rest
// around it.
func moveStage(ctx context.Context, tx plugin.Querier, id int64, position int) error {
	stages, err := loadStages(ctx, tx)
	if err != nil {
		return err
	}
	ids := []int64{}
	for _, s := range stages {
		if s.ID != id {
			ids = append(ids, s.ID)
		}
	}
	position = max(0, min(position, len(ids)))
	ids = append(ids[:position], append([]int64{id}, ids[position:]...)...)
	for i, sid := range ids {
		if _, err := tx.Exec(ctx, `UPDATE leads_stages SET position = ? WHERE id = ?`, i, sid); err != nil {
			return err
		}
	}
	return nil
}

func updateStage(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	b, err := body(req, "stage")
	if err != nil {
		return nil, err
	}
	stages, err := loadStages(ctx, api)
	if err != nil {
		return nil, err
	}
	var s *Stage
	for i := range stages {
		if stages[i].ID == id {
			s = &stages[i]
		}
	}
	if s == nil {
		return nil, notFound("that stage")
	}
	if err := stageFields(b, s, false); err != nil {
		return nil, err
	}
	err = api.Tx(ctx, func(tx plugin.Querier) error {
		if _, err := tx.Exec(ctx, `UPDATE leads_stages SET name = ?, follow_up = ?, follow_up_days = ?, updated_at = ? WHERE id = ?`,
			s.Name, nullStr(s.FollowUp), s.FollowUpDays, now(), id); err != nil {
			return err
		}
		if p, ok := num(b["position"]); ok {
			return moveStage(ctx, tx, id, int(p))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return showSettings(ctx, api, req)
}

func deleteStage(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	stages, err := loadStages(ctx, api)
	if err != nil {
		return nil, err
	}
	if len(stages) <= 1 {
		return nil, refused("Leads need at least one stage.")
	}
	var to, found int64
	moveTo, _ := num(req.Query.Get("move_to"))
	for _, s := range stages {
		switch {
		case s.ID == id:
			found = id
		case moveTo == s.ID || (moveTo == 0 && to == 0):
			to = s.ID
		}
	}
	if found == 0 {
		return nil, notFound("that stage")
	}
	err = api.Tx(ctx, func(tx plugin.Querier) error {
		if _, err := tx.Exec(ctx, `UPDATE leads_leads SET stage_id = ? WHERE stage_id = ?`, to, id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM leads_stages WHERE id = ?`, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return showSettings(ctx, api, req)
}

// ---- templates ----------------------------------------------------------------------------

func templateFields(b map[string]any, t *Template, isNew bool) error {
	errs := fieldErrors{}
	for _, f := range []string{"name", "subject"} {
		if _, ok := b[f]; ok || isNew {
			v := str(b[f])
			if v == "" {
				errs.add(f, "can't be blank")
			}
			if f == "name" {
				t.Name = v
			} else {
				t.Subject = v
			}
		}
	}
	if v, ok := b["body"]; ok {
		t.Body = strings.TrimSpace(fmt.Sprint(orNil(v)))
	}
	if p, ok := num(b["position"]); ok {
		t.Position = int(p)
	}
	return errs.err()
}

func createTemplate(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	b, err := body(req, "template")
	if err != nil {
		return nil, err
	}
	var t Template
	if err := templateFields(b, &t, true); err != nil {
		return nil, err
	}
	if _, ok := b["position"]; !ok {
		_ = api.QueryRow(ctx, `SELECT COALESCE(MAX(position), -1) + 1 FROM leads_templates`).Scan(&t.Position)
	}
	ts := now()
	if _, err := api.Exec(ctx, `INSERT INTO leads_templates (name, subject, body, position, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		t.Name, t.Subject, t.Body, t.Position, ts, ts); err != nil {
		return nil, err
	}
	return showSettings(ctx, api, req)
}

func updateTemplate(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	b, err := body(req, "template")
	if err != nil {
		return nil, err
	}
	var t Template
	if err := api.QueryRow(ctx, `SELECT id, name, subject, COALESCE(body, ''), position FROM leads_templates WHERE id = ?`, id).Scan(&t.ID, &t.Name, &t.Subject, &t.Body, &t.Position); err != nil {
		return nil, notFound("that template")
	}
	if err := templateFields(b, &t, false); err != nil {
		return nil, err
	}
	if _, err := api.Exec(ctx, `UPDATE leads_templates SET name = ?, subject = ?, body = ?, position = ?, updated_at = ? WHERE id = ?`,
		t.Name, t.Subject, t.Body, t.Position, now(), id); err != nil {
		return nil, err
	}
	return showSettings(ctx, api, req)
}

func deleteTemplate(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	res, err := api.Exec(ctx, `DELETE FROM leads_templates WHERE id = ?`, id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, notFound("that template")
	}
	return showSettings(ctx, api, req)
}

// ---- forms --------------------------------------------------------------------------------

func formsJSON(ctx context.Context, api *plugin.API, req *plugin.Request) ([]map[string]any, error) {
	site, _ := api.Site(ctx)
	rows, err := api.Query(ctx, `SELECT id, name, token, leads_count, COALESCE(last_used_at, '') FROM leads_capture_keys ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	full := req.Actor.Can(settingsPerm)
	for rows.Next() {
		var id int64
		var name, tok, used string
		var n int
		if err := rows.Scan(&id, &name, &tok, &n, &used); err != nil {
			return nil, err
		}
		o := map[string]any{"id": id, "name": name, "leads_count": n, "last_used_at": iso(used)}
		// The address lets anyone add leads: only those who manage forms see it.
		if full {
			o["url"] = strings.TrimRight(site.URL, "/") + "/leads/capture/" + tok
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func createForm(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	b, err := body(req, "form")
	if err != nil {
		return nil, err
	}
	name := str(b["name"])
	if name == "" {
		return nil, fieldErrors{"name": {"can't be blank"}}.err()
	}
	ts := now()
	if _, err := api.Exec(ctx, `INSERT INTO leads_capture_keys (name, token, leads_count, created_at, updated_at) VALUES (?, ?, 0, ?, ?)`, name, token(), ts, ts); err != nil {
		return nil, err
	}
	return showSettings(ctx, api, req)
}

func updateForm(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	b, err := body(req, "form")
	if err != nil {
		return nil, err
	}
	if name := str(b["name"]); name != "" {
		if _, err := api.Exec(ctx, `UPDATE leads_capture_keys SET name = ?, updated_at = ? WHERE id = ?`, name, now(), id); err != nil {
			return nil, err
		}
	}
	// A new address: the old one stops working at once.
	if truthy(b["reset"]) {
		if _, err := api.Exec(ctx, `UPDATE leads_capture_keys SET token = ?, updated_at = ? WHERE id = ?`, token(), now(), id); err != nil {
			return nil, err
		}
	}
	return showSettings(ctx, api, req)
}

func deleteForm(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	if _, err := api.Exec(ctx, `DELETE FROM leads_capture_keys WHERE id = ?`, id); err != nil {
		return nil, err
	}
	return showSettings(ctx, api, req)
}
