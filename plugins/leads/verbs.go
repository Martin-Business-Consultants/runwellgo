package leads

import (
	"context"
	"fmt"
	"html"
	"slices"
	"sort"
	"strings"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

func claim(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	return change(ctx, api, req, "", func(w *world, l *Lead, _ map[string]any) (map[string]bool, also, error) {
		me := actorID(req)
		switch {
		case l.State != "open":
			return nil, nil, refused("It's " + l.State + ": reopen it first.")
		case l.OwnerID == me:
			return map[string]bool{}, nil, nil
		case l.OwnerID != 0:
			return nil, nil, refused(orDefault(w.names[l.OwnerID], "Someone") + " has it already.")
		}
		l.OwnerID = me
		return map[string]bool{"owner": true}, nil, nil
	})
}

// logActivity logs a call, email, meeting or note, and where the lead
// stands after it (its stage and next follow-up), in one save: the
// debrief after a call.
func logActivity(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	return change(ctx, api, req, "activity", func(w *world, l *Lead, b map[string]any) (map[string]bool, also, error) {
		kind, text := str(b["kind"]), strings.TrimSpace(fmt.Sprint(orNil(b["body"])))
		errs := fieldErrors{}
		if _, ok := loggedKinds[kind]; !ok {
			errs.add("kind", "is call, email, meeting or note")
		}
		if text == "" {
			errs.add("body", "needs a few words")
		}
		if err := errs.err(); err != nil {
			return nil, nil, err
		}
		if l.State != "open" && (b["stage_id"] != nil || b["next_step"] != nil) {
			return nil, nil, refused("It's " + l.State + ": reopen it to move it on.")
		}
		by := actorID(req)
		done := l.NextStep
		_, newStep := b["next_step"]
		finished := truthy(b["done"]) || (newStep && l.NextStep != "")
		if !finished {
			done = ""
		}
		if truthy(b["done"]) && !newStep {
			l.NextStep, l.NextStepOn = "", ""
		}
		changed, err := w.apply(req, l, pick(b, "stage_id", "next_step", "next_step_on"))
		if err != nil {
			return nil, nil, err
		}
		if truthy(b["done"]) && done != "" {
			changed["next_step"] = true
		}
		if kind != "note" || done != "" {
			l.LastActivityAt = now()
		}
		return changed, func(tx plugin.Querier) error {
			if done != "" {
				if err := logLine(ctx, tx, l.ID, by, "step_done", "", map[string]any{"step": done}); err != nil {
					return err
				}
			}
			return logLine(ctx, tx, l.ID, by, kind, text, nil)
		}, nil
	})
}

func pick(b map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		if v, ok := b[k]; ok {
			out[k] = v
		}
	}
	return out
}

func removeActivity(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	aid, err := intParam(req, "activity_id")
	if err != nil {
		return nil, err
	}
	var kind, data string
	var userID int64
	err = api.QueryRow(ctx, `SELECT kind, COALESCE(data, '{}'), COALESCE(user_id, 0) FROM leads_activities WHERE id = ? AND lead_id = ?`, aid, id).Scan(&kind, &data, &userID)
	if err != nil {
		return nil, notFound("that entry")
	}
	_, logged := loggedKinds[kind]
	switch {
	case !logged:
		return nil, refused("Only a call, email, meeting or note someone logged can be removed; the rest is the lead's history.")
	case kind == "email" && strings.Contains(data, `"sent"`):
		return nil, refused("An email that was sent stays in the history.")
	case userID != actorID(req) && !req.Actor.Can(deletePerm):
		return nil, forbidden("Only whoever logged it, or someone who may delete records, can remove it.")
	}
	if _, err := api.Exec(ctx, `DELETE FROM leads_activities WHERE id = ?`, aid); err != nil {
		return nil, err
	}
	return show(ctx, api, req)
}

func lose(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	return change(ctx, api, req, "", func(w *world, l *Lead, b map[string]any) (map[string]bool, also, error) {
		if l.State != "open" {
			return nil, nil, refused("It's " + l.State + " already.")
		}
		reason := str(b["reason"])
		if lostLabel(reason) == "" {
			labels := []string{}
			for _, r := range lostReasons {
				labels = append(labels, r[0])
			}
			return nil, nil, refused("Say why: " + strings.Join(labels, ", ") + ".")
		}
		l.State, l.LostReason, l.ClosedAt = "lost", reason, now()
		note := strings.TrimSpace(fmt.Sprint(orNil(b["note"])))
		by := actorID(req)
		return map[string]bool{}, func(tx plugin.Querier) error {
			return logLine(ctx, tx, l.ID, by, "lost", note, map[string]any{"reason": reason})
		}, nil
	})
}

