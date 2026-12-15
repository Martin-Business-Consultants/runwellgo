package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// A backup from the Rails core 6.0 or later is brought back to the layout
// this build opens before it's checked: what its migrations since this build
// was ported did, undone (db/migrate in runwellv2, 20261108090000 on):
//
//   - works and tasks are engagements and todos again, down to their columns,
//     the types records are stored under (Work → Engagement, Task → Todo)
//     and the event kinds (work.closed → engagement.closed);
//   - a client's people, folded into users with the client role, are
//     contacts again (the contact row each came from, brought up to date, or
//     a new one), and whatever pointed at them points at the contact;
//   - a task on a client and no work is a request again while it waits to be
//     taken on (or was declined); the rest, done or taken on, go into one
//     work order per client, "Client tasks", closed when they're all done;
//   - a work with no agreement gets the draft one this build starts every
//     engagement with, and sections that lost theirs join it (before the
//     client tasks' work orders are made: they need none);
//   - the work types' names and prefixes are Settings › Names' again;
//   - the core tables this build has no use for (intake shifts, push
//     subscriptions, workspace links…) are dropped; the plugins' stay.
//
// The search index is rebuilt on the first start (Report.Reindex). It all
// happens in the staged copy, in one transaction: the backup itself is
// untouched, and a conversion that fails leaves nothing behind.

// Converted is what a conversion changed, for the report.
type Converted struct {
	From      string `json:"from"`
	Contacts  int    `json:"contacts"`
	Requests  int    `json:"requests"`
	Collected int    `json:"collected"`
	Drafts    int    `json:"drafts"`
}

// typeColumns are the columns that store a record's type by name.
var typeColumns = map[string]string{
	"active_storage_attachments": "record_type", "custom_fields": "model_type", "custom_values": "subject_type",
	"documents": "documentable_type", "events": "subject_type", "mentions": "source_type", "notes": "subject_type",
	"notifications": "source_type", "searchable_documents": "searchable_type",
}

// pointers are the columns that point at any record (type, id), moved with
// a task that becomes a request.
var pointers = map[string]string{
	"notes": "subject", "documents": "documentable", "events": "subject",
	"mentions": "source", "notifications": "source", "custom_values": "subject",
}

// railsCoreOnly are the Rails core's tables this build has no use for.
// Several hold keys on users and tasks that would stop this build deleting
// them.
var railsCoreOnly = []string{"discussion_reads", "contact_works", "intake_shifts", "push_subscriptions", "pending_removals", "workspace_links", "work_types"}

type converter struct {
	ctx context.Context //nolint:containedctx // one conversion's, for its steps
	tx  *sql.Tx
	now string
	out *Converted
}

