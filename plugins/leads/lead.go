package leads

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// Lead is one lead, from first form to won or lost (leads_leads).
type Lead struct {
	ID                                                    int64
	Name, Email, Phone, Company, Website, Message, Source string
	ExternalID, ReferrerName, ReferrerEmail               string
	Details                                               map[string]any
	State                                                 string
	StageID, OwnerID, CreatedByID, ClientID               int64
	ValueCents                                            sql.NullInt64
	NextStep, NextStepOn, LostReason                      string
	ClosedAt, LastSubmittedAt, LastActivityAt             string
	CreatedAt, UpdatedAt                                  string
	Submissions                                           int
}

const leadColumns = `id, COALESCE(name, ''), COALESCE(email, ''), COALESCE(phone, ''), COALESCE(company, ''), COALESCE(website, ''),
	COALESCE(message, ''), COALESCE(source, ''), COALESCE(external_id, ''), COALESCE(referrer_name, ''), COALESCE(referrer_email, ''),
	COALESCE(details, '{}'), state, COALESCE(stage_id, 0), COALESCE(owner_id, 0), COALESCE(created_by_id, 0), COALESCE(client_id, 0),
	value_cents, COALESCE(next_step, ''), COALESCE(next_step_on, ''), COALESCE(lost_reason, ''), COALESCE(closed_at, ''),
	COALESCE(last_submitted_at, ''), COALESCE(last_activity_at, ''), created_at, updated_at, submissions_count`

func scanLead(scan func(...any) error) (*Lead, error) {
	l := &Lead{}
	var details string
	err := scan(&l.ID, &l.Name, &l.Email, &l.Phone, &l.Company, &l.Website, &l.Message, &l.Source, &l.ExternalID,
		&l.ReferrerName, &l.ReferrerEmail, &details, &l.State, &l.StageID, &l.OwnerID, &l.CreatedByID, &l.ClientID,
		&l.ValueCents, &l.NextStep, &l.NextStepOn, &l.LostReason, &l.ClosedAt, &l.LastSubmittedAt, &l.LastActivityAt,
		&l.CreatedAt, &l.UpdatedAt, &l.Submissions)
	if err != nil {
		return nil, err
	}
	l.Details = map[string]any{}
	_ = json.Unmarshal([]byte(details), &l.Details)
	if len(l.NextStepOn) > 10 {
		l.NextStepOn = l.NextStepOn[:10]
	}
	return l, nil
}

