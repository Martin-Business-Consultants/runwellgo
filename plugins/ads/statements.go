package ads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// Statement is one month's figure for one ad service: the spend LuminAds
// reports (up to through_on), the fee terms used (copied, so a later change
// to them doesn't rewrite a settled month), the fee it comes to and why.
//
// States: running while the month is open or still settling (read nightly
// and on request, so the cost is always current); final once its run day
// has come; then invoiced (drafted in Invoicing) or skipped (not billed;
// restore puts it back). A month that becomes final is recorded as
// ads.month_final on its engagement, which Invoicing hears and drafts; its
// invoicing.drafted marks the month invoiced here. Each move is a verb that
// refuses what the state doesn't allow, with the predicate pages and tools
// ask first.
type Statement struct {
	ID          int64
	PlanID      int64
	WorkID      int64
	ClientID    int64
	PeriodOn    string
	ThroughOn   string
	State       string
	SpendCents  int64
	Detail      []SpendLine
	Rule        string
	Minimum     int64
	Percent     float64
	FeeCents    int64
	Basis       string
	RefreshedAt string
	RequestedAt string
	InvoiceID   int64
	InvoicedAt  string
	SkippedAt   string
	SkipReason  string
	LastError   string
}

var states = []string{"running", "final", "invoiced", "skipped"}

var stateLabels = map[string]string{"running": "So far", "final": "Final", "invoiced": "Drafted", "skipped": "Skipped"}

// draftWait is how long a month asked of Invoicing reads as being drafted;
// after that, Invoicing didn't answer (it's off) and it may be asked again.
const draftWait = 10 * time.Minute

const statementColumns = `id, plan_id, work_id, client_id, period_on, through_on, state, spend_cents, COALESCE(spend_detail, '[]'), rule, minimum_cents, percent,
	fee_cents, basis, refreshed_at, COALESCE(invoice_requested_at, ''), COALESCE(invoice_id, 0), COALESCE(invoiced_at, ''), COALESCE(skipped_at, ''),
	COALESCE(skip_reason, ''), COALESCE(last_error, '')`

func statements(ctx context.Context, api *plugin.API, where string, args ...any) ([]*Statement, error) {
	rows, err := api.Query(ctx, `SELECT `+statementColumns+` FROM ads_statements WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Statement
	for rows.Next() {
		var st Statement
		var detail string
		if err := rows.Scan(&st.ID, &st.PlanID, &st.WorkID, &st.ClientID, &st.PeriodOn, &st.ThroughOn, &st.State, &st.SpendCents, &detail, &st.Rule,
			&st.Minimum, &st.Percent, &st.FeeCents, &st.Basis, &st.RefreshedAt, &st.RequestedAt, &st.InvoiceID, &st.InvoicedAt, &st.SkippedAt,
			&st.SkipReason, &st.LastError); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(detail), &st.Detail)
		st.PeriodOn, st.ThroughOn = st.PeriodOn[:min(10, len(st.PeriodOn))], st.ThroughOn[:min(10, len(st.ThroughOn))]
		out = append(out, &st)
	}
	return out, rows.Err()
}

func statementByID(ctx context.Context, api *plugin.API, id int64) (*Statement, error) {
	list, err := statements(ctx, api, `id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, notFound("that month")
	}
	return list[0], nil
}

func (st *Statement) period() time.Time { t, _ := parseDay(st.PeriodOn); return t }
func (st *Statement) through() time.Time {
	t, _ := parseDay(st.ThroughOn)
	return t
}
func (st *Statement) terms() Terms { return newTerms(st.Rule, st.Minimum, st.Percent) }
func (st *Statement) periodName() string {
	return st.period().Format("January 2006")
}

// drafting is whether it's been asked of Invoicing and not answered yet.
func (st *Statement) drafting() bool {
	at, ok := parseTime(st.RequestedAt)
	return st.State == "final" && ok && time.Since(at) < draftWait
}

// unanswered is a month asked of Invoicing that never came back.
func (st *Statement) unanswered() bool {
	_, ok := parseTime(st.RequestedAt)
	return st.State == "final" && ok && !st.drafting()
}

func (st *Statement) refreshable() bool {
	return st.State == "running" || (st.State == "final" && !st.drafting())
}
func (st *Statement) invoiceable() bool {
	return st.State == "final" && !st.drafting() && st.FeeCents > 0
}
func (st *Statement) skippable() bool {
	return st.State == "running" || st.State == "invoiced" || (st.State == "final" && !st.drafting())
}
func (st *Statement) restorable() bool { return st.State == "skipped" }

