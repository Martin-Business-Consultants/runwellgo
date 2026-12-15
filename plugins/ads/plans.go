package ads

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// Plan is a piece of work (an engagement; the Rails work_id) tagged as an
// ad service (kinds: PPC for now), from its Ads tab: which LuminAds accounts
// are its spend, and its fee terms. Blank terms follow the install's
// defaults; a plan sets its own rule, minimum or share to override them.
// Paused (active false), its figures stop; its months are kept.
type Plan struct {
	ID        int64
	WorkID    int64
	ClientID  int64
	Kind      string
	Accounts  []Account
	Rule      string // "" for the default
	Minimum   *int64
	Percent   *float64
	StartsOn  string
	Active    bool
	LastError string
}

var kinds = map[string]string{"ppc": "PPC"}

func (p *Plan) kindName() string { return kinds[p.Kind] }

// terms are what this work's fee is on: its own where it has them, the
// install's elsewhere.
func (p *Plan) terms(s *Settings) Terms {
	rule, minimum, pct := p.Rule, s.DefaultMin, s.DefaultPct
	if rule == "" {
		rule = s.DefaultRule
	}
	if p.Minimum != nil {
		minimum = *p.Minimum
	}
	if p.Percent != nil {
		pct = *p.Percent
	}
	return newTerms(rule, minimum, pct)
}

func (p *Plan) ownTerms() bool { return p.Rule != "" || p.Minimum != nil || p.Percent != nil }

func (p *Plan) accountNames() []string {
	out := make([]string, 0, len(p.Accounts))
	for _, a := range p.Accounts {
		out = append(out, a.Name)
	}
	return out
}

// blocker is why this work's figure can't be read, in words, or "".
func (p *Plan) blocker() string {
	if len(p.Accounts) == 0 {
		return "no LuminAds account is linked"
	}
	return ""
}

// liveIn is whether the plan counts in the month starting period.
func (p *Plan) liveIn(period time.Time) bool {
	start, ok := parseDay(p.StartsOn)
	return p.Active && (!ok || !start.After(monthEnd(period)))
}

const planColumns = `id, work_id, client_id, kind, COALESCE(luminads_accounts, '[]'), COALESCE(rule, ''), minimum_cents, percent, starts_on, active, COALESCE(last_error, '')`

func plans(ctx context.Context, api *plugin.API, where string, args ...any) ([]*Plan, error) {
	rows, err := api.Query(ctx, `SELECT `+planColumns+` FROM ads_plans WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Plan
	for rows.Next() {
		var p Plan
		var accounts string
		var minimum sql.NullInt64
		var pct sql.NullFloat64
		if err := rows.Scan(&p.ID, &p.WorkID, &p.ClientID, &p.Kind, &accounts, &p.Rule, &minimum, &pct, &p.StartsOn, &p.Active, &p.LastError); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(accounts), &p.Accounts)
		if minimum.Valid {
			p.Minimum = &minimum.Int64
		}
		if pct.Valid {
			p.Percent = &pct.Float64
		}
		if len(p.StartsOn) > 10 {
			p.StartsOn = p.StartsOn[:10]
		}
		out = append(out, &p)
	}
	return out, rows.Err()
}

func planFor(ctx context.Context, api *plugin.API, workID int64) (*Plan, error) {
	list, err := plans(ctx, api, `work_id = ?`, workID)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

func (p *Plan) save(ctx context.Context, api *plugin.API) error {
	accounts, err := json.Marshal(p.Accounts)
	if err != nil {
		return err
	}
	var minimum, pct any
	if p.Minimum != nil {
		minimum = *p.Minimum
	}
	if p.Percent != nil {
		pct = *p.Percent
	}
	at := now()
	if p.ID == 0 {
		res, err := api.Exec(ctx, `INSERT INTO ads_plans (work_id, client_id, kind, luminads_accounts, rule, minimum_cents, percent, starts_on, active, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, p.WorkID, p.ClientID, p.Kind, string(accounts), nullStr(p.Rule), minimum, pct, p.StartsOn, p.Active, at, at)
		if err != nil {
			return err
		}
		p.ID, err = res.LastInsertId()
		return err
	}
	_, err = api.Exec(ctx, `UPDATE ads_plans SET client_id = ?, kind = ?, luminads_accounts = ?, rule = ?, minimum_cents = ?, percent = ?, starts_on = ?, active = ?, updated_at = ? WHERE id = ?`,
		p.ClientID, p.Kind, string(accounts), nullStr(p.Rule), minimum, pct, p.StartsOn, p.Active, at, p.ID)
	return err
}

