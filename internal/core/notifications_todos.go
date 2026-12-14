package core

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/store"
)

// What happens to a piece of work, told to the team's people it concerns
// (Event::Notifying, Notifier::TaskNotifier), never to whoever did it:
//   - todo.assigned: the person put on it
//   - todo.status: everyone on it; marked done, also whoever added it. Not
//     when it has moved on since (an Undo): a status change waits a minute
//   - todo.due: everyone on it
//   - todo.created: whoever started its engagement or is on any of its work,
//     less the people on this one (they hear they were put on it)
//
// Each is a notification whose source is the event; its kind
// (task_assigned…) decides whether it's emailed too (notification_emails.go).

// todoNotifySettle is how long a status change waits before anyone hears, so
// an Undo (or a quick change of mind) tells nobody.
const todoNotifySettle = time.Minute

var todoNotifyKinds = map[string]bool{"todo.created": true, "todo.assigned": true, "todo.status": true, "todo.due": true}

func init() {
	onEvent(func(a *App, ctx context.Context, ev Event) {
		if ev.SubjectType != "Todo" || !todoNotifyKinds[ev.Kind] || ev.Source == "import" || ev.Source == "seed" {
			return
		}
		if ev.Kind == "todo.status" {
			a.later("notify after settling", func(ctx context.Context) {
				select {
				case <-ctx.Done():
					return
				case <-time.After(todoNotifySettle):
				}
				a.notifyTodoEvent(ctx, ev)
			})
			return
		}
		a.notifyTodoEvent(ctx, ev)
	})
}

// eventDetail is one value of an event's payload as text, whether it was just
// made or read back.
func eventDetail(payload map[string]any, key string) string {
	switch v := payload[key].(type) {
	case nil:
		return ""
	case string:
		return v
	default:
		return fmt.Sprint(v)
	}
}

// todoEventKind is which kind of notification an event makes, for whether
// its person wants it by email.
func todoEventKind(kind string, payload map[string]any) string {
	switch kind {
	case "todo.created":
		return "task_created"
	case "todo.assigned":
		return "task_assigned"
	case "todo.status":
		if eventDetail(payload, "to") == "done" {
			return "task_completed"
		}
	}
	return "task_changed"
}

// workNoun is a piece of work in this install's words: "a piece of work"
// while the word is a mass noun (Work, Work), else "a task".
func workNoun(s *Settings) string {
	one, other := s.Term("work", 1), s.Term("work", 2)
	if strings.EqualFold(one, other) {
		return "a piece of " + strings.ToLower(one)
	}
	return "a " + strings.ToLower(one)
}

// todoEventTitle is what the notification says, by whoever did it.
func todoEventTitle(s *Settings, who, kind string, payload map[string]any) string {
	work := workNoun(s)
	to := eventDetail(payload, "to")
	switch kind {
	case "todo.created":
		return who + " added " + work
	case "todo.assigned":
		return who + " put you on " + work
	case "todo.status":
		if to == "done" {
			return who + " marked " + work + " done"
		}
		return who + " moved " + work + " to " + strings.ToLower(humanize(to))
	case "todo.due":
		if d, err := time.Parse(time.DateOnly, workDate(to)); err == nil {
			return who + " moved " + work + "’s due date to " + d.Format("Jan 2")
		}
		return who + " took " + work + "’s due date off"
	}
	return who + " changed " + work
}

// todoEventReason is why its person got it, for the email's footer.
func todoEventReason(s *Settings, kind string) string {
	work := strings.ToLower(s.Term("work", 1))
	switch kind {
	case "task_assigned":
		return "someone put you on this " + work
	case "task_created":
		return "you’re on this " + strings.ToLower(s.Term("engagement", 1))
	}
	return "you’re on this " + work
}

