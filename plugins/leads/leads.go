// Package leads is Leads: the people who might become clients, from a
// website's form or a call, worked to won or lost. Ported from the Rails
// plugin (github.com/Martin-Business-Consultants/runwell-leads), whose
// tables it keeps so a Rails install's leads, stages, templates and form
// addresses carry over, and made simpler: a lead has one next follow-up
// (what, and by when) instead of a plan of steps, and a stage may suggest
// the follow-up a lead gets on arriving there.
//
// Nothing reaches the client list until a lead is won: winning makes the
// client (or adds to one on file), its person as a contact, a note with
// the story so far and, when asked, a first piece of work.
package leads

import (
	"context"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// Key is the plugin's key.
const Key = "leads"

// Permissions: anyone on staff works leads; marking one won is owners'
// and managers' (Rails' win_leads), as are the stages, templates and forms.
const (
	winPerm      = Key + ":win"
	settingsPerm = Key + ":settings"
	deletePerm   = "delete_records"
)

// schema is the Rails plugin's tables (3.1), and what the Go plugin adds:
// a stage's suggested follow-up.
const schema = `
CREATE TABLE IF NOT EXISTS leads_stages (
	id integer PRIMARY KEY AUTOINCREMENT NOT NULL,
	name varchar NOT NULL,
	position integer DEFAULT 0 NOT NULL,
	created_at datetime(6) NOT NULL,
	updated_at datetime(6) NOT NULL
);
ALTER TABLE leads_stages ADD COLUMN follow_up varchar;
ALTER TABLE leads_stages ADD COLUMN follow_up_days integer;
CREATE TABLE IF NOT EXISTS leads_leads (
	id integer PRIMARY KEY AUTOINCREMENT NOT NULL,
	name varchar,
	email varchar,
	phone varchar,
	company varchar,
	website varchar,
	message text,
	source varchar,
	external_id varchar,
	details json DEFAULT '{}' NOT NULL,
	referrer_name varchar,
	referrer_email varchar,
	state varchar DEFAULT 'open' NOT NULL,
	stage_id integer,
	owner_id integer,
	created_by_id integer,
	value_cents integer,
	next_step varchar,
	next_step_on date,
	lost_reason varchar,
	client_id integer,
	closed_at datetime(6),
	submissions_count integer DEFAULT 1 NOT NULL,
	last_submitted_at datetime(6),
	last_activity_at datetime(6),
	created_at datetime(6) NOT NULL,
	updated_at datetime(6) NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS index_leads_leads_on_external_id ON leads_leads (external_id);
CREATE INDEX IF NOT EXISTS index_leads_leads_on_email ON leads_leads (email);
CREATE INDEX IF NOT EXISTS index_leads_leads_on_state_and_stage_id ON leads_leads (state, stage_id);
CREATE INDEX IF NOT EXISTS index_leads_leads_on_owner_id ON leads_leads (owner_id);
CREATE INDEX IF NOT EXISTS index_leads_leads_on_next_step_on ON leads_leads (next_step_on);
CREATE TABLE IF NOT EXISTS leads_activities (
	id integer PRIMARY KEY AUTOINCREMENT NOT NULL,
	lead_id integer NOT NULL,
	user_id integer,
	kind varchar NOT NULL,
	body text,
	data json DEFAULT '{}' NOT NULL,
	created_at datetime(6) NOT NULL
);
CREATE INDEX IF NOT EXISTS index_leads_activities_on_lead_id_and_created_at ON leads_activities (lead_id, created_at);
CREATE TABLE IF NOT EXISTS leads_capture_keys (
	id integer PRIMARY KEY AUTOINCREMENT NOT NULL,
	name varchar NOT NULL,
	token varchar NOT NULL,
	leads_count integer DEFAULT 0 NOT NULL,
	last_used_at datetime(6),
	created_at datetime(6) NOT NULL,
	updated_at datetime(6) NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS index_leads_capture_keys_on_token ON leads_capture_keys (token);
CREATE TABLE IF NOT EXISTS leads_settings (
	id integer PRIMARY KEY AUTOINCREMENT NOT NULL,
	notify_user_ids json DEFAULT '[]' NOT NULL,
	created_at datetime(6) NOT NULL,
	updated_at datetime(6) NOT NULL
);
ALTER TABLE leads_settings ADD COLUMN digest_hour integer DEFAULT 7;
ALTER TABLE leads_settings ADD COLUMN cold_after_days integer DEFAULT 10;
CREATE TABLE IF NOT EXISTS leads_templates (
	id integer PRIMARY KEY AUTOINCREMENT NOT NULL,
	name varchar NOT NULL,
	subject varchar NOT NULL,
	body text,
	position integer DEFAULT 0 NOT NULL,
	created_at datetime(6) NOT NULL,
	updated_at datetime(6) NOT NULL
);
`

// Module is the plugin, compiled in.
func Module() *plugin.Module {
	id := param("id", "integer", "The lead's id.", true)
	followUp := `next_step (the next follow-up: what to do), next_step_on (by when, YYYY-MM-DD)`
	return &plugin.Module{
		Manifest: plugin.Manifest{
			Key:         Key,
			Name:        "Leads",
			Version:     "4.0.0",
			Author:      "Runwell",
			Homepage:    "https://github.com/Martin-Business-Consultants/runwell-leads",
			Description: "The people who might become clients, from your website's forms and your calls: each with a stage, someone on it and its next follow-up, emailed from templates, flagged when it's late or going cold, and turned into a client when you win it.",
			Permissions: plugin.Grants{Tables: true, RecordsRead: true, RecordsWrite: true, Mail: true, Notify: true, Storage: true},
			Capabilities: []plugin.Capability{
				{Key: winPerm, Label: "Mark leads won", Roles: []string{"owner", "manager"}},
				{Key: settingsPerm, Label: "Change lead stages, templates and forms", Roles: []string{"owner", "manager"}},
			},
			Schema: schema,
			Tasks:  []plugin.TaskSpec{{Name: "digest", Every: "15m"}},
			Routes: []plugin.Route{
				staff("GET", "/leads", "list", "", &plugin.Tool{Name: "list_leads", Title: "List leads",
					Description: "Leads, newest first. show: open (default), due (a follow-up due today or late), attention (open ones with a late follow-up, none at all, or going cold), won, lost or all. owner: me, nobody (unassigned), or someone's id or name. stage: a stage's id (show_leads_settings lists them). source: where they came from. q: words to match.",
					Query: []plugin.ToolParam{
						param("show", "", "open, due, attention, won, lost or all.", false),
						param("owner", "", "me, nobody, or someone's id or name.", false),
						param("stage", "integer", "A stage's id.", false),
						param("source", "", "Where they came from.", false),
						param("q", "", "Words to match.", false),
					}}),
				staff("GET", "/leads/{id}", "show", "", &plugin.Tool{Name: "show_lead", Title: "Show a lead",
					Description: "Who they are, what they asked for, what their form sent (details), the stage, who's on it, the value, the next follow-up, whether it's late or going cold, and its history (calls, emails, meetings, notes, changes).",
					Query:       []plugin.ToolParam{id}}),
				staff("POST", "/leads", "create", "", &plugin.Tool{Name: "create_lead", Title: "Add a lead",
					Description: "Someone who might become a client: a name, email or company at least. It starts at the first stage with its follow-up unless stage_id or next_step say otherwise, and nobody on it unless owner_id does (\"me\" for you). From call notes: put what they need in message, then log_lead_activity the call.",
					Wrap:        "lead",
					Body:        `{name, email, phone, company, website, message (HTML or text), source, value_cents, stage_id, owner_id (or "me"), ` + followUp + `, referrer_name, referrer_email}`}),
				staff("PATCH", "/leads/{id}", "update", "", &plugin.Tool{Name: "update_lead", Title: "Change a lead",
					Description: "Fields left out stay as they are. Moving it to another stage (stage_id) gives it that stage's follow-up when it has none. next_step blank clears the follow-up; done: true says it was done (and next_step, when given, is the next).",
					Query:       []plugin.ToolParam{id},
					Wrap:        "lead",
					Body:        `{name, email, phone, company, website, message, source, value_cents, stage_id, owner_id (or "me", or null for nobody), ` + followUp + `, done}`}),
				staff("DELETE", "/leads/{id}", "destroy", deletePerm, &plugin.Tool{Name: "delete_lead", Title: "Delete a lead",
					Description: "For spam or a mistake: it's gone with its history. Lose it instead to keep it.",
					Query:       []plugin.ToolParam{id}}),
				staff("POST", "/leads/{id}/claim", "claim", "", &plugin.Tool{Name: "claim_lead", Title: "Take a lead nobody has",
					Query: []plugin.ToolParam{id}}),
				staff("POST", "/leads/{id}/activities", "logActivity", "", &plugin.Tool{Name: "log_lead_activity", Title: "Log a call, email, meeting or note on a lead",
					Description: "What happened (kind: call, email, meeting or note; body: what was said), and in the same save where it stands now: stage_id, and the next follow-up agreed (next_step, next_step_on). A call or meeting with no next_step keeps the follow-up it had unless done is true. After a sales call: log it with the debrief, move the stage, and set the follow-up you promised.",
					Query:       []plugin.ToolParam{id},
					Wrap:        "activity",
					Body:        `{kind (required): call|email|meeting|note, body (required), stage_id, ` + followUp + `, done (true: the follow-up it had is done)}`}),
				staff("DELETE", "/leads/{id}/activities/{activity_id}", "removeActivity", "", &plugin.Tool{Name: "remove_lead_activity", Title: "Remove a logged call, email, meeting or note",
					Description: "Only one a person logged (not a change the lead recorded), by whoever logged it or someone who may delete records.",
					Query:       []plugin.ToolParam{id, param("activity_id", "integer", "The entry's id.", true)}}),
				staff("POST", "/leads/{id}/win", "win", winPerm, &plugin.Tool{Name: "win_lead", Title: "Mark a lead won: it becomes a client",
					Description: "Makes the client (client_name, the company or name by default; or client_id for one on file), the lead's person as a contact, an internal note on the client with the story so far, and, with work_title, a first piece of work (work_label: project, work_order or service). Then write their proposal with create_agreement on it.",
					Query:       []plugin.ToolParam{id},
					Wrap:        "win",
					Body:        `{client_id, client_name, work_title, work_label: project|work_order|service, work_shape: fixed|recurring}`}),
				staff("POST", "/leads/{id}/lose", "lose", "", &plugin.Tool{Name: "lose_lead", Title: "Mark a lead lost",
					Description: "reason: not_a_fit, no_budget, went_quiet, chose_someone_else, not_now or spam; note says more. It stays, and reopens if they write again.",
					Query:       []plugin.ToolParam{id},
					Params:      []plugin.ToolParam{param("reason", "", "Why it was lost.", true), param("note", "", "More on why.", false)}}),
				staff("POST", "/leads/{id}/reopen", "reopen", "", &plugin.Tool{Name: "reopen_lead", Title: "Reopen a lost lead",
					Description: "Back at the stage it was at (the first if none), with a follow-up for today.",
					Query:       []plugin.ToolParam{id}}),
				staff("GET", "/leads/{id}/email", "draftEmail", "", &plugin.Tool{Name: "show_lead_email", Title: "Draft an email to a lead",
					Description: "The email a template makes for this lead (template_id; the stage's or the first if blank), its placeholders filled in: to, subject and body, to change and send with send_lead_email.",
					Query:       []plugin.ToolParam{id, param("template_id", "integer", "The template to start from.", false)}}),
				staff("POST", "/leads/{id}/email", "sendEmail", "", &plugin.Tool{Name: "send_lead_email", Title: "Email a lead",
					Description: "Sends subject and body (plain text; {{first_name}} and the other placeholders are filled in) to the lead's email, from Runwell's address under your name, replies and a copy to you. It's logged on the lead. done: true marks its follow-up done; next_step and next_step_on set the next one.",
					Query:       []plugin.ToolParam{id},
					Wrap:        "email",
					Body:        `{subject (required), body (required), template_id, done, ` + followUp + `}`,
					Confirm:     "Emails the lead from your name (show_lead_email shows who and what)."}),
				staff("POST", "/bulk", "bulk", "", &plugin.Tool{Name: "bulk_update_leads", Title: "Change several leads at once",
					Description: "ids, and one of: owner_id (or \"me\", or null for nobody), stage_id, lose (a reason), delete (true; needs the delete permission).",
					Wrap:        "bulk", Body: `{ids (required), owner_id, stage_id, lose, delete}`}),

				staff("GET", "/settings", "settings", "", &plugin.Tool{Name: "show_leads_settings", Title: "Show the leads settings",
					Description: "Who's told when a lead comes in (nobody picked: every owner and manager), the morning email's hour and when a lead goes cold, the stages in order with each one's suggested follow-up and how many open leads it holds, the email templates and the forms that send leads in."}),
				staff("PATCH", "/settings", "updateSettings", settingsPerm, &plugin.Tool{Name: "update_leads_settings", Title: "Change the leads settings",
					Wrap: "settings", Body: `{notify_user_ids (people told when a lead comes in; [] for every owner and manager), digest_hour (0-23; null for no morning email), cold_after_days}`}),
				staff("POST", "/stages", "createStage", settingsPerm, &plugin.Tool{Name: "create_lead_stage", Title: "Add a lead stage",
					Description: "At the end unless position says where. follow_up is what a lead arriving there should do next, follow_up_days how many days on.",
					Wrap:        "stage", Body: `{name (required), position, follow_up, follow_up_days}`}),
				staff("PATCH", "/stages/{id}", "updateStage", settingsPerm, &plugin.Tool{Name: "update_lead_stage", Title: "Change a lead stage",
					Query: []plugin.ToolParam{param("id", "integer", "The stage's id.", true)},
					Wrap:  "stage", Body: `{name, position, follow_up, follow_up_days}`}),
				staff("DELETE", "/stages/{id}", "deleteStage", settingsPerm, &plugin.Tool{Name: "delete_lead_stage", Title: "Delete a lead stage",
					Description: "Its open leads move to move_to (a stage's id; the first other stage if blank). Not the last one.",
					Query:       []plugin.ToolParam{param("id", "integer", "The stage's id.", true), param("move_to", "integer", "Where its leads go.", false)}}),
				staff("POST", "/templates", "createTemplate", settingsPerm, &plugin.Tool{Name: "create_lead_template", Title: "Add a lead email template",
					Description: "subject and body are plain text with placeholders: {{first_name}}, {{name}}, {{company}}, {{my_first_name}}, {{my_name}}, {{business}}.",
					Wrap:        "template", Body: `{name (required), subject (required), body, position}`}),
				staff("PATCH", "/templates/{id}", "updateTemplate", settingsPerm, &plugin.Tool{Name: "update_lead_template", Title: "Change a lead email template",
					Query: []plugin.ToolParam{param("id", "integer", "The template's id.", true)},
					Wrap:  "template", Body: `{name, subject, body, position}`}),
				staff("DELETE", "/templates/{id}", "deleteTemplate", settingsPerm, &plugin.Tool{Name: "delete_lead_template", Title: "Delete a lead email template",
					Query: []plugin.ToolParam{param("id", "integer", "The template's id.", true)}}),
				// Forms' addresses are made in the browser only: they let anyone add leads.
				staff("POST", "/forms", "createForm", settingsPerm, nil),
				staff("PATCH", "/forms/{id}", "updateForm", settingsPerm, nil),
				staff("DELETE", "/forms/{id}", "deleteForm", settingsPerm, nil),
				staff("POST", "/digest", "sendDigest", "", &plugin.Tool{Name: "send_leads_digest", Title: "Email me my leads now",
					Description: "The morning email, now, to you: your leads' follow-ups due today or late, and which are going cold."}),
				staff("GET", "/badge", "badge", "", nil),

				// A website's form posts here, with no sign-in: a form's key, never an id.
				{Method: "POST", Path: "/capture/{token}", Export: "capture", Public: true, MaxBody: 64 << 10},
			},
			// The address the Rails plugin gave websites' forms keeps working.
			Addresses: []plugin.Address{{Method: "POST", Path: "/leads/capture/{token}", To: "/capture/{token}"}},
			Nav:       &plugin.NavPage{Label: "Leads", Path: "/leads", Icon: "funnel", Badge: "/badge"},
		},
		Handlers: map[string]plugin.Handler{
			"list": handler(list), "show": handler(show), "create": handler(create), "update": handler(update), "destroy": handler(destroy),
			"claim": handler(claim), "logActivity": handler(logActivity), "removeActivity": handler(removeActivity),
			"win": handler(win), "lose": handler(lose), "reopen": handler(reopen),
			"draftEmail": handler(draftEmail), "sendEmail": handler(sendEmail), "bulk": handler(bulk),
			"settings": handler(showSettings), "updateSettings": handler(updateSettings),
			"createStage": handler(createStage), "updateStage": handler(updateStage), "deleteStage": handler(deleteStage),
			"createTemplate": handler(createTemplate), "updateTemplate": handler(updateTemplate), "deleteTemplate": handler(deleteTemplate),
			"createForm": handler(createForm), "updateForm": handler(updateForm), "deleteForm": handler(deleteForm),
			"sendDigest": handler(sendDigest), "badge": handler(badge), "capture": capture,
		},
		Tasks: map[string]plugin.Task{"digest": digestTask},
	}
}

func staff(method, path, export, capability string, tool *plugin.Tool) plugin.Route {
	return plugin.Route{Method: method, Path: path, Export: export, Capability: capability, Tool: tool}
}

func param(name, typ, description string, required bool) plugin.ToolParam {
	return plugin.ToolParam{Name: name, Type: typ, Description: description, Required: required}
}

// ensure gives a new install its settings row, four stages with their
// follow-ups and five templates, as the Rails plugin's migrations did; an
// install that has them (a Rails one) keeps its own, and its stages take
// their first planned step as their follow-up.
func ensure(ctx context.Context, api *plugin.API) error {
	ts := now()
	var n int
	if err := api.QueryRow(ctx, `SELECT count(*) FROM leads_settings`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if _, err := api.Exec(ctx, `INSERT INTO leads_settings (notify_user_ids, digest_hour, cold_after_days, created_at, updated_at) VALUES ('[]', 7, 10, ?, ?)`, ts, ts); err != nil {
			return err
		}
	}
	if err := api.QueryRow(ctx, `SELECT count(*) FROM leads_stages`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		for i, s := range starterStages {
			if _, err := api.Exec(ctx, `INSERT INTO leads_stages (name, position, follow_up, follow_up_days, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
				s.name, i, s.followUp, s.days, ts, ts); err != nil {
				return err
			}
		}
	} else {
		// A Rails install: each stage's first planned step is its follow-up.
		// (The plan's table is the Rails plugin's; there's none on a new install.)
		_, _ = api.Exec(ctx, `UPDATE leads_stages SET
			follow_up = (SELECT p.title FROM leads_playbook_steps p WHERE p.stage_id = leads_stages.id ORDER BY p.position, p.id LIMIT 1),
			follow_up_days = (SELECT p.days_after FROM leads_playbook_steps p WHERE p.stage_id = leads_stages.id ORDER BY p.position, p.id LIMIT 1)
			WHERE follow_up IS NULL`)
	}
	if err := api.QueryRow(ctx, `SELECT count(*) FROM leads_templates`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		for i, t := range starterTemplates {
			if _, err := api.Exec(ctx, `INSERT INTO leads_templates (name, subject, body, position, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
				t.name, t.subject, t.body, i, ts, ts); err != nil {
				return err
			}
		}
	}
	return nil
}

var starterStages = []struct {
	name, followUp string
	days           int
}{
	{"New", "Reply and book a call", 0},
	{"Call booked", "Look them up before the call: their site, goals, competitors", 0},
	{"Call held", "Send the call recap and the proposal", 1},
	{"Proposal sent", "Check the proposal reached them", 2},
}

var starterTemplates = []struct{ name, subject, body string }{
	{"Book a call", "A quick call?", "Hi {{first_name}},\n\nThanks for getting in touch. The quickest way to see whether we can help is a short call: 20 minutes on what you're after and where you are now.\n\nWhich of these suits you, or send a time that works better?\n\n…\n…\n\n{{my_first_name}}"},
	{"Call recap", "Our call, and what happens next", "Hi {{first_name}},\n\nThanks for your time today. Here's what I heard, so we're on the same page:\n\nWhere you are now: …\nWhat you want: …\nTiming and budget: …\n\nNext: I'll send a proposal by …. If I've missed anything, just reply.\n\n{{my_first_name}}"},
	{"Proposal check-in", "Did the proposal come through?", "Hi {{first_name}},\n\nJust checking the proposal reached you. Happy to walk through it on a quick call if that's easier than reading it.\n\n{{my_first_name}}"},
	{"Following up", "Any questions on the proposal?", "Hi {{first_name}},\n\nFollowing up on the proposal. Is there anything you'd like changed, or anyone else who should see it before you decide?\n\n{{my_first_name}}"},
	{"Last nudge", "Should I close this out?", "Hi {{first_name}},\n\nI haven't heard back, so I'm guessing the timing isn't right. Shall I close this out for now? If things change, reply here and we'll pick it up where we left off.\n\n{{my_first_name}}"},
}
