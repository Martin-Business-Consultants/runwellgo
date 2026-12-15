package invoicing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// An invoice is a draft until it's sent; after that its status is read off
// its balance (and QuickBooks'), never typed in: open, partly paid, overdue,
// paid, or void when QuickBooks voided or deleted it. A draft someone
// discards stays, marked, so a service's period isn't drafted again.

// Kinds of invoice: all of fixed-price work at once, a deposit on it, the
// balance after a deposit, or a service's period.
// "ads": a month's ad management fee, drafted for the Ads plugin (usage.go).
var kinds = map[string]string{"full": "Invoice", "deposit": "Deposit", "balance": "Balance", "recurring": "Service", "ads": "Ad management"}

// Invoice is one invoice and its lines.
type Invoice struct {
	ID           int64
	ClientID     int64
	EngagementID int64
	Kind         string
	Number       string
	IssuedOn     string
	DueOn        string
	PeriodStart  string
	PeriodEnd    string
	TotalCents   int64
	BalanceCents int64
	ContactID    int64
	SentTo       string
	SentAt       string
	SentBy       string
	ViewedAt     string
	PaidAt       string
	VoidedAt     string
	DiscardedAt  string
	Token        string
	QboID        string
	PaymentLink  string
	Memo         string
	LastError    string
	CreatedBy    string
	CreatedAt    string
	Lines        []Line
}

// Line is one line of an invoice.
type Line struct {
	Description string `json:"description"`
	AmountCents int64  `json:"amount_cents"`
}

func (i *Invoice) draft() bool { return i.SentAt == "" && i.DiscardedAt == "" }

// Status is where it stands on day (YYYY-MM-DD).
func (i *Invoice) Status(today string) string {
	switch {
	case i.DiscardedAt != "":
		return "discarded"
	case i.SentAt == "":
		return "draft"
	case i.VoidedAt != "":
		return "void"
	case i.BalanceCents <= 0:
		return "paid"
	case i.DueOn != "" && i.DueOn < today:
		return "overdue"
	case i.BalanceCents < i.TotalCents:
		return "partly_paid"
	}
	return "open"
}

var statusLabels = map[string]string{"discarded": "Discarded", "draft": "Draft", "void": "Void", "paid": "Paid", "overdue": "Overdue", "partly_paid": "Partly paid", "open": "Sent"}

// Label is how it's named: "Invoice 1043", or "Draft invoice" before
// QuickBooks numbers it.
func (i *Invoice) Label() string {
	if i.Number != "" {
		return "Invoice " + i.Number
	}
	return "Draft invoice"
}

const invoiceColumns = `id, client_id, COALESCE(engagement_id, 0), kind, COALESCE(number, ''), COALESCE(issued_on, ''), COALESCE(due_on, ''),
	COALESCE(period_start, ''), COALESCE(period_end, ''), total_cents, balance_cents, COALESCE(contact_id, 0), COALESCE(sent_to, ''),
	COALESCE(sent_at, ''), COALESCE(sent_by, ''), COALESCE(viewed_at, ''), COALESCE(paid_at, ''), COALESCE(voided_at, ''),
	COALESCE(discarded_at, ''), token, COALESCE(qbo_id, ''), COALESCE(payment_link, ''), COALESCE(memo, ''), COALESCE(last_error, ''),
	COALESCE(created_by, ''), created_at`