func (p *Plan) noteError(ctx context.Context, api *plugin.API, msg string) {
	if len(msg) > 500 {
		msg = msg[:500]
	}
	p.LastError = msg
	_, _ = api.Exec(ctx, `UPDATE ads_plans SET last_error = ?, updated_at = ? WHERE id = ?`, nullStr(msg), now(), p.ID)
}

// ---- pieces of work ------------------------------------------------------------------

// Work is the piece of work (engagement) a plan is on, as records show it.
type Work struct {
	ID         int64
	Ref, Title string
	ClientID   int64
	Client     string
	Closed     bool
	URL        string
}

func workFrom(r map[string]any) *Work {
	w := &Work{Ref: str(r["ref"]), Title: str(r["title"]), URL: str(r["url"])}
	w.ID, _ = num(r["id"])
	w.Closed = truthy(r["closed"])
	if c, ok := r["client"].(map[string]any); ok {
		w.ClientID, _ = num(c["id"])
		w.Client = str(c["display_name"])
	}
	return w
}

// ref is the work as agents name it.
func (w *Work) ref() map[string]any {
	return map[string]any{"type": "Engagement", "id": w.ID, "record": fmt.Sprintf("Engagement:%d", w.ID), "ref": w.Ref,
		"display_name": w.Ref + " " + w.Title, "title": w.Title, "url": nullStr(w.URL)}
}

func (w *Work) clientRef() map[string]any {
	return map[string]any{"type": "Client", "id": w.ClientID, "record": fmt.Sprintf("Client:%d", w.ClientID), "display_name": w.Client, "name": w.Client}
}

// findWork is the piece of work named by its ref (WO-12), id or title.
func findWork(ctx context.Context, api *plugin.API, name string) (*Work, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, notFound("that piece of work")
	}
	var q plugin.Query
	if id, err := strconv.ParseInt(name, 10, 64); err == nil {
		q = plugin.Query{Type: "Engagement", IDs: []int64{id}}
	} else {
		q = plugin.Query{Type: "Engagement", Ref: strings.ToUpper(name)}
	}
	rows, err := api.Records(ctx, q)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 && q.Ref != "" {
		// Its title, then.
		all, err := api.Records(ctx, plugin.Query{Type: "Engagement", Limit: 500})
		if err != nil {
			return nil, err
		}
		for _, r := range all {
			if strings.EqualFold(str(r["title"]), name) {
				rows = append(rows, r)
			}
		}
		if len(rows) > 1 {
			refs := make([]string, 0, len(rows))
			for _, r := range rows {
				refs = append(refs, str(r["ref"]))
			}
			return nil, refused(fmt.Sprintf("More than one piece of work is called %q: %s. Name it by its ref.", name, strings.Join(refs, ", ")))
		}
	}
	if len(rows) == 0 {
		return nil, notFound("a piece of work " + name)
	}
	return workFrom(rows[0]), nil
}

// works are the pieces of work with these ids, by id, in one read.
func works(ctx context.Context, api *plugin.API, ids []int64) (map[int64]*Work, error) {
	out := map[int64]*Work{}
	var want []int64
	for _, id := range ids {
		if !slices.Contains(want, id) {
			want = append(want, id)
		}
	}
	for len(want) > 0 {
		n := min(len(want), 500)
		rows, err := api.Records(ctx, plugin.Query{Type: "Engagement", IDs: want[:n], Limit: 500})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			w := workFrom(r)
			out[w.ID] = w
		}
		want = want[n:]
	}
	return out, nil
}

// ---- the Ads tab ----------------------------------------------------------------------