func reopen(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	return change(ctx, api, req, "", func(w *world, l *Lead, _ map[string]any) (map[string]bool, also, error) {
		if l.State == "won" {
			return nil, nil, refused("It was won: it's a client now.")
		}
		if l.State == "open" {
			return map[string]bool{}, nil, nil
		}
		return w.reopen(l, "Follow up"), func(tx plugin.Querier) error {
			return logLine(ctx, tx, l.ID, actorID(req), "reopened", "", nil)
		}, nil
	})
}

// reopen opens a lost lead again: at its stage (the first if that's
// gone), with followUp for today.
func (w *world) reopen(l *Lead, followUp string) map[string]bool {
	l.State, l.LostReason, l.ClosedAt = "open", "", ""
	if w.stage(l.StageID) == nil {
		l.StageID = w.firstStage()
	}
	l.NextStep, l.NextStepOn = followUp, w.today
	return map[string]bool{"next_step": true}
}

func destroy(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	l, err := loadLead(ctx, api, id)
	if err != nil {
		return nil, err
	}
	if err := api.Tx(ctx, func(tx plugin.Querier) error { return deleteLead(ctx, tx, id) }); err != nil {
		return nil, err
	}
	return map[string]any{"summary": "Deleted " + l.DisplayName() + "."}, nil
}