// invoiceRows reads the invoices alone, without their lines.
func invoiceRows(ctx context.Context, api *plugin.API, where string, args ...any) ([]*Invoice, error) {
	rows, err := api.Query(ctx, `SELECT `+invoiceColumns+` FROM invoicing_invoices WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*Invoice
	for rows.Next() {
		var i Invoice
		if err := rows.Scan(&i.ID, &i.ClientID, &i.EngagementID, &i.Kind, &i.Number, &i.IssuedOn, &i.DueOn, &i.PeriodStart, &i.PeriodEnd,
			&i.TotalCents, &i.BalanceCents, &i.ContactID, &i.SentTo, &i.SentAt, &i.SentBy, &i.ViewedAt, &i.PaidAt, &i.VoidedAt,
			&i.DiscardedAt, &i.Token, &i.QboID, &i.PaymentLink, &i.Memo, &i.LastError, &i.CreatedBy, &i.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, &i)
	}
	return list, rows.Err()
}

// invoices are those matching where (which may end in ORDER BY), each with
// its lines, read in one more query.
func invoices(ctx context.Context, api *plugin.API, where string, args ...any) ([]*Invoice, error) {
	list, err := invoiceRows(ctx, api, where, args...)
	if err != nil || len(list) == 0 {
		return list, err
	}
	byID := map[int64]*Invoice{}
	for _, i := range list {
		byID[i.ID] = i
	}
	ids := make([]any, 0, len(list))
	for _, i := range list {
		ids = append(ids, i.ID)
	}
	lrows, err := api.Query(ctx, `SELECT invoice_id, description, amount_cents FROM invoicing_lines WHERE invoice_id IN (`+placeholders(len(ids))+`) ORDER BY invoice_id, position, id`, ids...)
	if err != nil {
		return nil, err
	}
	defer lrows.Close()
	for lrows.Next() {
		var id int64
		var l Line
		if err := lrows.Scan(&id, &l.Description, &l.AmountCents); err != nil {
			return nil, err
		}
		byID[id].Lines = append(byID[id].Lines, l)
	}
	return list, lrows.Err()
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?, ", n), ", ") }

func invoiceByID(ctx context.Context, api *plugin.API, id int64) (*Invoice, error) {
	list, err := invoices(ctx, api, `id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, notFound("that invoice")
	}
	return list[0], nil
}