// notifierName is who did it as a notification says: a person by their
// first name, as a mention does; an agent by its name ("Ted's agent").
func (a *App) notifierName(ctx context.Context, db store.Querier, userID int64, label string) string {
	if userID == 0 {
		if label != "" {
			return label
		}
		return "Someone"
	}
	var name string
	var agent bool
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(name, ''), email_address), agent_owner_id IS NOT NULL FROM users WHERE id = ?`, userID).Scan(&name, &agent); err != nil {
		return "Someone"
	}
	if agent {
		return name
	}
	return firstName(name)
}

// todoEventRecipients are who hear of an event: active people (not agents),
// never whoever did it.
func (a *App) todoEventRecipients(ctx context.Context, ev Event) ([]int64, error) {
	var status string
	var engagementID int64
	err := a.store.QueryRowContext(ctx, `SELECT status, engagement_id FROM todos WHERE id = ?`, ev.SubjectID).Scan(&status, &engagementID)
	if isNoRows(err) {
		return nil, nil // gone since
	} else if err != nil {
		return nil, err
	}
	owners := `SELECT owner_id FROM todos WHERE id = ? AND owner_id IS NOT NULL UNION SELECT user_id FROM assignments WHERE todo_id = ?`
	var query string
	var args []any
	switch ev.Kind {
	case "todo.assigned":
		id, _ := intOf(ev.Payload["user_id"])
		query, args = `SELECT ?`, []any{id}
	case "todo.status":
		if status != eventDetail(ev.Payload, "to") || eventDetail(ev.Payload, "reason") != "" {
			return nil, nil // undone, or a sunset or a decline
		}
		query, args = owners, []any{ev.SubjectID, ev.SubjectID}
		if status == "done" {
			query += ` UNION SELECT COALESCE(u.agent_owner_id, u.id) FROM todos t JOIN users u ON u.id = t.created_by_id WHERE t.id = ?`
			args = append(args, ev.SubjectID)
		}
	case "todo.due":
		query, args = owners, []any{ev.SubjectID, ev.SubjectID}
	case "todo.created":
		query = `SELECT * FROM (SELECT COALESCE(u.agent_owner_id, u.id) FROM engagements e JOIN users u ON u.id = e.created_by_id WHERE e.id = ?
			UNION SELECT s.user_id FROM assignments s JOIN todos t ON t.id = s.todo_id WHERE t.engagement_id = ?) EXCEPT SELECT * FROM (` + owners + `)`
		args = []any{engagementID, engagementID, ev.SubjectID, ev.SubjectID}
	default:
		return nil, nil
	}
	return store.Int64s(ctx, a.store, `SELECT id FROM users WHERE id IN (`+query+`) AND deactivated_at IS NULL AND agent_owner_id IS NULL AND id <> ? ORDER BY id`,
		append(args, ev.ActorUserID)...)
}

// notifyTodoEvent makes each recipient's notification and emails it to those
// who want this kind by email.
func (a *App) notifyTodoEvent(ctx context.Context, ev Event) {
	people, err := a.todoEventRecipients(ctx, ev)
	if err != nil {
		a.log.Warn("work notification", "event", ev.ID, "err", err)
		return
	}
	if len(people) == 0 {
		return
	}
	var ids []int64
	err = a.write(ctx, nil, func(t *Tx) error {
		now := store.Now().DB()
		for _, uid := range people {
			creator := ev.ActorUserID
			if creator == 0 {
				creator = uid
			}
			id, err := t.Insert(`INSERT INTO notifications (user_id, creator_id, source_type, source_id, read_at, unread_count, created_at, updated_at) VALUES (?, ?, 'Event', ?, NULL, 1, ?, ?)`,
				uid, creator, ev.ID, now, now)
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return nil
	})
	if err != nil {
		a.log.Warn("work notification", "event", ev.ID, "err", err)
		return
	}
	for _, uid := range people {
		a.navChanged(uid)
	}
	for _, id := range ids {
		a.mailNotification(ctx, id)
	}
}

// eventNotice is what an event's notification says.
type eventNotice struct {
	Title, Excerpt string
}

// eventNotices are the notices for events by id, in one read of the events
// and one of their work.
func (a *App) eventNotices(ctx context.Context, ids []int64) (map[int64]eventNotice, error) {
	out := map[int64]eventNotice{}
	if len(ids) == 0 {
		return out, nil
	}
	s, err := a.settings(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := a.store.QueryContext(ctx, `SELECT ev.id, ev.kind, ev.payload, COALESCE(ev.actor_user_id, 0), COALESCE(ev.actor, ''), COALESCE(t.title, '')
		FROM events ev LEFT JOIN todos t ON t.id = ev.subject_id AND ev.subject_type = 'Todo' WHERE ev.id IN (`+store.Placeholders(len(ids))+`)`, idArgs(ids)...)
	if err != nil {
		return nil, err
	}
	type row struct {
		id, actor            int64
		kind, label, excerpt string
		payload              store.JSON
	}
	list, err := store.ScanAll(rows, func(r *sqlRows) (row, error) {
		var x row
		err := r.Scan(&x.id, &x.kind, &x.payload, &x.actor, &x.label, &x.excerpt)
		return x, err
	})
	if err != nil {
		return nil, err
	}
	names := map[int64]string{}
	for _, x := range list {
		if _, ok := names[x.actor]; !ok {
			names[x.actor] = a.notifierName(ctx, a.store, x.actor, x.label)
		}
		who := names[x.actor]
		if x.actor == 0 {
			who = a.notifierName(ctx, a.store, 0, x.label)
		}
		out[x.id] = eventNotice{Title: todoEventTitle(s, who, x.kind, x.payload.Map()), Excerpt: x.excerpt}
	}
	return out, nil
}