// How many days of the month the spend covers, and what the month comes to
// at that pace.
func (st *Statement) daysCounted() int { return int(st.through().Sub(st.period()).Hours()/24) + 1 }
func (st *Statement) daysInMonth() int { return monthEnd(st.period()).Day() }
func (st *Statement) partial() bool {
	return st.State == "running" && st.daysCounted() < st.daysInMonth()
}

func (st *Statement) projectedSpend() int64 {
	if !st.partial() {
		return st.SpendCents
	}
	return int64(math.Round(float64(st.SpendCents) / float64(st.daysCounted()) * float64(st.daysInMonth())))
}

func (st *Statement) projectedFee() int64 {
	if !st.partial() {
		return st.FeeCents
	}
	fee, _ := st.terms().FeeFor(st.projectedSpend())
	return fee
}

func (st *Statement) explanation() string {
	return st.terms().explanation(st.SpendCents, st.FeeCents, st.Basis)
}

// payload is what its events carry (the Rails event_payload, and what
// Invoicing drafts from).
func (st *Statement) payload() map[string]any {
	return map[string]any{
		"statement_id": st.ID, "period": st.PeriodOn, "month": st.period().Format("2006-01"), "period_name": st.periodName(),
		"spend_cents": st.SpendCents, "spend": money(st.SpendCents), "fee_cents": st.FeeCents, "fee": money(st.FeeCents),
		"basis": st.Basis, "terms": st.terms().String(), "why": st.explanation(), "final": st.State == "final",
	}
}

// refusal is why a verb can't be done to it.
func (st *Statement) refusal(title, verb string) error {
	p := st.periodName() + " for " + title
	switch {
	case st.State == "running":
		return refused(p + " is still open: it’s final on its run day.")
	case st.State == "invoiced":
		return refused(p + " is already drafted in Invoicing.")
	case st.State == "skipped":
		return refused(p + " is skipped.")
	case st.drafting():
		return refused(p + " is being drafted in Invoicing now.")
	case st.FeeCents == 0:
		return refused(p + " comes to nothing, so there’s nothing to invoice.")
	}
	return refused(p + " can’t be " + verb + ".")
}

func shortDate(ymd string) string {
	t, ok := parseDay(ymd)
	if !ok {
		return ymd
	}
	return t.Format("Jan 2")
}

// json is the statement as the Rails _statement partial had it, with what
// the screens ask (its state's word, what can be done to it), and its work
// and client when a list names them.
func (st *Statement) json(w *Work) map[string]any {
	detail := st.Detail
	if detail == nil {
		detail = []SpendLine{}
	}
	label := stateLabels[st.State]
	if st.drafting() {
		label = "Drafting…"
	}
	errText := st.LastError
	if errText == "" && st.unanswered() {
		errText = "Invoicing didn’t draft it: is the Invoicing plugin on? Draft it again once it is."
	}
	o := map[string]any{
		"id": st.ID, "state": st.State, "state_label": label, "spend_cents": st.SpendCents, "fee_cents": st.FeeCents, "basis": st.Basis,
		"basis_name": bases[st.Basis], "rule": st.Rule, "minimum_cents": st.Minimum, "period": st.period().Format("2006-01"),
		"period_on": st.PeriodOn, "period_name": st.periodName(), "through_on": st.ThroughOn, "percent": st.Percent,
		"spend": money(st.SpendCents), "fee": money(st.FeeCents), "terms": st.terms().String(), "why": st.explanation(),
		"refreshed_at": iso(st.RefreshedAt), "spend_by_account": detail, "drafting": st.drafting(),
		"skip_reason": nullStr(st.SkipReason), "error": nullStr(errText),
		"partial": st.partial(), "days_counted": st.daysCounted(), "days_in_month": st.daysInMonth(),
		"refreshable": st.refreshable(), "invoiceable": st.invoiceable(), "skippable": st.skippable(), "restorable": st.restorable(),
		"work_id": st.WorkID,
	}
	if st.partial() {
		o["heading_for_spend_cents"] = st.projectedSpend()
		o["heading_for_fee_cents"] = st.projectedFee()
		o["heading_for_fee"] = money(st.projectedFee())
		o["heading_for_spend"] = money(st.projectedSpend())
	}
	var inv any
	if st.InvoiceID != 0 {
		inv = map[string]any{"id": st.InvoiceID, "path": fmt.Sprintf("/invoices/%d", st.InvoiceID), "drafted_at": iso(st.InvoicedAt)}
	}
	o["invoice"] = inv
	if w != nil {
		o["work"], o["client"] = w.ref(), w.clientRef()
	}
	return o
}