func planJSON(ctx context.Context, api *plugin.API, w *Work, p *Plan, s *Settings) (map[string]any, error) {
	out := w.ref()
	out["work"] = w.ref()
	out["client"] = w.clientRef()
	out["defaults"] = map[string]any{"terms": s.terms().String(), "rule": s.DefaultRule, "rule_label": rules[s.DefaultRule],
		"minimum_cents": s.DefaultMin, "minimum": money(s.DefaultMin), "percent": s.DefaultPct, "run_on_day": s.RunOnDay}
	out["luminads_blocker"] = nullStr(s.luminadsBlocker())
	if p == nil {
		out["summary"] = w.Title + " isn’t tagged as an ad service. tag_ppc_service tags it."
		out["tagged"] = nil
		out["statements"] = []any{}
		return out, nil
	}
	list, err := statements(ctx, api, `plan_id = ? ORDER BY period_on DESC, id DESC`, p.ID)
	if err != nil {
		return nil, err
	}
	t := today(ctx, api)
	this := monthStart(t).Format(day)
	var current *Statement
	rows := make([]map[string]any, 0, len(list))
	for _, st := range list {
		if st.PeriodOn == this {
			current = st
		}
		rows = append(rows, st.json(nil))
	}
	terms := p.terms(s)
	now := " This month isn’t read yet."
	if current != nil {
		now = fmt.Sprintf(" %s so far: %s spent through %s, a fee of %s", t.Format("January"), money(current.SpendCents), shortDate(current.ThroughOn), money(current.FeeCents))
		if current.partial() {
			now += ", heading for " + money(current.projectedFee())
		}
		now += "."
	}
	summary := fmt.Sprintf("%s is tagged %s", w.Title, p.kindName())
	if !p.Active {
		summary += " (paused)"
	}
	summary += "; its fee is " + terms.String()
	if p.ownTerms() {
		summary += " (its own terms)"
	}
	summary += "." + now
	if b := p.blocker(); b != "" {
		summary += " Still needed: " + b + "."
	}
	var pct any
	if p.Percent != nil {
		pct = *p.Percent
	}
	var minimum any
	if p.Minimum != nil {
		minimum = *p.Minimum
	}
	accounts := p.Accounts
	if accounts == nil {
		accounts = []Account{}
	}
	out["summary"] = summary
	out["tagged"] = p.Kind
	out["plan"] = map[string]any{
		"terms": terms.String(), "kind": p.Kind, "kind_name": p.kindName(), "rule": nullStr(p.Rule), "minimum_cents": minimum, "percent": pct,
		"active": p.Active, "starts_on": p.StartsOn, "last_error": nullStr(p.LastError), "own_terms": p.ownTerms(),
		"luminads_accounts": accounts, "blocker": nullStr(p.blocker()),
	}
	var cur any
	if current != nil {
		cur = current.json(nil)
	}
	out["current"] = cur
	out["statements"] = rows
	return out, nil
}

var showPlan = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	w, err := findWork(ctx, api, req.Params["work_ref"])
	if err != nil {
		return nil, err
	}
	p, err := planFor(ctx, api, w.ID)
	if err != nil {
		return nil, err
	}
	s, err := loadSettings(ctx, api)
	if err != nil {
		return nil, err
	}
	return planJSON(ctx, api, w, p, s)
})

// tagPlan tags a piece of work as an ad service, or changes its settings,
// then reads this month from LuminAds in the background.
var tagPlan = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	w, err := findWork(ctx, api, req.Params["work_ref"])
	if err != nil {
		return nil, err
	}
	in, err := body(req, "plan")
	if err != nil {
		return nil, err
	}
	s, err := loadSettings(ctx, api)
	if err != nil {
		return nil, err
	}
	p, err := planFor(ctx, api, w.ID)
	if err != nil {
		return nil, err
	}
	created := p == nil
	if created {
		p = &Plan{WorkID: w.ID, Kind: "ppc", Active: true, StartsOn: monthStart(today(ctx, api)).Format(day)}
	}
	p.ClientID = w.ClientID
	if v, ok := in["kind"]; ok {
		k := str(v)
		if _, ok := kinds[k]; !ok {
			return nil, invalid("kind", "is not included in the list")
		}
		p.Kind = k
	}
	if v, ok := in["rule"]; ok {
		r := str(v)
		if _, ok := rules[r]; r != "" && !ok {
			return nil, invalid("rule", "is not included in the list")
		}
		p.Rule = r
	}
	if v, ok := in["minimum_cents"]; ok {
		if str(v) == "" {
			p.Minimum = nil
		} else if n, ok := num(v); !ok || n < 0 {
			return nil, invalid("minimum_cents", "must be greater than or equal to 0")
		} else {
			p.Minimum = &n
		}
	}
	if v, ok := in["percent"]; ok {
		if str(v) == "" {
			p.Percent = nil
		} else if f, ok := decimal(v); !ok || f < 0 || f > 100 {
			return nil, invalid("percent", "must be between 0 and 100")
		} else {
			p.Percent = &f
		}
	}
	if v, ok := in["starts_on"]; ok && str(v) != "" {
		d, ok := parseDay(str(v))
		if !ok {
			return nil, invalid("starts_on", "isn’t a date (YYYY-MM-DD)")
		}
		p.StartsOn = monthStart(d).Format(day)
	}
	if v, ok := in["active"]; ok {
		p.Active = truthy(v)
	}
	if v, ok := in["luminads_account_ids"]; ok {
		p.Accounts = accountsFor(ctx, api, s, v, p.Accounts)
	}
	if err := p.save(ctx, api); err != nil {
		return nil, err
	}
	kind := "ads.changed"
	if created {
		kind = "ads.tagged"
	}
	terms := p.terms(s)
	if _, err := api.RecordEvent(ctx, plugin.Event{Record: fmt.Sprintf("Engagement:%d", w.ID), Kind: kind,
		Payload: map[string]any{"kind": p.Kind, "terms": terms.String(), "accounts": p.accountNames(), "active": p.Active}}); err != nil {
		return nil, err
	}
	notice := fmt.Sprintf("Saved: %s’s fee is %s.", w.Title, terms)
	if created {
		notice = fmt.Sprintf("%s is tagged %s: its fee is %s.", w.Title, p.kindName(), terms)
	}
	if !p.Active {
		notice += " It’s paused."
	}
	switch {
	case p.blocker() != "":
		notice += " Still needed: " + p.blocker() + "."
	case p.Active && s.luminadsBlocker() == "":
		period := monthStart(today(ctx, api))
		plan := p
		if err := api.Background("read "+w.Ref, func(ctx context.Context, api *plugin.API) {
			if _, err := run(ctx, api, plan, period, nil); err != nil {
				api.Log(fmt.Sprintf("%s %s: %v", w.Ref, period.Format("2006-01"), err))
			}
		}); err == nil {
			notice += " Reading this month from LuminAds now."
		}
	}
	out, err := planJSON(ctx, api, w, p, s)
	if err != nil {
		return nil, err
	}
	out["summary"] = notice
	return out, nil
})

