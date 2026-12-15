package agreements

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// A template is a starting point for a document: its kind, title, words,
// look and whether it asks for a signature. Written once, used for every
// client: placeholders in its title and text are filled in when a document
// starts from it, and from then on the document is its own. Any template
// can be copied and changed; archiving keeps it off the list without
// touching what started from it.

// Template is a template.
type Template struct {
	ID                int64
	Name              string
	Kind              string
	Description       string
	Title             string
	Body              string
	StyleID           int64
	SignatureRequired bool
	CopiedFromID      int64
	ArchivedAt        string
}

// placeholderMeanings are the placeholders a title or text may hold.
var placeholderMeanings = []map[string]string{
	{"key": "client", "meaning": "the client’s name"},
	{"key": "work", "meaning": "the piece of work’s title (the client’s name on a document of the client’s own)"},
	{"key": "description", "meaning": "the piece of work’s description"},
	{"key": "sections", "meaning": "the piece of work’s scope, as a list"},
	{"key": "contact", "meaning": "the first contact who can approve"},
	{"key": "today", "meaning": "today’s date"},
	{"key": "business", "meaning": "your business’s name"},
}

// htmlPlaceholders are HTML of the work's own; in a title they're plain text.
var htmlPlaceholders = []string{"description", "sections"}

// templateStarters are the templates an install starts with, written for
// anyone running something (no one industry's words), plain enough to send
// as they are and meant to be copied and made one's own. The price is the
// document's own (amount, how often, deposit), drawn under the text, so the
// words never carry a second one.
var templateStarters = []Template{
	{
		Name: "Proposal", Kind: "proposal", SignatureRequired: true, Title: "Proposal: {{work}}",
		Description: "What you’ll do, how, when and for how much, for the client to accept.",
		Body: `<p>Prepared for {{contact}} at {{client}} on {{today}}.</p>
<h2>What you’re after</h2>
<p>In a sentence or two, the outcome {{client}} wants and why it matters now.</p>
<h2>What we’ll do</h2>
<ul><li><p>The first part of the work, and what it produces.</p></li><li><p>The second part, and what it produces.</p></li><li><p>How we’ll keep you up to date.</p></li></ul>
<h2>When</h2>
<p>We can start on [start date] and expect to finish by [end date].</p>
<h2>Next step</h2>
<p>The investment is set out below. Sign to accept this proposal and we’ll schedule the start.</p>`,
	},
	{
		Name: "Services agreement", Kind: "contract", SignatureRequired: true, Title: "Services agreement with {{client}}",
		Description: "The terms both sides agree to: scope, payment, changes, ownership, ending it.",
		Body: `<p>This agreement is between {{business}} (“we”) and {{client}} (“you”), dated {{today}}.</p>
<h2>1. The work</h2>
<p>We’ll provide the services described in the attached proposal or work order (“the work”).</p>
<h2>2. Fees and payment</h2>
<p>You’ll pay the fees set out for the work. Invoices are due within [14] days. Late amounts may be charged [1.5%] a month.</p>
<h2>3. Changes</h2>
<p>Changes to the work are agreed in writing, as a change order, before they start, with any change to fees or dates.</p>
<h2>4. Your part</h2>
<p>You’ll give us the information, access and decisions we need on time. Delays on your side may move our dates.</p>
<h2>5. Ownership</h2>
<p>Once paid in full, what we make for you under this agreement is yours. We may show it in our portfolio unless you ask us not to.</p>
<h2>6. Confidentiality</h2>
<p>Each side keeps the other’s confidential information private and uses it only for this work.</p>
<h2>7. Ending it</h2>
<p>Either side may end this agreement with [30] days’ written notice. You’ll pay for work done up to the end date.</p>
<h2>8. Liability</h2>
<p>Neither side is liable for indirect losses. Our total liability is limited to the fees paid under this agreement.</p>
<p>Signing below means you’ve read and agree to these terms.</p>`,
	},
	{
		Name: "Work order", Kind: "work_order", SignatureRequired: true, Title: "Work order: {{work}}",
		Description: "One job, spelled out: what, where, when and the cost, approved before it starts.",
		Body: `<p><strong>For:</strong> {{client}}<br><strong>Contact:</strong> {{contact}}<br><strong>Date:</strong> {{today}}</p>
<h2>The job</h2>
<p>What will be done, in plain words.</p>
{{sections}}
<h2>Where and when</h2>
<p>[Location] · [Date and time, or a window]</p>
<h2>Notes</h2>
<p>Anything they should know or have ready.</p>
<p>Sign below to approve this work order at the cost set out below.</p>`,
	},
	{
		Name: "Change order", Kind: "change_order", SignatureRequired: true, Title: "Change order: {{work}}",
		Description: "A change to work already agreed, with its effect on cost and dates.",
		Body: `<p>A change to {{work}} for {{client}}, dated {{today}}.</p>
<h2>What changes</h2>
<p>What’s being added, removed or done differently, and why.</p>
<h2>Effect on dates</h2>
<p>[None, or the new finish date.]</p>
<p>The change in cost is set out below. Everything else in the original agreement stays the same. Sign below to approve the change.</p>`,
	},
	{
		Name: "Cover letter", Kind: "letter", SignatureRequired: false, Title: "A note for {{client}}",
		Description: "A letter to read, no signature: a welcome, a summary, an update.",
		Body: `<p>{{today}}</p>
<p>Dear {{contact}},</p>
<p>Thank you for choosing {{business}}. This note sums up where things stand and what happens next.</p>
<p>[The body of the letter.]</p>
<p>If anything here isn’t right, reply and let us know.</p>
<p>Warm regards,<br>{{business}}</p>`,
	},
}