// ---- reading a month ---------------------------------------------------------------

// run reads a month (again) for a plan: spend from LuminAds up to today (or
// the month's end), the fee from the plan's terms. A month that's final is
// recorded as ads.month_final, which Invoicing drafts. LuminAds failing is
// kept on the plan, and cleared the next time it answers.
func run(ctx context.Context, api *plugin.API, p *Plan, period time.Time, s *Settings) (*Statement, error) {
	if s == nil {
		var err error
		if s, err = loadSettings(ctx, api); err != nil {
			return nil, err
		}
	}
	st, err := refreshMonth(ctx, api, p, period, s)
	if errors.As(err, new(*luminadsError)) {
		p.noteError(ctx, api, err.Error())
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	if p.LastError != "" {
		p.noteError(ctx, api, "")
	}
	return st, nil
}

func refreshMonth(ctx context.Context, api *plugin.API, p *Plan, period time.Time, s *Settings) (*Statement, error) {
	period = monthStart(period)
	found, err := statements(ctx, api, `plan_id = ? AND period_on = ?`, p.ID, period.Format(day))
	if err != nil {
		return nil, err
	}
	if len(found) > 0 && !found[0].refreshable() {
		return nil, refused(fmt.Sprintf("%s is %s: it’s settled.", found[0].periodName(), found[0].State))
	}
	if b := s.luminadsBlocker(); b != "" {
		return nil, &luminadsError{b}
	}
	if b := p.blocker(); b != "" {
		return nil, &luminadsError{"No LuminAds account is linked"}
	}
	l, err := newLuminads(api, s)
	if err != nil {
		return nil, err
	}
	t := today(ctx, api)
	through := monthEnd(period)
	if t.Before(through) {
		through = t
	}
	spend, detail, err := l.spend(ctx, p.Accounts, period, through)
	if err != nil {
		return nil, err
	}
	terms := p.terms(s)
	fee, basis := terms.FeeFor(spend)
	final := s.final(period, t)
	state := "running"
	var requested any
	if final {
		state = "final"
		if fee > 0 {
			requested = now()
		}
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		return nil, err
	}
	at := now()
	if _, err := api.Exec(ctx, `INSERT INTO ads_statements (plan_id, work_id, client_id, period_on, through_on, state, spend_cents, spend_detail, rule, minimum_cents, percent,
			fee_cents, basis, refreshed_at, invoice_requested_at, last_error, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, ?, ?)
		ON CONFLICT (plan_id, period_on) DO UPDATE SET work_id = excluded.work_id, client_id = excluded.client_id, through_on = excluded.through_on, state = excluded.state,
			spend_cents = excluded.spend_cents, spend_detail = excluded.spend_detail, rule = excluded.rule, minimum_cents = excluded.minimum_cents, percent = excluded.percent,
			fee_cents = excluded.fee_cents, basis = excluded.basis, refreshed_at = excluded.refreshed_at, invoice_requested_at = excluded.invoice_requested_at,
			last_error = NULL, updated_at = excluded.updated_at`,
		p.ID, p.WorkID, p.ClientID, period.Format(day), through.Format(day), state, spend, string(raw), terms.Rule, terms.MinimumCents, terms.Percent,
		fee, basis, at, requested, at, at); err != nil {
		return nil, err
	}
	found, err = statements(ctx, api, `plan_id = ? AND period_on = ?`, p.ID, period.Format(day))
	if err != nil || len(found) == 0 {
		return nil, err
	}
	st := found[0]
	if final {
		if _, err := api.RecordEvent(ctx, plugin.Event{Record: fmt.Sprintf("Engagement:%d", p.WorkID), Kind: "ads.month_final", Payload: st.payload()}); err != nil {
			return nil, err
		}
	}
	return st, nil
}

// nightly reads every active ad service's figure for this month so far, so
// the cost on its Ads tab and the Ads page is never more than a day old.
// Last month is read again too until it's final: ad platforms settle a
// month's spend for a few days after it ends, so it becomes final on the
// run day, and then is drafted in Invoicing. A service LuminAds can't
// answer for keeps its error and is tried again the next night.
func nightly(ctx context.Context, api *plugin.API) error {
	s, err := loadSettings(ctx, api)
	if err != nil {
		return err
	}
	if s.luminadsBlocker() != "" {
		return nil
	}
	current := monthStart(today(ctx, api))
	previous := current.AddDate(0, -1, 0)
	for _, period := range []time.Time{previous, current} {
		// Last month once it's no longer running, and any month drafted or
		// skipped, is settled: not read again.
		settledStates := `'invoiced', 'skipped'`
		if period.Equal(previous) {
			settledStates = `'final', 'invoiced', 'skipped'`
		}
		list, err := livePlans(ctx, api, period, settledStates)
		if err != nil {
			return err
		}
		for _, p := range list {
			if _, err := run(ctx, api, p, period, s); err != nil {
				api.Log(fmt.Sprintf("work %d %s: %v", p.WorkID, period.Format("2006-01"), err))
			}
		}
	}
	return nil
}

// livePlans are the plans counted in period, but not those whose month
// there is in one of settled (a quoted SQL list).
func livePlans(ctx context.Context, api *plugin.API, period time.Time, settled string) ([]*Plan, error) {
	list, err := plans(ctx, api, `active = 1 AND starts_on <= ? AND id NOT IN (SELECT plan_id FROM ads_statements WHERE period_on = ? AND state IN (`+settled+`)) ORDER BY id`,
		monthEnd(period).Format(day), period.Format(day))
	if err != nil {
		return nil, err
	}
	out := list[:0]
	for _, p := range list {
		if p.liveIn(period) {
			out = append(out, p)
		}
	}
	return out, nil
}

// ---- routes ------------------------------------------------------------------------

func workTerm(ctx context.Context, api *plugin.API, n int) string {
	word := "service"
	if site, err := api.Site(ctx); err == nil {
		if t := site.Terms["engagement"]; t != nil {
			if n == 1 && t["one"] != "" {
				word = strings.ToLower(t["one"])
			} else if n != 1 && t["other"] != "" {
				return fmt.Sprintf("%d %s", n, strings.ToLower(t["other"]))
			}
		}
	}
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// refresh reads a month's figures again from LuminAds now, in the
// background: every active ad service, or one piece of work's. Months
// already drafted or skipped are left alone.
var refresh = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	in, err := body(req, "")
	if err != nil {
		return nil, err
	}
	t := today(ctx, api)
	period := monthStart(t)
	if v := str(in["period"]); v != "" {
		if len(v) == 7 {
			v += "-01"
		}
		d, ok := parseDay(v)
		if !ok {
			return nil, invalid("period", "isn’t a date (YYYY-MM-DD)")
		}
		period = monthStart(d)
	}
	s, err := loadSettings(ctx, api)
	if err != nil {
		return nil, err
	}
	if b := s.luminadsBlocker(); b != "" {
		return nil, refused(b + ".")
	}
	list, err := livePlans(ctx, api, period, `'invoiced', 'skipped'`)
	if err != nil {
		return nil, err
	}
	if v := str(in["work_id"]); v != "" {
		w, err := findWork(ctx, api, v)
		if err != nil {
			return nil, err
		}
		list = slices.DeleteFunc(list, func(p *Plan) bool { return p.WorkID != w.ID })
	}
	if len(list) == 0 {
		return nil, refused(fmt.Sprintf("Nothing to read for %s: no active ad service that isn’t settled.", period.Format("January 2006")))
	}
	if err := api.Background("refresh", func(ctx context.Context, api *plugin.API) {
		for _, p := range list {
			if _, err := run(ctx, api, p, period, s); err != nil {
				api.Log(fmt.Sprintf("work %d %s: %v", p.WorkID, period.Format("2006-01"), err))
			}
		}
	}); err != nil {
		return nil, refused(err.Error())
	}
	return map[string]any{"summary": fmt.Sprintf("Reading %s from LuminAds for %s. Refresh the page in a moment.", period.Format("January 2006"), workTerm(ctx, api, len(list))),
		"period": period.Format("2006-01"), "count": len(list)}, nil
})