// accountsFor is each picked account with its name, kept so the tab shows
// them without asking LuminAds.
func accountsFor(ctx context.Context, api *plugin.API, s *Settings, v any, had []Account) []Account {
	var ids []int64
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if id, ok := num(e); ok && id > 0 && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	case string:
		for part := range strings.SplitSeq(x, ",") {
			if id, ok := num(part); ok && id > 0 && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return []Account{}
	}
	known := map[int64]string{}
	for _, a := range had {
		known[a.ID] = a.Name
	}
	for _, a := range accounts(ctx, api, s).Items {
		id, _ := num(a["id"])
		known[id] = str(a["name"])
	}
	out := make([]Account, 0, len(ids))
	for _, id := range ids {
		name := known[id]
		if name == "" {
			name = fmt.Sprintf("LuminAds account %d", id)
		}
		out = append(out, Account{ID: id, Name: name})
	}
	return out
}

var untagPlan = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	w, err := findWork(ctx, api, req.Params["work_ref"])
	if err != nil {
		return nil, err
	}
	p, err := planFor(ctx, api, w.ID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, refused(w.Title + " isn’t tagged as an ad service.")
	}
	if err := removePlans(ctx, api, `work_id = ?`, w.ID); err != nil {
		return nil, err
	}
	if _, err := api.RecordEvent(ctx, plugin.Event{Record: fmt.Sprintf("Engagement:%d", w.ID), Kind: "ads.untagged", Payload: map[string]any{"kind": p.Kind}}); err != nil {
		return nil, err
	}
	return map[string]any{"summary": fmt.Sprintf("%s is no longer tagged %s. Invoices already drafted stay in Invoicing.", w.Title, p.kindName()), "tagged": nil}, nil
})

// removePlans deletes the plans matching where (on work_id or client_id)
// and their months.
func removePlans(ctx context.Context, api *plugin.API, where string, args ...any) error {
	return api.Tx(ctx, func(tx plugin.Querier) error {
		if _, err := tx.Exec(ctx, `DELETE FROM ads_statements WHERE `+where, args...); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM ads_plans WHERE `+where, args...)
		return err
	})
}

// choices are what a plan can be set to, for agents: LuminAds' ad accounts,
// with why the list is empty.
var choices = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	s, err := loadSettings(ctx, api)
	if err != nil {
		return nil, err
	}
	l := accounts(ctx, api, s)
	summary := plural(len(l.Items), "LuminAds account", "LuminAds accounts") + "."
	if l.Error != "" {
		summary = fmt.Sprintf("%s (%s).", plural(len(l.Items), "LuminAds account", "LuminAds accounts"), l.Error)
	}
	return map[string]any{"summary": summary, "luminads_accounts": l.Items, "error": nullStr(l.Error)}, nil
})

// tagged are the pieces of work tagged as ad services, for the marker on
// their tab.
var tagged = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	list, err := plans(ctx, api, `1 = 1`)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	for _, p := range list {
		label := p.kindName()
		if !p.Active {
			label += ", paused"
		}
		out[strconv.FormatInt(p.WorkID, 10)] = label
	}
	return map[string]any{"tagged": out}, nil
})