// newDraft saves a draft with its lines, its total their sum, due its terms
// after today. A service's period already drafted answers its draft, as it
// is, with fresh false.
func newDraft(ctx context.Context, api *plugin.API, inv *Invoice) (fresh bool, err error) {
	s, err := loadSettings(ctx, api)
	if err != nil {
		return false, err
	}
	day0 := today(ctx, api)
	inv.IssuedOn = day0.Format(day)
	if inv.DueOn == "" {
		inv.DueOn = day0.AddDate(0, 0, s.TermsDays).Format(day)
	}
	inv.TotalCents = 0
	for _, l := range inv.Lines {
		inv.TotalCents += l.AmountCents
	}
	inv.Token = token()
	err = api.Tx(ctx, func(tx plugin.Querier) error {
		if inv.PeriodStart != "" {
			var id int64
			err := tx.QueryRow(ctx, `SELECT id FROM invoicing_invoices WHERE engagement_id = ? AND period_start = ?`, inv.EngagementID, inv.PeriodStart).Scan(&id)
			if err == nil {
				inv.ID = id
				return nil
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		at := now()
		res, err := tx.Exec(ctx, `INSERT INTO invoicing_invoices (client_id, engagement_id, kind, issued_on, due_on, period_start, period_end, total_cents, balance_cents,
			contact_id, token, memo, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			inv.ClientID, nullID(inv.EngagementID), inv.Kind, inv.IssuedOn, inv.DueOn, nullStr(inv.PeriodStart), nullStr(inv.PeriodEnd), inv.TotalCents, inv.TotalCents,
			nullID(inv.ContactID), inv.Token, nullStr(inv.Memo), nullStr(inv.CreatedBy), at, at)
		if err != nil {
			return err
		}
		if inv.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		fresh = true
		return writeLines(ctx, tx, inv.ID, inv.Lines)
	})
	return fresh, err
}

func writeLines(ctx context.Context, tx plugin.Querier, id int64, lines []Line) error {
	if _, err := tx.Exec(ctx, `DELETE FROM invoicing_lines WHERE invoice_id = ?`, id); err != nil {
		return err
	}
	for n, l := range lines {
		if _, err := tx.Exec(ctx, `INSERT INTO invoicing_lines (invoice_id, position, description, amount_cents) VALUES (?, ?, ?, ?)`, id, n+1, l.Description, l.AmountCents); err != nil {
			return err
		}
	}
	return nil
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// callerName is who's acting, for an invoice's history: a person's name, or
// their agent's.
func callerName(req *plugin.Request) string {
	if req == nil || req.Actor == nil {
		return "Runwell"
	}
	if req.Actor.Agent {
		return req.Actor.Name + "’s agent"
	}
	return req.Actor.Name
}

// ---- what an engagement bills ------------------------------------------------------

// Billing is what an engagement bills: its price (set here, else agreed),
// and what's been invoiced against it.
type Billing struct {
	EngagementID  int64
	ClientID      int64
	Ref, Title    string
	Label, Shape  string
	State         string
	Internal      bool
	AgreedCents   int64
	AgreedCadence string
	PriceCents    int64
	Cadence       string
	PriceSet      bool // someone set it here
	SetBy         string
	InvoicedCents int64
	PaidCents     int64
	// UsageBy is the plugin that bills it by what it used (ads: a month's
	// ad fee), in place of a service's amount each period.
	UsageBy string
}

func (b *Billing) recurring() bool  { return b.Shape == "recurring" }
func (b *Billing) remaining() int64 { return b.PriceCents - b.InvoicedCents }

// billings are the engagements (all, or these) with what they bill.
func billings(ctx context.Context, api *plugin.API, ids ...int64) (map[int64]*Billing, error) {
	m, err := api.Metrics(ctx, plugin.MetricsQuery{Since: time.Now()})
	if err != nil {
		return nil, err
	}
	want := map[int64]bool{}
	for _, id := range ids {
		want[id] = true
	}
	internal := map[int64]bool{}
	for _, c := range m.Clients {
		internal[c.ID] = c.Internal
	}
	out := map[int64]*Billing{}
	for _, e := range m.Engagements {
		if len(want) > 0 && !want[e.ID] {
			continue
		}
		cadence := e.Cadence
		if e.Shape == "recurring" && cadence == "" {
			cadence = "monthly"
		}
		out[e.ID] = &Billing{EngagementID: e.ID, ClientID: e.ClientID, Ref: e.Ref, Title: e.Title, Label: e.Label, Shape: e.Shape, State: e.State,
			Internal: internal[e.ClientID], AgreedCents: e.AgreedCents, AgreedCadence: cadence, PriceCents: e.AgreedCents, Cadence: cadence}
	}
	if len(out) == 0 {
		return out, nil
	}
	if err := applyPrices(ctx, api, out); err != nil {
		return nil, err
	}
	if err := applyUsage(ctx, api, out); err != nil {
		return nil, err
	}
	// A month's ad fee counts toward a service's invoicing, never toward
	// what's left of fixed-price work.
	trows, err := api.Query(ctx, `SELECT engagement_id, kind = 'ads', COALESCE(sum(total_cents), 0), COALESCE(sum(total_cents - balance_cents), 0) FROM invoicing_invoices
		WHERE engagement_id IS NOT NULL AND discarded_at IS NULL AND voided_at IS NULL GROUP BY engagement_id, kind = 'ads'`)
	if err != nil {
		return nil, err
	}
	defer trows.Close()
	for trows.Next() {
		var id, total, paid int64
		var adFee bool
		if err := trows.Scan(&id, &adFee, &total, &paid); err != nil {
			return nil, err
		}
		if b := out[id]; b != nil && (!adFee || b.recurring()) {
			b.InvoicedCents += total
			b.PaidCents += paid
		}
	}
	return out, trows.Err()
}

func billing(ctx context.Context, api *plugin.API, id int64) (*Billing, error) {
	all, err := billings(ctx, api, id)
	if err != nil {
		return nil, err
	}
	if all[id] == nil {
		return nil, notFound("that engagement")
	}
	return all[id], nil
}

// cadenceLabels name how often a service bills.
var cadenceLabels = map[string]string{"weekly": "every week", "monthly": "every month", "quarterly": "every 3 months"}

// period is a service's period holding t: from its start (the invoice day of
// the month, or of the quarter's first month; a Monday for weekly) to the day
// before the next.
func period(cadence string, invoiceDay int, t time.Time) (start, end time.Time) {
	switch cadence {
	case "weekly":
		start = t.AddDate(0, 0, -((int(t.Weekday()) + 6) % 7))
		return start, start.AddDate(0, 0, 6)
	case "quarterly":
		qm := time.Month((int(t.Month())-1)/3*3 + 1)
		start = time.Date(t.Year(), qm, invoiceDay, 0, 0, 0, 0, time.UTC)
		if t.Before(start) {
			start = start.AddDate(0, -3, 0)
		}
		return start, start.AddDate(0, 3, -1)
	default:
		start = time.Date(t.Year(), t.Month(), invoiceDay, 0, 0, 0, 0, time.UTC)
		if t.Before(start) {
			start = start.AddDate(0, -1, 0)
		}
		return start, start.AddDate(0, 1, -1)
	}
}

// periodText is a period in words: "December 2026" for a calendar month,
// else its first and last days.
func periodText(start, end time.Time) string {
	if start.Day() == 1 && end.AddDate(0, 0, 1).Day() == 1 && start.Month() == end.Month() {
		return start.Format("January 2006")
	}
	if start.Year() == end.Year() {
		return start.Format("Jan 2") + " – " + end.Format("Jan 2, 2006")
	}
	return start.Format("Jan 2, 2006") + " – " + end.Format("Jan 2, 2006")
}

// draftPeriod drafts a service's invoice for the period holding t, unless
// that period has one (sent, draft or discarded). It answers the draft, and
// whether it's new.
func draftPeriod(ctx context.Context, api *plugin.API, b *Billing, s Settings, t time.Time, by string) (*Invoice, bool, error) {
	start, end := period(b.Cadence, s.InvoiceDay, t)
	inv := &Invoice{ClientID: b.ClientID, EngagementID: b.EngagementID, Kind: "recurring", PeriodStart: start.Format(day), PeriodEnd: end.Format(day),
		CreatedBy: by, Lines: []Line{{Description: fmt.Sprintf("%s %s: %s", b.Ref, b.Title, periodText(start, end)), AmountCents: b.PriceCents}}}
	fresh, err := newDraft(ctx, api, inv)
	return inv, fresh, err
}

// draftRemaining drafts what's left of fixed-price work: all of it when
// nothing's been invoiced, else the balance. nil when nothing's left.
func draftRemaining(ctx context.Context, api *plugin.API, b *Billing, by string) (*Invoice, error) {
	left := b.remaining()
	if left <= 0 {
		return nil, nil
	}
	kind, text := "full", b.Ref+" "+b.Title
	if b.InvoicedCents > 0 {
		kind, text = "balance", "Balance: "+b.Ref+" "+b.Title
	}
	inv := &Invoice{ClientID: b.ClientID, EngagementID: b.EngagementID, Kind: kind, CreatedBy: by, Lines: []Line{{Description: text, AmountCents: left}}}
	_, err := newDraft(ctx, api, inv)
	return inv, err
}

// ---- the schedule ------------------------------------------------------------------

// draftDue drafts each running service's invoice for the period it's in,
// once (Task "draft", hourly). Only services the client agreed to, with a
// price, not for an internal client, and not one billed by usage (Ads).
func draftDue(ctx context.Context, api *plugin.API) error {
	s, err := loadSettings(ctx, api)
	if err != nil {
		return err
	}
	all, err := billings(ctx, api)
	if err != nil {
		return err
	}
	t := today(ctx, api)
	for _, b := range all {
		if !b.recurring() || b.State != "approved" || b.Internal || b.PriceCents <= 0 || b.UsageBy != "" {
			continue
		}
		inv, fresh, err := draftPeriod(ctx, api, b, s, t, "Runwell")
		if err != nil {
			api.Log(fmt.Sprintf("drafting %s: %v", b.Ref, err))
			continue
		}
		if fresh {
			_, _ = api.RecordEvent(ctx, plugin.Event{Record: fmt.Sprintf("Engagement:%d", b.EngagementID), Kind: "invoicing.drafted",
				Payload: map[string]any{"invoice_id": inv.ID, "amount": money(inv.TotalCents), "period": inv.PeriodStart}})
		}
	}
	return nil
}

// onEvent drafts what's left of fixed-price work when it's closed as done
// (a deposit's balance, or the whole of it), and what a signed document
// asks for on signing (a deposit, or all of it), for review like any draft.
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
	case "agreements.signed":
		return onSigned(ctx, api, ev.SubjectType, ev.SubjectID, ev.Payload)
	case "engagement.closed":
	default:
		if strings.HasPrefix(kind, "ads.") {
			return onAds(ctx, api, kind, ev.SubjectType, ev.SubjectID, ev.Payload)
		}
		return nil
	}
	if str(ev.Payload["outcome"]) != "completed" {
		return nil
	}
	b, err := billing(ctx, api, ev.SubjectID)
	if err != nil || b.recurring() || b.Internal {
		return nil //nolint:nilerr // gone, or not ours to bill
	}
	inv, err := draftRemaining(ctx, api, b, "Runwell")
	if err != nil || inv == nil {
		return err
	}
	_, _ = api.RecordEvent(ctx, plugin.Event{Record: fmt.Sprintf("Engagement:%d", b.EngagementID), Kind: "invoicing.drafted",
		Payload: map[string]any{"invoice_id": inv.ID, "amount": money(inv.TotalCents), "kind": inv.Kind}})
	return nil
}

// onSigned drafts the deposit a signed document asks for, once the work is
// approved at its price (the agreements plugin did that before saying so).
func onSigned(ctx context.Context, api *plugin.API, typ string, id int64, payload map[string]any) error {
	pct, _ := num(payload["deposit_percent"])
	if typ != "Engagement" || pct <= 0 || payload["agreement_version_id"] == nil {
		return nil
	}
	b, err := billing(ctx, api, id)
	if err != nil || b.recurring() || b.Internal || b.PriceCents <= 0 {
		return nil //nolint:nilerr // gone, or not ours to bill
	}
	var inv *Invoice
	if pct >= 100 {
		inv, err = draftRemaining(ctx, api, b, "Runwell")
	} else {
		inv, err = draftDeposit(ctx, api, b, (b.PriceCents*pct+50)/100, "Runwell")
	}
	if err != nil || inv == nil {
		if err != nil {
			api.Log(fmt.Sprintf("no deposit drafted for engagement %d: %v", id, err))
		}
		return nil
	}
	_, _ = api.RecordEvent(ctx, plugin.Event{Record: fmt.Sprintf("Engagement:%d", b.EngagementID), Kind: "invoicing.drafted",
		Payload: map[string]any{"invoice_id": inv.ID, "amount": money(inv.TotalCents), "kind": inv.Kind}})
	return nil
}

// applyPrices puts the prices set here over what was agreed.
func applyPrices(ctx context.Context, api *plugin.API, out map[int64]*Billing) error {
	rows, err := api.Query(ctx, `SELECT engagement_id, amount_cents, COALESCE(cadence, ''), COALESCE(set_by, '') FROM invoicing_prices`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, amount int64
		var cadence, by string
		if err := rows.Scan(&id, &amount, &cadence, &by); err != nil {
			return err
		}
		if b := out[id]; b != nil {
			b.PriceCents, b.PriceSet, b.SetBy = amount, true, by
			if b.recurring() && cadence != "" {
				b.Cadence = cadence
			}
		}
	}
	return rows.Err()
}