// listStatements is every ad service's figure for a month (this month by
// default, so the cost is current), filtered by month and state, with what
// couldn't be read and why.
var listStatements = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	t := today(ctx, api)
	var period *time.Time
	switch v := req.Query.Get("period"); v {
	case "all":
	default:
		p := monthStart(t)
		if d, ok := parseDay(v + "-01"); ok && len(v) == 7 {
			p = d
		}
		period = &p
	}
	state := req.Query.Get("state")
	if !slices.Contains(states, state) {
		state = ""
	}
	where, args := []string{"1 = 1"}, []any{}
	if period != nil {
		where, args = append(where, "period_on = ?"), append(args, period.Format(day))
	}
	if state != "" {
		where, args = append(where, "state = ?"), append(args, state)
	}
	list, err := statements(ctx, api, strings.Join(where, " AND ")+` ORDER BY period_on DESC, id DESC`, args...)
	if err != nil {
		return nil, err
	}
	all, err := plans(ctx, api, `1 = 1 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(list)+len(all))
	for _, st := range list {
		ids = append(ids, st.WorkID)
	}
	for _, p := range all {
		ids = append(ids, p.WorkID)
	}
	named, err := works(ctx, api, ids)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, len(list))
	var fees, spends, heading int64
	var counted int
	partial := false
	for _, st := range list {
		w := named[st.WorkID]
		if w == nil {
			continue // its work is gone
		}
		rows = append(rows, st.json(w))
		if st.State == "skipped" {
			continue
		}
		counted++
		fees += st.FeeCents
		spends += st.SpendCents
		heading += st.projectedFee()
		partial = partial || st.partial()
	}
	// Not read yet: live in the month, no figure for it.
	var unread []map[string]any
	if period != nil {
		have := map[int64]bool{}
		got, err := statements(ctx, api, `period_on = ?`, period.Format(day))
		if err != nil {
			return nil, err
		}
		for _, st := range got {
			have[st.PlanID] = true
		}
		for _, p := range all {
			if w := named[p.WorkID]; w != nil && p.liveIn(*period) && !have[p.ID] {
				unread = append(unread, w.ref())
			}
		}
	}
	troubled := []map[string]any{}
	for _, p := range all {
		if w := named[p.WorkID]; w != nil && p.Active && p.LastError != "" {
			troubled = append(troubled, map[string]any{"work": w.ref(), "error": p.LastError})
		}
	}
	name := "Every month"
	if period != nil {
		name = period.Format("January 2006")
	}
	summary := fmt.Sprintf("%s: %s, %s in fees on %s of ad spend", name, plural(len(rows), "figure", "figures"), money(fees), money(spends))
	if partial {
		summary += ", heading for " + money(heading) + " at this pace"
	}
	summary += "."
	if len(unread) > 0 {
		titles := make([]string, 0, len(unread))
		for _, u := range unread {
			titles = append(titles, str(u["title"]))
		}
		summary += " Not read yet: " + strings.Join(titles, ", ") + "."
	}
	if len(troubled) > 0 {
		summary += fmt.Sprintf(" Couldn’t be read: %d.", len(troubled))
	}
	// The months there are figures for, newest first, with this one.
	months := []string{monthStart(t).Format("2006-01")}
	mrows, err := api.Query(ctx, `SELECT DISTINCT substr(period_on, 1, 7) FROM ads_statements ORDER BY 1 DESC`)
	if err != nil {
		return nil, err
	}
	defer mrows.Close()
	for mrows.Next() {
		var m string
		if err := mrows.Scan(&m); err != nil {
			return nil, err
		}
		if !slices.Contains(months, m) {
			months = append(months, m)
		}
	}
	if err := mrows.Err(); err != nil {
		return nil, err
	}
	slices.Sort(months)
	slices.Reverse(months)
	s, err := loadSettings(ctx, api)
	if err != nil {
		return nil, err
	}
	var periodOut any
	if period != nil {
		periodOut = period.Format("2006-01")
	}
	if unread == nil {
		unread = []map[string]any{}
	}
	out := map[string]any{
		"summary": summary, "period": periodOut, "state": nullStr(state), "months": months,
		"statements": rows, "not_read_yet": unread, "not_read": troubled,
		"luminads_blocker": nullStr(s.luminadsBlocker()), "terms": s.terms().String(), "run_on_day": s.RunOnDay,
		"partial": partial,
	}
	// The totals are the owners' (the Rails Fee header's tooltip).
	if req.Actor != nil && req.Actor.Role == "owner" {
		out["total_fee_cents"], out["total_fee"] = fees, money(fees)
		out["total_spend_cents"], out["total_spend"] = spends, money(spends)
		out["counted"], out["skipped_left_out"] = counted, counted < len(rows)
		if partial {
			out["heading_for_fee_cents"], out["heading_for_fee"] = heading, money(heading)
		}
	}
	return out, nil
})

// statementFor is the route's month and its work.
func statementFor(ctx context.Context, api *plugin.API, req *plugin.Request) (*Statement, *Work, error) {
	id, ok := num(req.Params["statement_id"])
	if !ok || id <= 0 {
		return nil, nil, notFound("that month")
	}
	st, err := statementByID(ctx, api, id)
	if err != nil {
		return nil, nil, err
	}
	named, err := works(ctx, api, []int64{st.WorkID})
	if err != nil {
		return nil, nil, err
	}
	w := named[st.WorkID]
	if w == nil {
		w = &Work{ID: st.WorkID, Title: fmt.Sprintf("work %d", st.WorkID), ClientID: st.ClientID}
	}
	return st, w, nil
}

// ask records that a final month is asked of Invoicing (kind: why) and
// marks it drafting until Invoicing answers.
func ask(ctx context.Context, api *plugin.API, st *Statement, kind string) error {
	if _, err := api.Exec(ctx, `UPDATE ads_statements SET invoice_requested_at = ?, last_error = NULL, updated_at = ? WHERE id = ?`, now(), now(), st.ID); err != nil {
		return err
	}
	_, err := api.RecordEvent(ctx, plugin.Event{Record: fmt.Sprintf("Engagement:%d", st.WorkID), Kind: kind, Payload: st.payload()})
	return err
}

// draftInvoice asks Invoicing for a final month's draft now.
var draftInvoice = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	st, w, err := statementFor(ctx, api, req)
	if err != nil {
		return nil, err
	}
	if !st.invoiceable() {
		return nil, st.refusal(w.Title, "drafted")
	}
	if err := ask(ctx, api, st, "ads.invoice_requested"); err != nil {
		return nil, err
	}
	if st, err = statementByID(ctx, api, st.ID); err != nil {
		return nil, err
	}
	return map[string]any{"summary": fmt.Sprintf("Drafting the %s invoice for %s (%s) in Invoicing. It waits there for someone to review and send it.", st.periodName(), w.Title, money(st.FeeCents)),
		"statement": st.json(w)}, nil
})

// skip doesn't bill a month: a running one isn't drafted when it becomes
// final, and a drafted one's draft is discarded in Invoicing (ads.skipped).
var skip = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	st, w, err := statementFor(ctx, api, req)
	if err != nil {
		return nil, err
	}
	if !st.skippable() {
		if st.State == "skipped" {
			return nil, refused(st.periodName() + " for " + w.Title + " is already skipped.")
		}
		return nil, st.refusal(w.Title, "skipped")
	}
	in, err := body(req, "")
	if err != nil {
		return nil, err
	}
	reason := str(in["reason"])
	if len(reason) > 255 {
		reason = reason[:255]
	}
	by := any(nil)
	if req.Actor != nil {
		by = req.Actor.ID
	}
	if _, err := api.Exec(ctx, `UPDATE ads_statements SET state = 'skipped', skipped_at = ?, skipped_by_id = ?, skip_reason = ?, invoice_requested_at = NULL, updated_at = ? WHERE id = ?`,
		now(), by, nullStr(reason), now(), st.ID); err != nil {
		return nil, err
	}
	payload := st.payload()
	payload["reason"] = nullStr(reason)
	payload["invoice_id"] = nullID(st.InvoiceID)
	if _, err := api.RecordEvent(ctx, plugin.Event{Record: fmt.Sprintf("Engagement:%d", st.WorkID), Kind: "ads.skipped", Payload: payload}); err != nil {
		return nil, err
	}
	if st, err = statementByID(ctx, api, st.ID); err != nil {
		return nil, err
	}
	return map[string]any{"summary": fmt.Sprintf("%s for %s won’t be billed.", st.periodName(), w.Title), "statement": st.json(w)}, nil
})

// restore puts a skipped month back: final (and asked of Invoicing again)
// once its run day has come, else running.
var restore = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	st, w, err := statementFor(ctx, api, req)
	if err != nil {
		return nil, err
	}
	if !st.restorable() {
		return nil, refused(st.periodName() + " for " + w.Title + " isn’t skipped.")
	}
	s, err := loadSettings(ctx, api)
	if err != nil {
		return nil, err
	}
	state := "running"
	if s.final(st.period(), today(ctx, api)) {
		state = "final"
	}
	if _, err := api.Exec(ctx, `UPDATE ads_statements SET state = ?, skipped_at = NULL, skipped_by_id = NULL, skip_reason = NULL, invoice_id = NULL, invoiced_at = NULL, updated_at = ? WHERE id = ?`,
		state, now(), st.ID); err != nil {
		return nil, err
	}
	st.State, st.InvoiceID = state, 0
	notice := fmt.Sprintf("%s for %s is back; it’s drafted in Invoicing when it’s final.", st.periodName(), w.Title)
	if state == "final" && st.FeeCents > 0 {
		if err := ask(ctx, api, st, "ads.restored"); err != nil {
			return nil, err
		}
		notice = fmt.Sprintf("%s for %s is back, and drafted in Invoicing again.", st.periodName(), w.Title)
	} else if _, err := api.RecordEvent(ctx, plugin.Event{Record: fmt.Sprintf("Engagement:%d", st.WorkID), Kind: "ads.restored", Payload: st.payload()}); err != nil {
		return nil, err
	}
	if st, err = statementByID(ctx, api, st.ID); err != nil {
		return nil, err
	}
	return map[string]any{"summary": notice, "statement": st.json(w)}, nil
})

// ---- what it hears ---------------------------------------------------------------------

// onEvent hears Invoicing's answer to a month asked of it (drafted, or why
// not), and clears what it kept on work or a client that's gone.
func onEvent(ctx context.Context, api *plugin.API, kind string, data json.RawMessage) error {
	var ev struct {
		SubjectType string         `json:"subject_type"`
		SubjectID   int64          `json:"subject_id"`
		Payload     map[string]any `json:"payload"`
	}
	if err := json.Unmarshal(data, &ev); err != nil {
		return err
	}
	switch kind {
	case "invoicing.drafted", "invoicing.not_drafted":
		if str(ev.Payload["kind"]) != "ads" {
			return nil
		}
		id, ok := num(ev.Payload["statement_id"])
		if !ok {
			return nil
		}
		if kind == "invoicing.not_drafted" {
			_, err := api.Exec(ctx, `UPDATE ads_statements SET invoice_requested_at = NULL, last_error = ?, updated_at = ? WHERE id = ? AND state = 'final'`,
				"Invoicing didn’t draft it: "+str(ev.Payload["reason"]), now(), id)
			return err
		}
		invoice, _ := num(ev.Payload["invoice_id"])
		_, err := api.Exec(ctx, `UPDATE ads_statements SET state = 'invoiced', invoice_id = ?, invoiced_at = ?, invoice_requested_at = NULL, last_error = NULL, updated_at = ?
			WHERE id = ? AND state IN ('final', 'invoiced')`, nullID(invoice), now(), now(), id)
		return err
	case "invoicing.discarded":
		// Its draft discarded in Invoicing: the month isn't billed.
		if str(ev.Payload["kind"]) != "ads" {
			return nil
		}
		invoice, ok := num(ev.Payload["invoice_id"])
		if !ok {
			return nil
		}
		_, err := api.Exec(ctx, `UPDATE ads_statements SET state = 'skipped', skipped_at = ?, skip_reason = ?, updated_at = ? WHERE invoice_id = ? AND state = 'invoiced'`,
			now(), "Its draft was discarded in Invoicing", now(), invoice)
		return err
	case "client.deleted":
		return removePlans(ctx, api, `client_id = ?`, ev.SubjectID)
	case "engagement.erased":
		// The event names the client; drop the plans whose work is gone.
		list, err := plans(ctx, api, `client_id = ?`, ev.SubjectID)
		if err != nil || len(list) == 0 {
			return err
		}
		ids := make([]int64, 0, len(list))
		for _, p := range list {
			ids = append(ids, p.WorkID)
		}
		named, err := works(ctx, api, ids)
		if err != nil {
			return err
		}
		for _, p := range list {
			if named[p.WorkID] == nil {
				if err := removePlans(ctx, api, `work_id = ?`, p.WorkID); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