// convertNewerRails converts the database at path in place when it's in the
// newer layout; nil when it isn't.
func convertNewerRails(ctx context.Context, path, version string) (*Converted, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(0)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	newer, err := newerRailsDB(ctx, db)
	if err != nil || !newer {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	c := &converter{ctx: ctx, tx: tx, now: time.Now().UTC().Format("2006-01-02 15:04:05.000000"), out: &Converted{From: version}}
	steps := []struct {
		name string
		fn   func() error
	}{
		{"renaming works and tasks", c.rename},
		{"bringing back contacts", c.contacts},
		{"bringing back requests", c.requests},
		{"draft agreements", c.drafts},
		{"collecting tasks on a client", c.collect},
		{"names", c.names},
		{"leftover tables", c.leftovers},
	}
	for _, s := range steps {
		if err := s.fn(); err != nil {
			return nil, fmt.Errorf("converting a Runwell %s backup: %s: %w", version, s.name, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return c.out, nil
}

func (c *converter) exec(query string, args ...any) error {
	_, err := c.tx.ExecContext(c.ctx, query, args...)
	return err
}

func (c *converter) has(table string) (bool, error) {
	var n int
	err := c.tx.QueryRowContext(c.ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&n)
	return n > 0, err
}

func (c *converter) hasColumn(table, column string) (bool, error) {
	var n int
	err := c.tx.QueryRowContext(c.ctx, `SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&n)
	return n > 0, err
}

// addColumn adds a column this build's schema has when it's missing, for
// the steps that write it before the start adds the rest.
func (c *converter) addColumn(table, column, def string) error {
	if ok, err := c.hasColumn(table, column); err != nil || ok {
		return err
	}
	return c.exec(fmt.Sprintf(`ALTER TABLE %q ADD COLUMN %q %s`, table, column, def))
}

func (c *converter) rename() error {
	for _, q := range []string{
		`ALTER TABLE works RENAME TO engagements`,
		`ALTER TABLE tasks RENAME TO todos`,
		`ALTER TABLE todos RENAME COLUMN work_id TO engagement_id`,
		`ALTER TABLE scope_items RENAME COLUMN work_id TO engagement_id`,
		`ALTER TABLE assignments RENAME COLUMN task_id TO todo_id`,
	} {
		if err := c.exec(q); err != nil {
			return fmt.Errorf("%s: %w", q, err)
		}
	}
	for table, column := range typeColumns {
		ok, err := c.hasColumn(table, column)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		for from, to := range map[string]string{"Work": "Engagement", "Task": "Todo"} {
			if err := c.exec(fmt.Sprintf(`UPDATE %q SET %q = ? WHERE %q = ?`, table, column, column), to, from); err != nil {
				return err
			}
		}
	}
	if err := c.exec(`UPDATE events SET kind = 'engagement.' || substr(kind, 6) WHERE kind LIKE 'work.%'`); err != nil {
		return err
	}
	if err := c.exec(`UPDATE events SET kind = 'todo.' || substr(kind, 6) WHERE kind LIKE 'task.%'`); err != nil {
		return err
	}
	return c.webhookKinds()
}

func oldKind(kind string) string {
	switch {
	case strings.HasPrefix(kind, "work."):
		return "engagement." + strings.TrimPrefix(kind, "work.")
	case strings.HasPrefix(kind, "task."):
		return "todo." + strings.TrimPrefix(kind, "task.")
	}
	return kind
}

func (c *converter) webhookKinds() error {
	if ok, err := c.hasColumn("webhook_endpoints", "kinds"); err != nil || !ok {
		return err
	}
	type endpoint struct {
		id    int64
		kinds []string
	}
	var all []endpoint
	if err := c.each(func(rows *sql.Rows) error {
		var e endpoint
		var raw string
		if err := rows.Scan(&e.id, &raw); err != nil {
			return err
		}
		if json.Unmarshal([]byte(raw), &e.kinds) == nil {
			all = append(all, e)
		}
		return nil
	}, `SELECT id, kinds FROM webhook_endpoints WHERE kinds IS NOT NULL`); err != nil {
		return err
	}
	for _, e := range all {
		kinds := make([]string, len(e.kinds))
		for i, k := range e.kinds {
			kinds[i] = oldKind(k)
		}
		raw, _ := json.Marshal(kinds)
		if err := c.exec(`UPDATE webhook_endpoints SET kinds = ? WHERE id = ?`, string(raw), e.id); err != nil {
			return err
		}
	}
	return nil
}

// contacts makes each client-role user a contact again, maps the one to
// the other (contact_map), points what named the user at the contact, and
// removes the user.
func (c *converter) contacts() error {
	ok, err := c.hasColumn("users", "client_id")
	if err != nil || !ok {
		return err
	}
	if err := c.exec(`CREATE TABLE IF NOT EXISTS "contacts" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "client_id" integer NOT NULL, "name" varchar NOT NULL, "email" varchar, "phone" varchar, "role" varchar, "can_approve" boolean DEFAULT 0 NOT NULL, "archived_at" datetime(6), "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL, "portal_access" boolean DEFAULT 0 NOT NULL)`); err != nil {
		return err
	}
	if err := c.exec(`CREATE TEMP TABLE contact_map (user_id integer PRIMARY KEY, contact_id integer NOT NULL)`); err != nil {
		return err
	}
	type person struct {
		id, clientID                  int64
		legacy                        sql.NullInt64
		name                          string
		email, phone, title, archived sql.NullString
		created, updated              string
		portalAccess, canApprove      bool
	}
	var people []person
	if err := c.each(func(rows *sql.Rows) error {
		var p person
		if err := rows.Scan(&p.id, &p.clientID, &p.legacy, &p.name, &p.email, &p.phone, &p.title, &p.archived,
			&p.created, &p.updated, &p.portalAccess, &p.canApprove); err != nil {
			return err
		}
		people = append(people, p)
		return nil
	}, `SELECT id, client_id, legacy_contact_id, name, email_address, phone, title, deactivated_at,
		created_at, updated_at, portal_access, can_approve FROM users WHERE role = 'client' AND client_id IS NOT NULL`); err != nil {
		return err
	}
	for _, p := range people {
		contactID := p.legacy.Int64
		var found int
		if p.legacy.Valid {
			if err := c.tx.QueryRowContext(c.ctx, `SELECT count(*) FROM contacts WHERE id = ?`, contactID).Scan(&found); err != nil {
				return err
			}
		}
		if found > 0 {
			// The contact it came from: brought up to date (an email the
			// fold left off, as another's, stays the contact's own).
			err = c.exec(`UPDATE contacts SET client_id = ?, name = ?, email = COALESCE(?, email), phone = ?, role = ?, archived_at = ?,
				portal_access = ?, can_approve = ?, updated_at = ? WHERE id = ?`,
				p.clientID, p.name, p.email, p.phone, p.title, p.archived, p.portalAccess, p.canApprove, p.updated, contactID)
		} else {
			var res sql.Result
			res, err = c.tx.ExecContext(c.ctx, `INSERT INTO contacts (client_id, name, email, phone, role, archived_at, portal_access, can_approve, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, p.clientID, p.name, p.email, p.phone, p.title, p.archived, p.portalAccess, p.canApprove, p.created, p.updated)
			if err == nil {
				contactID, err = res.LastInsertId()
			}
		}
		if err != nil {
			return err
		}
		if err := c.exec(`INSERT INTO contact_map (user_id, contact_id) VALUES (?, ?)`, p.id, contactID); err != nil {
			return err
		}
		c.out.Contacts++
	}
	if err := c.repointContacts(); err != nil {
		return err
	}
	// A client's sign-in is its own again (portal_sessions on contacts):
	// they sign in afresh.
	if ok, err := c.has("portal_sessions"); err != nil {
		return err
	} else if ok {
		if err := c.exec(`DELETE FROM portal_sessions`); err != nil {
			return err
		}
	}
	return c.exec(`DELETE FROM users WHERE id IN (SELECT user_id FROM contact_map)`)
}

func (c *converter) repointContacts() error {
	const contactOf = `(SELECT contact_id FROM contact_map WHERE user_id = %s)`
	const isContact = `%s IN (SELECT user_id FROM contact_map)`
	if err := c.exec(`UPDATE todos SET contact_id = ` + fmt.Sprintf(contactOf, "todos.contact_id") + ` WHERE contact_id IS NOT NULL`); err != nil {
		return err
	}
	for _, table := range []string{"access_tokens", "oauth_grants"} {
		if ok, err := c.has(table); err != nil {
			return err
		} else if !ok {
			continue
		}
		if err := c.addColumn(table, "contact_id", "integer"); err != nil {
			return err
		}
		if err := c.exec(fmt.Sprintf(`UPDATE %s SET contact_id = `+contactOf+`, user_id = NULL WHERE `+isContact, table, table+".user_id", "user_id")); err != nil {
			return err
		}
	}
	if err := c.addColumn("documents", "uploaded_by_contact_id", "integer"); err != nil {
		return err
	}
	if err := c.exec(`UPDATE documents SET uploaded_by_contact_id = ` + fmt.Sprintf(contactOf, "documents.uploaded_by_id") + `, uploaded_by_id = NULL WHERE ` + fmt.Sprintf(isContact, "uploaded_by_id")); err != nil {
		return err
	}
	if err := c.addColumn("notes", "contact_id", "integer"); err != nil {
		return err
	}
	if err := c.exec(`UPDATE notes SET contact_id = ` + fmt.Sprintf(contactOf, "notes.author_id") + `, author_id = NULL WHERE ` + fmt.Sprintf(isContact, "author_id")); err != nil {
		return err
	}
	if err := c.exec(`UPDATE events SET subject_id = ` + fmt.Sprintf(contactOf, "events.subject_id") + ` WHERE subject_type = 'Contact' AND ` + fmt.Sprintf(isContact, "subject_id")); err != nil {
		return err
	}
	if err := c.exec(`UPDATE events SET actor_user_id = NULL WHERE ` + fmt.Sprintf(isContact, "actor_user_id")); err != nil {
		return err
	}
	for table, column := range map[string]string{"assignments": "user_id", "notifications": "user_id", "mentions": "mentionee_id"} {
		if err := c.exec(fmt.Sprintf(`DELETE FROM %s WHERE `+isContact, table, column)); err != nil {
			return err
		}
	}
	return c.exec(`UPDATE todos SET owner_id = NULL WHERE ` + fmt.Sprintf(isContact, "owner_id"))
}

// requests makes a request again of each task on no work that waits to be
// taken on, was declined, or has no client.
func (c *converter) requests() error {
	if ok, err := c.hasColumn("todos", "intake_at"); err != nil || !ok {
		return err
	}
	if err := c.exec(`CREATE TABLE IF NOT EXISTS "requests" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "client_id" integer, "contact_id" integer, "sender_name" varchar, "sender_email" varchar, "subject" varchar NOT NULL, "body" text, "source" varchar NOT NULL, "status" varchar DEFAULT 'open' NOT NULL, "promoted_type" varchar, "promoted_id" bigint, "dismissed_reason" varchar, "received_at" datetime(6) NOT NULL, "triaged_by_id" integer, "triaged_at" datetime(6), "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL)`); err != nil {
		return err
	}
	type task struct {
		id                              int64
		clientID, contactID, declinedBy sql.NullInt64
		title, source, status, created  string
		body, senderName, senderEmail   sql.NullString
		intake, declined, completed     sql.NullString
		updated                         string
	}
	var tasks []task
	err := c.each(func(rows *sql.Rows) error {
		var t task
		if err := rows.Scan(&t.id, &t.clientID, &t.contactID, &t.declinedBy, &t.title, &t.source, &t.status, &t.created,
			&t.body, &t.senderName, &t.senderEmail, &t.intake, &t.declined, &t.completed, &t.updated); err != nil {
			return err
		}
		tasks = append(tasks, t)
		return nil
	}, `SELECT id, client_id, contact_id, declined_by_id, title, COALESCE(source, 'app'), status, created_at,
		description, sender_name, sender_email, intake_at, declined_at, completed_at, updated_at FROM todos
		WHERE engagement_id IS NULL AND (client_id IS NULL OR (intake_at IS NOT NULL AND accepted_at IS NULL AND (status != 'done' OR declined_at IS NOT NULL)))`)
	if err != nil {
		return err
	}
	for _, t := range tasks {
		status, triagedAt := "open", sql.NullString{}
		if t.declined.Valid || t.status == "done" {
			status, triagedAt = "dismissed", t.declined
			if !triagedAt.Valid {
				triagedAt = t.completed
			}
		}
		received := t.created
		if t.intake.Valid {
			received = t.intake.String
		}
		res, err := c.tx.ExecContext(c.ctx, `INSERT INTO requests (client_id, contact_id, sender_name, sender_email, subject, body, source, status,
			received_at, triaged_by_id, triaged_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			t.clientID, t.contactID, t.senderName, t.senderEmail, t.title, t.body, t.source, status,
			received, t.declinedBy, triagedAt, t.created, t.updated)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		for table, name := range pointers {
			if err := c.exec(fmt.Sprintf(`UPDATE %s SET %s_type = 'Request', %s_id = ? WHERE %s_type = 'Todo' AND %s_id = ?`, table, name, name, name, name), id, t.id); err != nil {
				return err
			}
		}
		if err := c.exec(`DELETE FROM assignments WHERE todo_id = ?`, t.id); err != nil {
			return err
		}
		if err := c.exec(`DELETE FROM todos WHERE id = ?`, t.id); err != nil {
			return err
		}
		c.out.Requests++
	}
	return nil
}

// collect puts each client's remaining tasks on no work into a work order of
// their own.
func (c *converter) collect() error {
	if ok, err := c.hasColumn("todos", "client_id"); err != nil || !ok {
		return err
	}
	clients, err := c.ints(`SELECT DISTINCT client_id FROM todos WHERE engagement_id IS NULL AND client_id IS NOT NULL ORDER BY client_id`)
	if err != nil {
		return err
	}
	prefix, err := c.prefix("work_order", "WO")
	if err != nil {
		return err
	}
	for _, clientID := range clients {
		var first, last string
		var open int
		if err := c.tx.QueryRowContext(c.ctx, `SELECT min(created_at), max(COALESCE(completed_at, updated_at)), sum(status != 'done')
			FROM todos WHERE engagement_id IS NULL AND client_id = ?`, clientID).Scan(&first, &last, &open); err != nil {
			return err
		}
		ref, err := c.nextRef(prefix)
		if err != nil {
			return err
		}
		var closedAt, outcome any
		if open == 0 {
			closedAt, outcome = last, "completed"
		}
		res, err := c.tx.ExecContext(c.ctx, `INSERT INTO engagements (client_id, ref, label, shape, title, description, closed_at, close_outcome, created_at, updated_at)
			VALUES (?, ?, 'work_order', 'fixed', 'Client tasks', ?, ?, ?, ?, ?)`, clientID, ref,
			"<p>Tasks that were on the client, not on a piece of work, in the Rails Runwell.</p>", closedAt, outcome, first, c.now)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		n, err := c.tx.ExecContext(c.ctx, `UPDATE todos SET engagement_id = ? WHERE engagement_id IS NULL AND client_id = ?`, id, clientID)
		if err != nil {
			return err
		}
		moved, _ := n.RowsAffected()
		c.out.Collected += int(moved)
	}
	return nil
}

// drafts gives each engagement of a client that isn't us, with no
// agreement, the draft one this build starts every engagement with, and its
// sections that lost theirs the newest of its engagement's.
func (c *converter) drafts() error {
	if ok, err := c.has("agreement_versions"); err != nil {
		return err
	} else if !ok {
		return nil
	}
	ids, err := c.ints(`SELECT e.id FROM engagements e JOIN clients ON clients.id = e.client_id
		WHERE NOT clients.internal AND NOT EXISTS (SELECT 1 FROM agreement_versions a WHERE a.engagement_id = e.id)`)
	if err != nil {
		return err
	}
	cadence, err := c.hasColumn("engagements", "cadence")
	if err != nil {
		return err
	}
	for _, id := range ids {
		var cad sql.NullString
		if cadence {
			if err := c.tx.QueryRowContext(c.ctx, `SELECT CASE WHEN shape = 'recurring' THEN COALESCE(cadence, 'monthly') END FROM engagements WHERE id = ?`, id).Scan(&cad); err != nil {
				return err
			}
		}
		if err := c.exec(`INSERT INTO agreement_versions (engagement_id, number, kind, cadence, amount_cents, price_delta_cents, created_at, updated_at)
			VALUES (?, 1, 'initial', ?, 0, 0, ?, ?)`, id, cad, c.now, c.now); err != nil {
			return err
		}
		c.out.Drafts++
	}
	if ok, err := c.hasColumn("scope_items", "engagement_id"); err != nil || !ok {
		return err
	}
	if err := c.exec(`UPDATE scope_items SET agreement_version_id = (SELECT max(a.id) FROM agreement_versions a WHERE a.engagement_id = scope_items.engagement_id)
		WHERE agreement_version_id IS NULL`); err != nil {
		return err
	}
	return c.exec(`DELETE FROM scope_items WHERE agreement_version_id IS NULL`)
}

// names puts the work types' names and prefixes back in Settings › Names
// (terminology.labels), and the words' keys back where they were: "work"
// was the todos' word (now "task"), "engagement" the engagements' (now
// "work").
func (c *converter) names() error {
	var raw sql.NullString
	var id int64
	err := c.tx.QueryRowContext(c.ctx, `SELECT id, terminology FROM settings ORDER BY id LIMIT 1`).Scan(&id, &raw)
	if err == sql.ErrNoRows {
		return nil
	} else if err != nil {
		return err
	}
	terms := map[string]any{}
	if raw.Valid && raw.String != "" {
		_ = json.Unmarshal([]byte(raw.String), &terms)
	}
	old := map[string]any{}
	for k, v := range terms {
		switch k {
		case "work":
			old["engagement"] = v
		case "task":
			old["work"] = v
		default:
			old[k] = v
		}
	}
	if ok, err := c.has("work_types"); err != nil {
		return err
	} else if ok {
		labels, _ := old["labels"].(map[string]any)
		if labels == nil {
			labels = map[string]any{}
		}
		if err := c.each(func(rows *sql.Rows) error {
			var key, one, other, prefix string
			var enabled bool
			if err := rows.Scan(&key, &one, &other, &prefix, &enabled); err != nil {
				return err
			}
			labels[key] = map[string]any{"one": one, "other": other, "prefix": prefix, "enabled": enabled}
			return nil
		}, `SELECT key, name_one, name_other, prefix, archived_at IS NULL FROM work_types WHERE key IN ('project', 'work_order', 'service')`); err != nil {
			return err
		}
		old["labels"] = labels
	}
	out, _ := json.Marshal(old)
	return c.exec(`UPDATE settings SET terminology = ? WHERE id = ?`, string(out), id)
}

func (c *converter) leftovers() error {
	for _, table := range railsCoreOnly {
		if err := c.exec(fmt.Sprintf(`DROP TABLE IF EXISTS %q`, table)); err != nil {
			return err
		}
	}
	// The index is rebuilt from the records on the first start.
	if err := c.exec(`DELETE FROM searchable_documents`); err != nil {
		return err
	}
	if ok, err := c.has("searchable_documents_fts"); err != nil {
		return err
	} else if ok {
		return c.exec(`DELETE FROM searchable_documents_fts`)
	}
	return nil
}

// prefix is a label's ref prefix: its work type's, else the default.
func (c *converter) prefix(key, fallback string) (string, error) {
	if ok, err := c.has("work_types"); err != nil || !ok {
		return fallback, err
	}
	var p sql.NullString
	err := c.tx.QueryRowContext(c.ctx, `SELECT prefix FROM work_types WHERE key = ?`, key).Scan(&p)
	if err == sql.ErrNoRows || (err == nil && p.String == "") {
		return fallback, nil
	}
	return p.String, err
}

// nextRef is one past the highest ref with the prefix, as this build makes
// them.
func (c *converter) nextRef(prefix string) (string, error) {
	rows, err := c.tx.QueryContext(c.ctx, `SELECT ref FROM engagements WHERE ref LIKE ?`, prefix+"-%")
	if err != nil {
		return "", err
	}
	defer rows.Close()
	last := 0
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			return "", err
		}
		n, _ := strconv.Atoi(ref[strings.LastIndex(ref, "-")+1:])
		last = max(last, n)
	}
	return fmt.Sprintf("%s-%d", prefix, last+1), rows.Err()
}

// each runs fn on each row of the query.
func (c *converter) each(fn func(*sql.Rows) error, query string, args ...any) error {
	rows, err := c.tx.QueryContext(c.ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (c *converter) ints(query string, args ...any) ([]int64, error) {
	rows, err := c.tx.QueryContext(c.ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var n int64
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