func deleteLead(ctx context.Context, tx plugin.Querier, id int64) error {
	if _, err := tx.Exec(ctx, `DELETE FROM leads_activities WHERE lead_id = ?`, id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM leads_leads WHERE id = ?`, id)
	return err
}

// bulk gives several leads to someone, moves them, loses them or
// deletes them, each as one would one by one.
func bulk(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	b, err := body(req, "bulk")
	if err != nil {
		return nil, err
	}
	w, err := load(ctx, api)
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	if list, ok := b["ids"].([]any); ok {
		for _, v := range list {
			if id, ok := num(v); ok {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return nil, badRequest("Pick some leads: ids.")
	}
	del := truthy(b["delete"])
	if del && !req.Actor.Can(deletePerm) {
		return nil, forbidden("Deleting leads needs the permission to delete records.")
	}
	reason := str(b["lose"])
	if reason != "" && lostLabel(reason) == "" {
		return nil, badRequest("lose is a reason: not_a_fit, no_budget, went_quiet, chose_someone_else, not_now or spam.")
	}
	fields := pick(b, "owner_id", "stage_id")
	if !del && reason == "" && len(fields) == 0 {
		return nil, badRequest("Say what to do: owner_id, stage_id, lose or delete.")
	}
	by := actorID(req)
	done := 0
	var told []*Lead
	var told2 []map[string]bool
	err = api.Tx(ctx, func(tx plugin.Querier) error {
		for _, id := range ids {
			l, err := loadLead(ctx, tx, id)
			if err != nil {
				continue
			}
			switch {
			case del:
				if err := deleteLead(ctx, tx, id); err != nil {
					return err
				}
			case reason != "":
				if l.State != "open" {
					continue
				}
				l.State, l.LostReason, l.ClosedAt = "lost", reason, now()
				if err := w.save(ctx, tx, l, nil, by); err != nil {
					return err
				}
				if err := logLine(ctx, tx, l.ID, by, "lost", "", map[string]any{"reason": reason}); err != nil {
					return err
				}
			default:
				if l.State != "open" {
					continue
				}
				changed, err := w.apply(req, l, fields)
				if err != nil {
					return err
				}
				if err := w.save(ctx, tx, l, changed, by); err != nil {
					return err
				}
				told, told2 = append(told, l), append(told2, changed)
			}
			done++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i, l := range told {
		w.afterSave(ctx, api, l, told2[i], by)
	}
	return map[string]any{"count": done, "summary": fmt.Sprintf("Changed %d %s.", done, plural(done, "lead", "leads"))}, nil
}

// ---- won ----------------------------------------------------------------------------

// win makes the lead a client: the client (or one on file), its person
// as a contact, an internal note with the story so far, and, when asked,
// a first piece of work; then the lead is won.
func win(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	b, err := body(req, "win")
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
	switch l.State {
	case "won":
		return nil, refused("It's won already.")
	case "lost":
		return nil, refused("It's lost: reopen it first.")
	}
	clientID, _ := num(b["client_id"])
	name := orDefault(str(b["client_name"]), orDefault(l.Company, l.DisplayName()))
	story, err := w.story(ctx, api, req, l)
	if err != nil {
		return nil, err
	}
	nc := plugin.NewClient{ClientID: clientID, Name: name, Note: story,
		Work: plugin.NewWork{Title: str(b["work_title"]), Label: str(b["work_label"]), Shape: str(b["work_shape"]), Description: html.EscapeString(l.Message)}}
	if l.Name != "" || l.Email != "" {
		nc.People = []plugin.NewContact{{Name: orDefault(l.Name, l.Email), Email: l.Email, Phone: l.Phone}}
	}
	made, err := api.AddClient(ctx, nc)
	if err != nil {
		return nil, err
	}
	l.ClientID, _ = num(made["id"])
	l.State, l.ClosedAt, l.NextStep, l.NextStepOn = "won", now(), "", ""
	clientName := str(made["name"])
	by := actorID(req)
	if err := api.Tx(ctx, func(tx plugin.Querier) error {
		if err := w.save(ctx, tx, l, nil, by); err != nil {
			return err
		}
		return logLine(ctx, tx, l.ID, by, "won", "", map[string]any{"client": clientName, "client_id": l.ClientID})
	}); err != nil {
		return nil, err
	}
	payload := map[string]any{"lead_id": l.ID, "name": l.DisplayName(), "source": nullStr(l.Source)}
	if l.ValueCents.Valid {
		payload["value_cents"] = l.ValueCents.Int64
	}
	_, _ = api.RecordEvent(ctx, plugin.Event{Record: fmt.Sprintf("Client:%d", l.ClientID), Kind: "leads.won", Payload: payload})
	out, err := w.showJSON(ctx, api, req, l)
	if err != nil {
		return nil, err
	}
	out["client"] = made
	summary := "Won " + l.DisplayName() + " as " + clientName + "."
	if wk, ok := made["work"].(map[string]any); ok {
		summary += fmt.Sprintf(" Started %s, %s.", str(wk["ref"]), str(wk["title"]))
		out["work"] = wk
	}
	out["summary"] = summary
	return out, nil
}

// story is the client's first note: what they asked for, where they came
// from, what their form said, and the calls, emails and meetings since.
func (w *world) story(ctx context.Context, api *plugin.API, req *plugin.Request, l *Lead) (string, error) {
	var b strings.Builder
	p := func(s string) { b.WriteString("<p>" + s + "</p>") }
	from := "Won from Leads"
	if l.Source != "" {
		from += ", from " + html.EscapeString(l.Source)
	}
	if l.ReferrerName != "" {
		from += ", referred by " + html.EscapeString(l.ReferrerName)
	}
	p("<strong>" + from + ".</strong> First in touch " + w.day(l.CreatedAt) + ".")
	if l.Message != "" {
		p("<strong>They asked:</strong> " + html.EscapeString(l.Message))
	}
	if l.ValueCents.Valid {
		p("<strong>Value:</strong> " + money(l.ValueCents.Int64))
	}
	if len(l.Details) > 0 {
		keys := make([]string, 0, len(l.Details))
		for k := range l.Details {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteString("<p><strong>Their form sent:</strong></p><ul>")
		for _, k := range keys {
			b.WriteString("<li>" + html.EscapeString(strings.ReplaceAll(k, "_", " ")) + ": " + html.EscapeString(str(l.Details[k])) + "</li>")
		}
		b.WriteString("</ul>")
	}
	acts, err := w.activities(ctx, api, req, l.ID)
	if err != nil {
		return "", err
	}
	var lines []string
	for _, a := range slices.Backward(acts) {
		if logged, _ := a["logged"].(bool); !logged {
			continue
		}
		line := "<li>" + w.day(str(a["created_at"])) + ", " + html.EscapeString(str(a["author"])) + ", " + html.EscapeString(str(a["summary"]))
		if body := str(a["body"]); body != "" {
			line += ": " + html.EscapeString(body)
		}
		lines = append(lines, line+"</li>")
	}
	if len(lines) > 0 {
		b.WriteString("<p><strong>So far:</strong></p><ul>" + strings.Join(lines, "") + "</ul>")
	}
	return b.String(), nil
}
