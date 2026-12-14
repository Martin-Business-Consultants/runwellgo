package core

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/Martin-Business-Consultants/runwellgo/internal/apierr"
	"github.com/Martin-Business-Consultants/runwellgo/internal/store"
)

// Which notifications someone on the team also gets by email
// (User::NotificationEmails): every notification shows under the bell; these
// say which are emailed too. users.email_notifications holds only the kinds
// changed from the defaults, so a kind a release adds starts at its default.
// Their own (Your account › Notifications), or anyone's for whoever manages
// people (their page in Settings › People).

// notificationEmailKinds are each kind of notification (notificationKind),
// in order, and whether it's emailed until someone says.
var notificationEmailKinds = []struct {
	Key     string
	Default bool
}{
	{"mention", true},
	{"client_reply", true},
	{"request", true},
	{"task_assigned", true},
	{"task_completed", true},
	{"task_changed", false},
	{"task_created", false},
}

func notificationEmailDefault(kind string) bool {
	for _, k := range notificationEmailKinds {
		if k.Key == kind {
			return k.Default
		}
	}
	return true
}

func init() { routeSets = append(routeSets, (*App).notificationEmailRoutes) }

func (a *App) notificationEmailRoutes(mux *http.ServeMux) {
	a.handle(mux, "PATCH /api/settings/people/{id}/notifications", a.updateNotificationEmails, tool("update_notification_emails", "Choose which notifications someone gets by email",
		note("Every notification shows in the tray; these say which are also emailed. Kinds: mention (someone mentions them), client_reply (a client writes on work they're on), request (a request comes in for them), task_assigned (someone puts them on work), task_completed (work they're on or added is marked done), task_changed (work they're on changes status or due date), task_created (work is added to an engagement they're on). Your own (your id is in me), or anyone's if you manage people."),
		body("user", `{email_mention, email_client_reply, email_request, email_task_assigned, email_task_completed, email_task_changed, email_task_created: boolean}`, true)))
}

// emailChoices are someone's stored choices: only what differs from the defaults.
func emailChoices(raw string) map[string]bool {
	out := map[string]bool{}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

// emailsNotification is whether a person wants this kind of notification by email.
func (a *App) emailsNotification(ctx context.Context, db store.Querier, userID int64, kind string) (bool, error) {
	var raw string
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(email_notifications, '') FROM users WHERE id = ?`, userID).Scan(&raw); err != nil {
		if isNoRows(err) {
			return false, nil
		}
		return false, err
	}
	if v, ok := emailChoices(raw)[kind]; ok {
		return v, nil
	}
	return notificationEmailDefault(kind), nil
}

// notificationEmailsJSON is every kind and whether it's emailed, as
// users/show.json has them.
func (a *App) notificationEmailsJSON(ctx context.Context, userID int64) (Obj, error) {
	var raw string
	if err := a.store.QueryRowContext(ctx, `SELECT COALESCE(email_notifications, '') FROM users WHERE id = ?`, userID).Scan(&raw); err != nil {
		return nil, err
	}
	choices := emailChoices(raw)
	out := Obj{}
	for _, k := range notificationEmailKinds {
		v, ok := choices[k.Key]
		if !ok {
			v = k.Default
		}
		out = out.Set(k.Key, v)
	}
	return out, nil
}

// notificationEmailsEditable is whether actor may change userID's choices.
func notificationEmailsEditable(c *Ctx, userID int64) bool {
	return c.Actor.User != nil && (c.Actor.User.Person().ID == userID || c.Can("manage_people"))
}

func (a *App) updateNotificationEmails(c *Ctx) error {
	ctx := c.R.Context()
	id, err := c.IntParam("id")
	if err != nil {
		return err
	}
	var name, raw string
	err = a.store.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(name, ''), email_address), COALESCE(email_notifications, '') FROM users
		WHERE id = ? AND agent_owner_id IS NULL`, id).Scan(&name, &raw)
	if isNoRows(err) {
		return notFound("person")
	} else if err != nil {
		return err
	}
	if !notificationEmailsEditable(c, id) {
		return &apierr.Error{Status: 403, Code: "forbidden", Message: "Only " + name + " or someone who manages people can change which emails they get."}
	}
	body, err := c.Wrapped("user")
	if err != nil {
		return err
	}
	choices := emailChoices(raw)
	for _, k := range notificationEmailKinds {
		v, given := body["email_"+k.Key]
		if !given {
			continue
		}
		if on := boolOf(v); on == k.Default {
			delete(choices, k.Key)
		} else {
			choices[k.Key] = on
		}
	}
	var stored any
	if len(choices) > 0 {
		b, err := json.Marshal(choices)
		if err != nil {
			return err
		}
		stored = string(b)
	}
	if err := a.write(ctx, c.Actor, func(t *Tx) error {
		return t.update("users", id, map[string]any{"email_notifications": stored})
	}); err != nil {
		return err
	}
	out, err := a.notificationEmailsJSON(ctx, id)
	if err != nil {
		return err
	}
	who := name + " gets"
	if id == c.Actor.User.Person().ID {
		who = "you get"
	}
	c.Summary = "Saved which notifications " + who + " by email."
	return c.JSON(200, O("summary", c.Summary, "id", id, "notification_emails", out))
}