const templateColumns = `id, name, kind, COALESCE(description, ''), title, COALESCE(body, ''), COALESCE(style_id, 0), signature_required, COALESCE(copied_from_id, 0), COALESCE(archived_at, '')`

func scanTemplate(r interface{ Scan(...any) error }) (*Template, error) {
	var t Template
	err := r.Scan(&t.ID, &t.Name, &t.Kind, &t.Description, &t.Title, &t.Body, &t.StyleID, &t.SignatureRequired, &t.CopiedFromID, &t.ArchivedAt)
	return &t, err
}

// ensureTemplates makes the starters the first time anyone needs one.
func ensureTemplates(ctx context.Context, api *plugin.API) error {
	var n int
	if err := api.QueryRow(ctx, `SELECT count(*) FROM agreements_templates`).Scan(&n); err != nil || n > 0 {
		return err
	}
	return api.Tx(ctx, func(tx plugin.Querier) error {
		for _, t := range templateStarters {
			at := now()
			if _, err := tx.Exec(ctx, `INSERT INTO agreements_templates (name, kind, description, title, body, signature_required, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				t.Name, t.Kind, t.Description, t.Title, t.Body, t.SignatureRequired, at, at); err != nil {
				return err
			}
		}
		return nil
	})
}

func templateByID(ctx context.Context, api *plugin.API, id int64) (*Template, error) {
	t, err := scanTemplate(api.QueryRow(ctx, `SELECT `+templateColumns+` FROM agreements_templates WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, notFound("that template")
	}
	return t, err
}

func templateJSON(t *Template, styleName string, uses int, full bool) map[string]any {
	o := map[string]any{
		"id": t.ID, "record": fmt.Sprintf("Agreements::Template:%d", t.ID), "name": t.Name, "kind": t.Kind, "kind_label": kindLabels[t.Kind],
		"description": nullStr(t.Description), "title": t.Title, "style_id": nullID(t.StyleID), "style": nullStr(styleName),
		"signature_required": t.SignatureRequired, "archived": t.ArchivedAt != "", "archived_at": iso(t.ArchivedAt), "used_by": uses,
	}
	if full {
		o["body"] = t.Body
	}
	return o
}

// templateUses is how many documents started from each template.
func templateUses(ctx context.Context, api *plugin.API) (map[int64]int, error) {
	rows, err := api.Query(ctx, `SELECT template_id, count(*) FROM agreements_agreements WHERE template_id IS NOT NULL GROUP BY template_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

func styleNames(ctx context.Context, api *plugin.API) (map[int64]string, error) {
	list, err := allStyles(ctx, api)
	if err != nil {
		return nil, err
	}
	out := map[int64]string{}
	for _, s := range list {
		out[s.ID] = s.Name
	}
	return out, nil
}

// ---- placeholders ------------------------------------------------------------------

var placeholderPattern = regexp.MustCompile(`\{\{\s*(\w+)\s*\}\}`)

// placeholderValues are the values for a client and, maybe, one of its
// pieces of work.
func placeholderValues(ctx context.Context, api *plugin.API, client map[string]any, work map[string]any) (map[string]string, error) {
	clientID, _ := num(client["id"])
	site, err := api.Site(ctx)
	if err != nil {
		return nil, err
	}
	contacts, err := api.Records(ctx, plugin.Query{Type: "Contact", ClientID: clientID})
	if err != nil {
		return nil, err
	}
	var contact string
	for _, c := range contacts {
		if truthy(c["can_approve"]) {
			contact = str(c["name"])
			break
		}
	}
	values := map[string]string{
		"client": str(client["name"]), "work": str(client["name"]), "contact": contact, "business": site.Name,
		"today": time.Now().In(zone(ctx, api, str(client["time_zone"]))).Format("January 2, 2006"),
	}
	if work != nil {
		values["work"] = str(work["title"])
		values["description"] = descriptionHTML(api, str(work["description"]))
		workID, _ := num(work["id"])
		items, err := api.Records(ctx, plugin.Query{Type: "ScopeItem", EngagementID: workID})
		if err != nil {
			return nil, err
		}
		if len(items) > 0 {
			var b strings.Builder
			b.WriteString("<ul>")
			for _, it := range items {
				b.WriteString("<li><p>" + html.EscapeString(str(it["description"])) + "</p></li>")
			}
			b.WriteString("</ul>")
			values["sections"] = b.String()
		}
	}
	return values, nil
}

// descriptionHTML is a piece of work's description as safe HTML (plain
// text gets paragraphs), or nothing.
func descriptionHTML(api *plugin.API, text string) string {
	if strings.TrimSpace(plainText(text)) == "" {
		return ""
	}
	if !strings.Contains(text, "<") {
		var b strings.Builder
		for p := range strings.SplitSeq(strings.TrimSpace(text), "\n\n") {
			b.WriteString("<p>" + strings.ReplaceAll(html.EscapeString(strings.TrimSpace(p)), "\n", "<br>") + "</p>")
		}
		return b.String()
	}
	return api.RichText(text).HTML
}

// fill puts the values in for the placeholders: escaped in HTML, plain in a
// title. One it doesn't know stays as it is.
func fill(text string, values map[string]string, asHTML bool) string {
	return placeholderPattern.ReplaceAllStringFunc(text, func(m string) string {
		key := placeholderPattern.FindStringSubmatch(m)[1]
		value, ok := values[key]
		if !ok {
			if slices.Contains(htmlPlaceholders, key) {
				return "" // nothing to list
			}
			return m
		}
		if slices.Contains(htmlPlaceholders, key) {
			if asHTML {
				return value
			}
			return strings.Join(strings.Fields(plainText(value)), " ")
		}
		if asHTML {
			return html.EscapeString(value)
		}
		return value
	})
}

// ---- checking what's written ------------------------------------------------------

func applyTemplate(api *plugin.API, t *Template, in map[string]any) error {
	errs := fieldErrors{}
	if v, ok := in["name"]; ok {
		t.Name = str(v)
	}
	if v, ok := in["kind"]; ok {
		t.Kind = str(v)
	}
	if v, ok := in["description"]; ok {
		t.Description = str(v)
	}
	if v, ok := in["title"]; ok {
		t.Title = str(v)
	}
	if v, ok := in["body"]; ok {
		t.Body = api.RichText(fmt.Sprint(nilString(v))).HTML
	}
	if v, ok := in["style_id"]; ok {
		t.StyleID, _ = num(v)
	}
	if v, ok := in["signature_required"]; ok {
		t.SignatureRequired = truthy(v)
	}
	switch {
	case t.Name == "":
		errs.add("name", "can't be blank")
	case len([]rune(t.Name)) > 80:
		errs.add("name", "is too long (maximum is 80 characters)")
	}
	switch {
	case t.Title == "":
		errs.add("title", "can't be blank")
	case len([]rune(t.Title)) > 200:
		errs.add("title", "is too long (maximum is 200 characters)")
	}
	if len([]rune(t.Description)) > 200 {
		errs.add("description", "is too long (maximum is 200 characters)")
	}
	if _, ok := kindLabels[t.Kind]; !ok {
		errs.add("kind", "is not included in the list")
	}
	return errs.err()
}

func saveTemplate(ctx context.Context, api *plugin.API, t *Template, createdBy int64) error {
	at := now()
	if t.StyleID != 0 {
		if _, err := styleByID(ctx, api, t.StyleID); err != nil {
			return err
		}
	}
	if t.ID == 0 {
		res, err := api.Exec(ctx, `INSERT INTO agreements_templates (name, kind, description, title, body, style_id, signature_required, copied_from_id, created_by_id, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, t.Name, t.Kind, nullStr(t.Description), t.Title, t.Body, nullID(t.StyleID), t.SignatureRequired, nullID(t.CopiedFromID), nullID(createdBy), at, at)
		if err != nil {
			return err
		}
		t.ID, _ = res.LastInsertId()
		return nil
	}
	_, err := api.Exec(ctx, `UPDATE agreements_templates SET name = ?, kind = ?, description = ?, title = ?, body = ?, style_id = ?, signature_required = ?, updated_at = ? WHERE id = ?`,
		t.Name, t.Kind, nullStr(t.Description), t.Title, t.Body, nullID(t.StyleID), t.SignatureRequired, at, t.ID)
	return err
}

// ---- handlers ----------------------------------------------------------------------

var templates = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	if err := ensureTemplates(ctx, api); err != nil {
		return nil, err
	}
	archived := truthy(req.Query.Get("archived"))
	where := `archived_at IS NULL`
	if archived {
		where = `archived_at IS NOT NULL`
	}
	rows, err := api.Query(ctx, `SELECT `+templateColumns+` FROM agreements_templates WHERE `+where+` ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	var list []*Template
	for rows.Next() {
		t, err := scanTemplate(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, t)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	names, err := styleNames(ctx, api)
	if err != nil {
		return nil, err
	}
	uses, err := templateUses(ctx, api)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(list))
	for _, t := range list {
		out = append(out, templateJSON(t, names[t.StyleID], uses[t.ID], false))
	}
	var archivedCount int
	if err := api.QueryRow(ctx, `SELECT count(*) FROM agreements_templates WHERE archived_at IS NOT NULL`).Scan(&archivedCount); err != nil {
		return nil, err
	}
	summary := fmt.Sprintf("%d %s", len(out), plural(len(out), "template", "templates"))
	if archived {
		summary += " archived"
	}
	return map[string]any{"summary": summary, "templates": out, "archived_count": archivedCount, "placeholders": placeholderMeanings, "kinds": kindOptions()}, nil
})

func templateAnswer(ctx context.Context, api *plugin.API, t *Template, status int, summary string) (any, error) {
	names, err := styleNames(ctx, api)
	if err != nil {
		return nil, err
	}
	uses, err := templateUses(ctx, api)
	if err != nil {
		return nil, err
	}
	return plugin.JSON(status, map[string]any{"summary": summary, "template": templateJSON(t, names[t.StyleID], uses[t.ID], true),
		"placeholders": placeholderMeanings, "kinds": kindOptions()}), nil
}

var showTemplate = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	t, err := templateByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	return templateAnswer(ctx, api, t, http.StatusOK, fmt.Sprintf("%s: a %s template, %q.", t.Name, strings.ToLower(kindLabels[t.Kind]), t.Title))
})

var createTemplate = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	in, err := body(req, "template")
	if err != nil {
		return nil, err
	}
	t := &Template{Kind: "agreement", SignatureRequired: true}
	if err := applyTemplate(api, t, in); err != nil {
		return nil, err
	}
	if err := saveTemplate(ctx, api, t, callerID(req)); err != nil {
		return nil, err
	}
	return templateAnswer(ctx, api, t, http.StatusCreated, "Wrote the template "+t.Name+".")
})

var updateTemplate = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	t, err := templateByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	in, err := body(req, "template")
	if err != nil {
		return nil, err
	}
	if err := applyTemplate(api, t, in); err != nil {
		return nil, err
	}
	if err := saveTemplate(ctx, api, t, 0); err != nil {
		return nil, err
	}
	return templateAnswer(ctx, api, t, http.StatusOK, "Saved the template "+t.Name+". Documents already started keep their own words.")
})

var deleteTemplate = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	t, err := templateByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	uses, err := templateUses(ctx, api)
	if err != nil {
		return nil, err
	}
	if uses[t.ID] > 0 {
		return nil, refused("Documents started from it: archive it instead.")
	}
	if _, err := api.Exec(ctx, `DELETE FROM agreements_templates WHERE id = ?`, t.ID); err != nil {
		return nil, err
	}
	return map[string]any{"summary": "Deleted the template " + t.Name + "."}, nil
})

var copyTemplate = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	t, err := templateByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	in, err := body(req, "")
	if err != nil {
		return nil, err
	}
	c := *t
	c.ID, c.ArchivedAt, c.CopiedFromID = 0, "", t.ID
	c.Name = str(in["name"])
	if c.Name == "" {
		c.Name = t.Name + " copy"
	}
	if err := applyTemplate(api, &c, map[string]any{}); err != nil {
		return nil, err
	}
	if err := saveTemplate(ctx, api, &c, callerID(req)); err != nil {
		return nil, err
	}
	return templateAnswer(ctx, api, &c, http.StatusCreated, "Copied "+t.Name+" as "+c.Name+". Change it to make it yours.")
})

var archiveTemplate = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	return setTemplateArchived(ctx, api, req, true)
})

var restoreTemplate = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	return setTemplateArchived(ctx, api, req, false)
})

func setTemplateArchived(ctx context.Context, api *plugin.API, req *plugin.Request, archive bool) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	t, err := templateByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	var at any
	summary := "Restored the template " + t.Name + "."
	if archive {
		at, summary = now(), "Archived the template "+t.Name+"."
	}
	if _, err := api.Exec(ctx, `UPDATE agreements_templates SET archived_at = ?, updated_at = ? WHERE id = ?`, at, now(), t.ID); err != nil {
		return nil, err
	}
	if t, err = templateByID(ctx, api, id); err != nil {
		return nil, err
	}
	return templateAnswer(ctx, api, t, http.StatusOK, summary)
}

func callerID(req *plugin.Request) int64 {
	if req.Actor == nil {
		return 0
	}
	return req.Actor.ID
}