func loadLead(ctx context.Context, q plugin.Querier, id int64) (*Lead, error) {
	l, err := scanLead(q.QueryRow(ctx, `SELECT `+leadColumns+` FROM leads_leads WHERE id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, notFound("that lead")
	}
	return l, err
}

// DisplayName is what the lead is called: its person, else its company,
// else its email.
func (l *Lead) DisplayName() string {
	for _, s := range []string{l.Name, l.Company, l.Email} {
		if s != "" {
			return s
		}
	}
	return fmt.Sprintf("Lead #%d", l.ID)
}

// FirstName is the person's first name, for an email's greeting.
func (l *Lead) FirstName() string {
	if f := strings.Fields(l.Name); len(f) > 0 {
		return f[0]
	}
	return "there"
}

// lastTouch is when someone was last in touch: a logged call, email or
// meeting, a follow-up done, the form sent again; else when it came in.
func (l *Lead) lastTouch() time.Time {
	if t := parseTime(l.LastActivityAt); !t.IsZero() {
		return t
	}
	return parseTime(l.CreatedAt)
}

// Attention is what needs someone: overdue (its follow-up's date has
// passed), no_next_step (past the first stage with none), going_cold
// (nobody in touch for the settings' days), or "".
func (l *Lead) Attention(today string, firstStage int64, cold time.Time) string {
	switch {
	case l.State != "open":
		return ""
	case l.NextStepOn != "" && l.NextStepOn < today:
		return "overdue"
	case l.NextStep == "" && l.NextStepOn == "" && l.StageID != firstStage:
		return "no_next_step"
	case !cold.IsZero() && l.lastTouch().Before(cold):
		return "going_cold"
	}
	return ""
}

var attentionLabels = map[string]string{"overdue": "Overdue", "no_next_step": "No follow-up", "going_cold": "Going cold"}

// lostReasons are why a lead was lost (Lead::LOST_REASONS), in order.
var lostReasons = [][2]string{
	{"not_a_fit", "Not a fit"}, {"no_budget", "No budget"}, {"went_quiet", "Went quiet"},
	{"chose_someone_else", "Chose someone else"}, {"not_now", "Not now"}, {"spam", "Spam"},
}

func lostLabel(reason string) string {
	for _, r := range lostReasons {
		if r[0] == reason {
			return r[1]
		}
	}
	return ""
}

// ---- what a request shares ------------------------------------------------------

// world is what answering about leads needs once per request: the
// settings, the stages, the team's names and today.
type world struct {
	settings Settings
	stages   []Stage
	names    map[int64]string
	today    string
	cold     time.Time
	loc      *time.Location
}

func (w *world) stage(id int64) *Stage {
	for i := range w.stages {
		if w.stages[i].ID == id {
			return &w.stages[i]
		}
	}
	return nil
}

func (w *world) firstStage() int64 {
	if len(w.stages) == 0 {
		return 0
	}
	return w.stages[0].ID
}

func load(ctx context.Context, api *plugin.API) (*world, error) {
	if err := ensure(ctx, api); err != nil {
		return nil, err
	}
	w := &world{names: map[int64]string{}, loc: time.UTC}
	var err error
	if w.settings, err = loadSettings(ctx, api); err != nil {
		return nil, err
	}
	if w.stages, err = loadStages(ctx, api); err != nil {
		return nil, err
	}
	people, err := api.Records(ctx, plugin.Query{Type: "User"})
	if err != nil {
		return nil, err
	}
	for _, p := range people {
		id, _ := num(p["id"])
		w.names[id] = str(p["name"])
	}
	if site, err := api.Site(ctx); err == nil && site.Location != nil {
		w.loc = site.Location
	}
	w.today = time.Now().In(w.loc).Format(time.DateOnly)
	if w.settings.ColdAfterDays > 0 {
		w.cold = time.Now().AddDate(0, 0, -w.settings.ColdAfterDays)
	}
	return w, nil
}

func (w *world) person(id int64) any {
	if id == 0 {
		return nil
	}
	return map[string]any{"id": id, "name": w.names[id]}
}

// leadJSON is a lead as lists and show_lead answer it.
func (w *world) leadJSON(l *Lead) map[string]any {
	attention := l.Attention(w.today, w.firstStage(), w.cold)
	var stage any
	stageLabel := strings.ToUpper(l.State[:1]) + l.State[1:]
	if l.State == "lost" {
		stageLabel = "Lost: " + strings.ToLower(orDefault(lostLabel(l.LostReason), "no reason"))
	}
	if s := w.stage(l.StageID); s != nil {
		stage = map[string]any{"id": s.ID, "name": s.Name}
		if l.State == "open" {
			stageLabel = s.Name
		}
	}
	var value any
	var valueText any
	if l.ValueCents.Valid {
		value, valueText = l.ValueCents.Int64, strings.TrimSuffix(money(l.ValueCents.Int64), ".00")
	}
	var due any
	if l.NextStepOn != "" {
		due = l.NextStepOn
	}
	return map[string]any{
		"id": l.ID, "name": nullStr(l.Name), "display_name": l.DisplayName(), "email": nullStr(l.Email), "phone": nullStr(l.Phone),
		"company": nullStr(l.Company), "website": nullStr(l.Website), "source": nullStr(l.Source),
		"state": l.State, "stage": stage, "stage_label": stageLabel,
		"owner": w.person(l.OwnerID), "value_cents": value, "value": valueText,
		"next_step": nullStr(l.NextStep), "next_step_on": due,
		"attention": nullStr(attention), "attention_label": nullStr(attentionLabels[attention]),
		"lost_reason": nullStr(l.LostReason), "lost_reason_label": nullStr(lostLabel(l.LostReason)),
		"client_id": nullID(l.ClientID), "referrer_name": nullStr(l.ReferrerName), "referrer_email": nullStr(l.ReferrerEmail),
		"submissions_count": l.Submissions, "last_touch_at": l.lastTouch().Format(time.RFC3339),
		"closed_at": iso(l.ClosedAt), "created_at": iso(l.CreatedAt), "updated_at": iso(l.UpdatedAt),
		"url": fmt.Sprintf("/leads/%d", l.ID),
	}
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// ---- list -----------------------------------------------------------------------

func list(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	w, err := load(ctx, api)
	if err != nil {
		return nil, err
	}
	q := req.Query
	show := orDefault(q.Get("show"), "open")
	where, args := []string{"1 = 1"}, []any{}
	coldCut := w.cold.UTC().Format("2006-01-02 15:04:05")
	switch show {
	case "open", "won", "lost":
		where = append(where, "state = ?")
		args = append(args, show)
	case "due":
		where = append(where, "state = 'open' AND next_step_on IS NOT NULL AND next_step_on <= ?")
		args = append(args, w.today)
	case "attention":
		cond := "(next_step_on < ? OR (COALESCE(next_step, '') = '' AND next_step_on IS NULL AND COALESCE(stage_id, 0) != ?)"
		args = append(args, w.today, w.firstStage())
		if !w.cold.IsZero() {
			cond += " OR COALESCE(last_activity_at, created_at) < ?"
			args = append(args, coldCut)
		}
		where = append(where, "state = 'open' AND "+cond+")")
	case "all":
	default:
		return nil, badRequest("show is open, due, attention, won, lost or all.")
	}
	if o := strings.TrimSpace(q.Get("owner")); o != "" {
		switch id, err := w.resolvePerson(req, o); {
		case err != nil:
			return nil, err
		case id == 0:
			where = append(where, "owner_id IS NULL")
		default:
			where = append(where, "owner_id = ?")
			args = append(args, id)
		}
	}
	if s := q.Get("stage"); s != "" {
		id, _ := strconv.ParseInt(s, 10, 64)
		where = append(where, "stage_id = ?")
		args = append(args, id)
	}
	if s := strings.TrimSpace(q.Get("source")); s != "" {
		where = append(where, "source = ?")
		args = append(args, s)
	}
	for word := range strings.FieldsSeq(strings.ToLower(q.Get("q"))) {
		like := "%" + strings.NewReplacer("%", `\%`, "_", `\_`).Replace(word) + "%"
		where = append(where, `(LOWER(COALESCE(name, '') || ' ' || COALESCE(email, '') || ' ' || COALESCE(company, '') || ' ' || COALESCE(phone, '') || ' ' || COALESCE(website, '') || ' ' || COALESCE(source, '') || ' ' || COALESCE(message, '') || ' ' || COALESCE(next_step, '')) LIKE ? ESCAPE '\')`)
		args = append(args, like)
	}
	order := "created_at DESC, id DESC"
	if show == "due" || show == "attention" {
		order = "next_step_on IS NULL, next_step_on, created_at DESC"
	}
	found, err := leadsWhere(ctx, api, strings.Join(where, " AND ")+` ORDER BY `+order+` LIMIT 500`, args...)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, l := range found {
		out = append(out, w.leadJSON(l))
	}
	counts, err := w.counts(ctx, api, req.Actor)
	if err != nil {
		return nil, err
	}
	sources := []string{}
	err = each(ctx, api, func(scan func(...any) error) error {
		var s string
		err := scan(&s)
		sources = append(sources, s)
		return err
	}, `SELECT DISTINCT source FROM leads_leads WHERE source IS NOT NULL AND source != '' ORDER BY source`)
	if err != nil {
		return nil, err
	}
	return map[string]any{"leads": out, "counts": counts, "stages": w.stagesJSON(nil), "sources": sources, "people": w.peopleJSON(),
		"summary": fmt.Sprintf("%d %s", len(out), plural(len(out), "lead", "leads"))}, nil
}

// counts are how many leads each view of the list holds, and the
// person's own due today or late.
func (w *world) counts(ctx context.Context, api *plugin.API, me *plugin.Caller) (map[string]any, error) {
	coldCut := w.cold.UTC().Format("2006-01-02 15:04:05")
	attention := `state = 'open' AND (next_step_on < ?1 OR (COALESCE(next_step, '') = '' AND next_step_on IS NULL AND COALESCE(stage_id, 0) != ?2)`
	if !w.cold.IsZero() {
		attention += ` OR COALESCE(last_activity_at, created_at) < ?3`
	}
	attention += ")"
	var open, due, att, won, lost, mine int
	var myID int64
	if me != nil {
		myID = me.ID
	}
	err := api.QueryRow(ctx, `SELECT
		COALESCE(SUM(state = 'open'), 0),
		COALESCE(SUM(state = 'open' AND next_step_on IS NOT NULL AND next_step_on <= ?1), 0),
		COALESCE(SUM(`+attention+`), 0),
		COALESCE(SUM(state = 'won'), 0),
		COALESCE(SUM(state = 'lost'), 0),
		COALESCE(SUM(state = 'open' AND owner_id = ?4 AND next_step_on IS NOT NULL AND next_step_on <= ?1), 0)
		FROM leads_leads`, w.today, w.firstStage(), coldCut, myID).Scan(&open, &due, &att, &won, &lost, &mine)
	return map[string]any{"open": open, "due": due, "attention": att, "won": won, "lost": lost, "mine_due": mine}, err
}

func badge(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	w, err := load(ctx, api)
	if err != nil {
		return nil, err
	}
	c, err := w.counts(ctx, api, req.Actor)
	if err != nil {
		return nil, err
	}
	return map[string]any{"count": c["mine_due"]}, nil
}

func (w *world) peopleJSON() []map[string]any {
	out := []map[string]any{}
	for id, name := range w.names {
		out = append(out, map[string]any{"id": id, "name": name})
	}
	slices.SortFunc(out, func(a, b map[string]any) int { return strings.Compare(str(a["name"]), str(b["name"])) })
	return out
}

// resolvePerson is someone on the team by "me", "nobody" (0), an id or
// a name.
func (w *world) resolvePerson(req *plugin.Request, s string) (int64, error) {
	switch strings.ToLower(s) {
	case "me":
		if req.Actor == nil {
			return 0, badRequest("Nobody is signed in to be me.")
		}
		return req.Actor.ID, nil
	case "nobody", "none", "unassigned":
		return 0, nil
	}
	if id, err := strconv.ParseInt(s, 10, 64); err == nil {
		if _, ok := w.names[id]; ok {
			return id, nil
		}
		return 0, notFound("that person")
	}
	var found []int64
	for id, name := range w.names {
		if strings.EqualFold(name, s) || strings.HasPrefix(strings.ToLower(name), strings.ToLower(s)+" ") {
			found = append(found, id)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return 0, notFound("anyone called " + s)
	}
	return 0, badRequest("More than one person is called " + s + ": give their id.")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// ---- show -----------------------------------------------------------------------

func show(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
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
	return w.showJSON(ctx, api, req, l)
}

func (w *world) showJSON(ctx context.Context, api *plugin.API, req *plugin.Request, l *Lead) (map[string]any, error) {
	out := w.leadJSON(l)
	out["message"] = nullStr(l.Message)
	out["details"] = l.Details
	acts, err := w.activities(ctx, api, req, l.ID)
	if err != nil {
		return nil, err
	}
	out["activities"] = acts
	if l.ClientID != 0 {
		if c, err := api.Record(ctx, fmt.Sprintf("Client:%d", l.ClientID)); err == nil {
			out["client"] = map[string]any{"id": l.ClientID, "name": c["name"], "url": fmt.Sprintf("/clients/%d", l.ClientID)}
		}
	}
	tpls, err := loadTemplates(ctx, api)
	if err != nil {
		return nil, err
	}
	out["templates"] = templatesJSON(tpls)
	out["stages"] = w.stagesJSON(nil)
	out["people"] = w.peopleJSON()
	out["lost_reasons"] = lostReasonsJSON()
	out["can"] = map[string]any{
		"win":    req.Actor.Can(winPerm),
		"delete": req.Actor.Can(deletePerm),
	}
	return map[string]any{"lead": out, "summary": l.DisplayName() + ": " + str(out["stage_label"])}, nil
}

func lostReasonsJSON() []map[string]any {
	out := []map[string]any{}
	for _, r := range lostReasons {
		out = append(out, map[string]any{"value": r[0], "label": r[1]})
	}
	return out
}

// ---- history --------------------------------------------------------------------

var loggedKinds = map[string]string{"call": "Call", "email": "Email", "meeting": "Meeting", "note": "Note"}

type activity struct {
	ID        int64
	UserID    int64
	Kind      string
	Body      string
	Data      map[string]any
	CreatedAt string
}

func (w *world) activities(ctx context.Context, api *plugin.API, req *plugin.Request, leadID int64) ([]map[string]any, error) {
	rows, err := api.Query(ctx, `SELECT id, COALESCE(user_id, 0), kind, COALESCE(body, ''), COALESCE(data, '{}'), created_at FROM leads_activities WHERE lead_id = ? ORDER BY created_at DESC, id DESC`, leadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var a activity
		var data string
		if err := rows.Scan(&a.ID, &a.UserID, &a.Kind, &a.Body, &data, &a.CreatedAt); err != nil {
			return nil, err
		}
		a.Data = map[string]any{}
		_ = json.Unmarshal([]byte(data), &a.Data)
		_, logged := loggedKinds[a.Kind]
		sent := a.Kind == "email" && a.Data["sent"] != nil
		removable := logged && !sent && req.Actor != nil && (a.UserID == req.Actor.ID || req.Actor.Can(deletePerm))
		out = append(out, map[string]any{
			"id": a.ID, "kind": a.Kind, "logged": logged, "body": nullStr(a.Body), "data": a.Data,
			"author": w.author(a), "user": w.person(a.UserID), "summary": w.summary(a),
			"created_at": iso(a.CreatedAt), "removable": removable,
		})
	}
	return out, rows.Err()
}

func (w *world) author(a activity) string {
	if name := w.names[a.UserID]; name != "" {
		return name
	}
	switch a.Kind {
	case "earlier":
		return "Leads 2"
	case "created", "submitted", "reopened":
		return "The website"
	}
	return "Someone"
}

// summary is what happened, in words without its author ("moved it to
// Call held"), as the Rails plugin says it, so its history reads the same.
func (w *world) summary(a activity) string {
	d := a.Data
	switch a.Kind {
	case "created":
		if s := str(d["source"]); s != "" {
			return "added it, from " + s
		}
		return "added it"
	case "submitted":
		if s := str(d["source"]); s != "" {
			return "sent the form again (" + s + ")"
		}
		return "sent the form again"
	case "owner", "stage", "next_step":
		return w.changeSummary(a)
	case "step_done":
		return "did: " + str(d["step"])
	case "step_added":
		return "planned: " + str(d["step"])
	case "value":
		if c, ok := num(d["cents"]); ok {
			return "valued it at " + strings.TrimSuffix(money(c), ".00")
		}
		return "cleared its value"
	case "won":
		if c := str(d["client"]); c != "" {
			return "won it as " + c
		}
		return "won it"
	case "lost":
		return "lost it: " + orDefault(lostLabel(str(d["reason"])), "no reason")
	case "reopened":
		return "reopened it"
	case "plan":
		return "laid out the " + str(d["stage"]) + " plan"
	case "file":
		return "added " + str(d["name"])
	case "email":
		if d["sent"] != nil {
			to := []string{}
			if list, ok := d["to"].([]any); ok {
				for _, t := range list {
					to = append(to, str(t))
				}
			}
			return "emailed " + strings.Join(to, ", ") + ": “" + str(d["subject"]) + "”"
		}
		return "logged an email"
	case "earlier":
		if s := str(d["summary"]); s != "" {
			return strings.ToLower(s[:1]) + s[1:]
		}
		return "did something before"
	}
	if label, ok := loggedKinds[a.Kind]; ok {
		return "logged a " + strings.ToLower(label)
	}
	return strings.ReplaceAll(a.Kind, "_", " ")
}

// changeSummary says a change of owner, stage or follow-up.
func (w *world) changeSummary(a activity) string {
	d := a.Data
	switch a.Kind {
	case "owner":
		to, _ := num(d["to"])
		switch {
		case d["to"] == nil:
			return "left it unassigned"
		case to == a.UserID:
			return "took it"
		}
		return "gave it to " + orDefault(w.names[to], "someone")
	case "stage":
		to, _ := num(d["to"])
		if s := w.stage(to); s != nil {
			return "moved it to " + s.Name
		}
		return "moved it to a stage since removed"
	}
	step, on := str(d["step"]), str(d["on"])
	if step == "" && on == "" {
		return "cleared the follow-up"
	}
	text := "set the follow-up: " + orDefault(step, "something")
	if on != "" {
		text += " by " + shortDate(on)
	}
	return text
}

// day is a stored timestamp's day where the install is ("Dec 14").
func (w *world) day(ts string) string {
	if t := parseTime(ts); !t.IsZero() {
		return t.In(w.loc).Format("Jan 2")
	}
	return shortDate(ts)
}

func shortDate(s string) string {
	if t, err := time.Parse(time.DateOnly, s[:min(len(s), 10)]); err == nil {
		return t.Format("Jan 2")
	}
	return s
}

// log records a line of a lead's history.
func logLine(ctx context.Context, q plugin.Querier, leadID, userID int64, kind, body string, data map[string]any) error {
	if data == nil {
		data = map[string]any{}
	}
	b, _ := json.Marshal(data)
	_, err := q.Exec(ctx, `INSERT INTO leads_activities (lead_id, user_id, kind, body, data, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		leadID, nullID(userID), kind, nullStr(body), string(b), now())
	return err
}

func actorID(req *plugin.Request) int64 {
	if req.Actor == nil {
		return 0
	}
	return req.Actor.ID
}
