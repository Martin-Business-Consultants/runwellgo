package invoicing

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// ---- how invoices are answered ---------------------------------------------------

// names are clients' and engagements' names for a list, in one read each.
type names struct {
	clients     map[int64]string
	engagements map[int64][2]string // ref, title
}

func loadNames(ctx context.Context, api *plugin.API, list []*Invoice) (names, error) {
	n := names{clients: map[int64]string{}, engagements: map[int64][2]string{}}
	var cids, eids []int64
	for _, i := range list {
		if !slices.Contains(cids, i.ClientID) {
			cids = append(cids, i.ClientID)
		}
		if i.EngagementID != 0 && !slices.Contains(eids, i.EngagementID) {
			eids = append(eids, i.EngagementID)
		}
	}
	if len(cids) > 0 {
		rows, err := api.Records(ctx, plugin.Query{Type: "Client", IDs: cids, Limit: 500})
		if err != nil {
			return n, err
		}
		for _, r := range rows {
			id, _ := num(r["id"])
			n.clients[id] = str(r["name"])
		}
	}
	if len(eids) > 0 {
		rows, err := api.Records(ctx, plugin.Query{Type: "Engagement", IDs: eids, Limit: 500})
		if err != nil {
			return n, err
		}
		for _, r := range rows {
			id, _ := num(r["id"])
			n.engagements[id] = [2]string{str(r["ref"]), str(r["title"])}
		}
	}
	return n, nil
}

func invoiceJSON(i *Invoice, n names, site plugin.Site, today string) map[string]any {
	status := i.Status(today)
	lines := make([]map[string]any, 0, len(i.Lines))
	for _, l := range i.Lines {
		lines = append(lines, map[string]any{"description": l.Description, "amount_cents": l.AmountCents, "amount": money(l.AmountCents)})
	}
	var engagement any
	if i.EngagementID != 0 {
		e := n.engagements[i.EngagementID]
		engagement = map[string]any{"id": i.EngagementID, "ref": e[0], "title": e[1], "record": fmt.Sprintf("Engagement:%d", i.EngagementID)}
	}
	out := map[string]any{
		"id": i.ID, "number": nullStr(i.Number), "label": i.Label(), "kind": i.Kind, "kind_label": kinds[i.Kind],
		"status": status, "status_label": statusLabels[status],
		"client":     map[string]any{"id": i.ClientID, "name": n.clients[i.ClientID], "record": fmt.Sprintf("Client:%d", i.ClientID)},
		"engagement": engagement,
		"issued_on":  nullStr(i.IssuedOn), "due_on": nullStr(i.DueOn), "period_start": nullStr(i.PeriodStart), "period_end": nullStr(i.PeriodEnd),
		"total_cents": i.TotalCents, "total": money(i.TotalCents), "balance_cents": i.BalanceCents, "balance": money(i.BalanceCents),
		"contact_id": nullID(i.ContactID), "sent_to": nullStr(i.SentTo), "sent_at": nullStr(i.SentAt), "sent_by": nullStr(i.SentBy),
		"viewed_at": nullStr(i.ViewedAt), "paid_at": nullStr(i.PaidAt), "memo": nullStr(i.Memo), "last_error": nullStr(i.LastError),
		"payment_link": nullStr(i.PaymentLink), "in_quickbooks": i.QboID != "", "created_by": nullStr(i.CreatedBy),
		"lines": lines, "path": fmt.Sprintf("/invoices/%d", i.ID),
	}
	if i.SentAt != "" {
		out["url"] = publicURL(site, i)
	}
	return out
}

// listJSON answers invoices with their names.
func listJSON(ctx context.Context, api *plugin.API, list []*Invoice) ([]map[string]any, error) {
	n, err := loadNames(ctx, api, list)
	if err != nil {
		return nil, err
	}
	site, err := api.Site(ctx)
	if err != nil {
		return nil, err
	}
	t := today(ctx, api).Format(day)
	out := make([]map[string]any, 0, len(list))
	for _, i := range list {
		out = append(out, invoiceJSON(i, n, site, t))
	}
	return out, nil
}

// ---- invoices --------------------------------------------------------------------

var list = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	where, args := []string{"discarded_at IS NULL"}, []any{}
	t := today(ctx, api).Format(day)
	status := req.Query.Get("status")
	switch status {
	case "draft":
		where = append(where, "sent_at IS NULL")
	case "open":
		where = append(where, "sent_at IS NOT NULL AND voided_at IS NULL AND balance_cents > 0")
	case "overdue":
		where = append(where, "sent_at IS NOT NULL AND voided_at IS NULL AND balance_cents > 0 AND due_on < ?")
		args = append(args, t)
	case "paid":
		where = append(where, "sent_at IS NOT NULL AND voided_at IS NULL AND balance_cents <= 0")
	}
	if id, ok := num(req.Query.Get("client_id")); ok && id > 0 {
		where, args = append(where, "client_id = ?"), append(args, id)
	}
	if id, ok := num(req.Query.Get("engagement_id")); ok && id > 0 {
		where, args = append(where, "engagement_id = ?"), append(args, id)
	}
	found, err := invoices(ctx, api, strings.Join(where, " AND ")+" ORDER BY sent_at IS NOT NULL, COALESCE(sent_at, created_at) DESC, id DESC LIMIT 500", args...)
	if err != nil {
		return nil, err
	}
	out, err := listJSON(ctx, api, found)
	if err != nil {
		return nil, err
	}
	tot, err := totals(ctx, api, t)
	if err != nil {
		return nil, err
	}
	conn, err := loadConnection(ctx, api)
	if err != nil {
		return nil, err
	}
	summary := fmt.Sprintf("%d drafts (%s) waiting to be sent; %s outstanding, %s of it overdue.", tot["draft_count"], money(tot["draft_cents"]), money(tot["open_cents"]), money(tot["overdue_cents"]))
	return map[string]any{"summary": summary, "invoices": out, "totals": tot, "blocker": nullStr(conn.blocker())}, nil
})

// totals are what's waiting: drafts, outstanding and overdue.
func totals(ctx context.Context, api *plugin.API, t string) (map[string]int64, error) {
	var dc, dn, oc, on, xc, xn int64
	err := api.QueryRow(ctx, `SELECT
		COALESCE(sum(CASE WHEN sent_at IS NULL THEN total_cents END), 0), count(CASE WHEN sent_at IS NULL THEN 1 END),
		COALESCE(sum(CASE WHEN sent_at IS NOT NULL AND voided_at IS NULL AND balance_cents > 0 THEN balance_cents END), 0),
		count(CASE WHEN sent_at IS NOT NULL AND voided_at IS NULL AND balance_cents > 0 THEN 1 END),
		COALESCE(sum(CASE WHEN sent_at IS NOT NULL AND voided_at IS NULL AND balance_cents > 0 AND due_on < ? THEN balance_cents END), 0),
		count(CASE WHEN sent_at IS NOT NULL AND voided_at IS NULL AND balance_cents > 0 AND due_on < ? THEN 1 END)
		FROM invoicing_invoices WHERE discarded_at IS NULL`, t, t).Scan(&dc, &dn, &oc, &on, &xc, &xn)
	return map[string]int64{"draft_cents": dc, "draft_count": dn, "open_cents": oc, "open_count": on, "overdue_cents": xc, "overdue_count": xn}, err
}

// counts is the sidebar's number: drafts waiting to be sent.
var counts = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	var n int64
	err := api.QueryRow(ctx, `SELECT count(*) FROM invoicing_invoices WHERE sent_at IS NULL AND discarded_at IS NULL`).Scan(&n)
	return map[string]any{"count": n}, err
})

func showJSON(ctx context.Context, api *plugin.API, inv *Invoice) (map[string]any, error) {
	out, err := listJSON(ctx, api, []*Invoice{inv})
	if err != nil {
		return nil, err
	}
	o := out[0]
	people, err := contacts(ctx, api, inv.ClientID)
	if err != nil {
		return nil, err
	}
	list := make([]map[string]any, 0, len(people))
	for _, c := range people {
		list = append(list, map[string]any{"id": c.ID, "name": c.Name, "email": c.Email})
	}
	o["contacts"] = list
	if inv.draft() {
		to, err := recipient(ctx, api, inv)
		if err != nil {
			return nil, err
		}
		conn, err := loadConnection(ctx, api)
		if err != nil {
			return nil, err
		}
		if to.Email != "" {
			o["send_to"] = map[string]any{"id": to.ID, "name": to.Name, "email": to.Email}
		}
		o["blocker"] = nullStr(sendBlocker(inv, conn, to))
	}
	s, err := loadSettings(ctx, api)
	if err != nil {
		return nil, err
	}
	o["footer"] = nullStr(s.Footer)
	return o, nil
}

var show = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	inv, err := invoiceByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	o, err := showJSON(ctx, api, inv)
	if err != nil {
		return nil, err
	}
	return map[string]any{"summary": fmt.Sprintf("%s for %s: %s, %s.", inv.Label(), clientName(ctx, api, inv.ClientID), money(inv.TotalCents), o["status_label"]), "invoice": o}, nil
})

var update = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	inv, err := invoiceByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	if !inv.draft() {
		return nil, refused("Only a draft can change. A sent invoice is changed in QuickBooks.")
	}
	b, err := body(req, "invoice")
	if err != nil {
		return nil, err
	}
	sets, args := []string{}, []any{}
	if v, ok := b["due_on"]; ok {
		due := str(v)
		if _, err := time.Parse(day, due); err != nil {
			return nil, invalid("due_on", "is not a date")
		}
		sets, args = append(sets, "due_on = ?"), append(args, due)
	}
	if v, ok := b["memo"]; ok {
		sets, args = append(sets, "memo = ?"), append(args, nullStr(str(v)))
	}
	if v, ok := b["contact_id"]; ok {
		cid, _ := num(v)
		if cid != 0 {
			people, err := contacts(ctx, api, inv.ClientID)
			if err != nil {
				return nil, err
			}
			if !slices.ContainsFunc(people, func(c contact) bool { return c.ID == cid }) {
				return nil, invalid("contact_id", "must be one of the client’s contacts with an email address")
			}
		}
		sets, args = append(sets, "contact_id = ?"), append(args, nullID(cid))
	}
	var lines []Line
	if raw, ok := b["lines"]; ok {
		items, _ := raw.([]any)
		for _, it := range items {
			m, _ := it.(map[string]any)
			desc := str(m["description"])
			amount, ok := num(m["amount_cents"])
			if desc == "" && !ok {
				continue
			}
			if desc == "" {
				return nil, invalid("lines", "each need words saying what they’re for")
			}
			lines = append(lines, Line{Description: desc, AmountCents: amount})
		}
		if len(lines) == 0 {
			return nil, invalid("lines", "need at least one line")
		}
		var total int64
		for _, l := range lines {
			total += l.AmountCents
		}
		if total <= 0 {
			return nil, invalid("lines", "must come to more than nothing")
		}
		sets, args = append(sets, "total_cents = ?", "balance_cents = ?"), append(args, total, total)
	}
	err = api.Tx(ctx, func(tx plugin.Querier) error {
		if len(sets) > 0 {
			sets = append(sets, "last_error = NULL", "updated_at = ?")
			if _, err := tx.Exec(ctx, `UPDATE invoicing_invoices SET `+strings.Join(sets, ", ")+` WHERE id = ?`, append(args, now(), id)...); err != nil {
				return err
			}
		}
		if lines != nil {
			return writeLines(ctx, tx, id, lines)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if inv, err = invoiceByID(ctx, api, id); err != nil {
		return nil, err
	}
	o, err := showJSON(ctx, api, inv)
	if err != nil {
		return nil, err
	}
	return map[string]any{"summary": "Saved the draft.", "invoice": o}, nil
})

var discard = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	inv, err := invoiceByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	if !inv.draft() {
		return nil, refused("Only a draft can be discarded. Void a sent invoice in QuickBooks; Runwell sees it at the next sync.")
	}
	if _, err := api.Exec(ctx, `UPDATE invoicing_invoices SET discarded_at = ?, updated_at = ? WHERE id = ?`, now(), now(), id); err != nil {
		return nil, err
	}
	if inv.Kind == "ads" {
		// Ads marks the month not billed.
		_, _ = api.RecordEvent(ctx, plugin.Event{Record: fmt.Sprintf("Engagement:%d", inv.EngagementID), Kind: "invoicing.discarded",
			Payload: map[string]any{"invoice_id": id, "kind": inv.Kind, "period": inv.PeriodStart}})
	}
	return map[string]any{"summary": "Discarded the draft.", "id": id}, nil
})

// preview is what sending would do, for an agent to tell its person first.
func preview(ctx context.Context, api *plugin.API, inv *Invoice) (map[string]any, error) {
	to, err := recipient(ctx, api, inv)
	if err != nil {
		return nil, err
	}
	conn, err := loadConnection(ctx, api)
	if err != nil {
		return nil, err
	}
	p := map[string]any{"id": inv.ID, "client": clientName(ctx, api, inv.ClientID), "amount": money(inv.TotalCents), "due_on": inv.DueOn,
		"to": to.Name, "email": to.Email, "blocker": nullStr(sendBlocker(inv, conn, to))}
	return p, nil
}

var send = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	b, err := body(req, "")
	if err != nil {
		return nil, err
	}
	inv, err := invoiceByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	if !truthy(b["confirm"]) {
		p, err := preview(ctx, api, inv)
		if err != nil {
			return nil, err
		}
		return map[string]any{"status": "needs_confirmation", "summary": fmt.Sprintf("Would post an invoice for %s (%s, due %s) to QuickBooks and email it to %s <%s>. Call again with confirm: true once they agree.",
			p["client"], p["amount"], longDate(inv.DueOn), p["to"], p["email"]), "preview": p}, nil
	}
	if err := sendInvoice(ctx, api, inv, callerName(req)); err != nil {
		return nil, err
	}
	if inv, err = invoiceByID(ctx, api, id); err != nil {
		return nil, err
	}
	o, err := showJSON(ctx, api, inv)
	if err != nil {
		return nil, err
	}
	summary := fmt.Sprintf("Sent %s (%s) to %s.", inv.Label(), money(inv.TotalCents), inv.SentTo)
	if inv.PaymentLink == "" {
		summary += " QuickBooks gave no pay link: switch on QuickBooks Payments to let clients pay online."
	}
	return map[string]any{"summary": summary, "invoice": o}, nil
})

var resend = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	b, err := body(req, "")
	if err != nil {
		return nil, err
	}
	inv, err := invoiceByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	if inv.SentAt == "" || inv.DiscardedAt != "" || inv.VoidedAt != "" {
		return nil, refused("Only a sent invoice can be emailed again.")
	}
	to, err := recipient(ctx, api, inv)
	if err != nil {
		return nil, err
	}
	if to.Email == "" {
		return nil, refused("Nobody to send it to: add a contact with an email address to the client.")
	}
	if !truthy(b["confirm"]) {
		return map[string]any{"status": "needs_confirmation", "summary": fmt.Sprintf("Would email %s (%s due %s) to %s <%s> again. Call again with confirm: true once they agree.",
			inv.Label(), money(inv.BalanceCents), longDate(inv.DueOn), to.Name, to.Email)}, nil
	}
	if err := emailInvoice(ctx, api, inv, to); err != nil {
		return nil, refused("The email didn’t go: " + err.Error())
	}
	_, _ = api.Exec(ctx, `UPDATE invoicing_invoices SET last_error = NULL, sent_to = ?, updated_at = ? WHERE id = ?`, to.Email, now(), id)
	return map[string]any{"summary": fmt.Sprintf("Emailed %s to %s again.", inv.Label(), to.Email)}, nil
})

var sendAll = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	b, err := body(req, "")
	if err != nil {
		return nil, err
	}
	where, args := "sent_at IS NULL AND discarded_at IS NULL", []any{}
	if raw, ok := b["ids"].([]any); ok && len(raw) > 0 {
		for _, v := range raw {
			if id, ok := num(v); ok {
				args = append(args, id)
			}
		}
		where += " AND id IN (" + placeholders(len(args)) + ")"
	}
	drafts, err := invoices(ctx, api, where+" ORDER BY id", args...)
	if err != nil {
		return nil, err
	}
	var ready []*Invoice
	var previews []map[string]any
	for _, inv := range drafts {
		p, err := preview(ctx, api, inv)
		if err != nil {
			return nil, err
		}
		previews = append(previews, p)
		if p["blocker"] == nil {
			ready = append(ready, inv)
		}
	}
	if !truthy(b["confirm"]) {
		return map[string]any{"status": "needs_confirmation", "summary": fmt.Sprintf("Would send %d of %d drafts, each posted to QuickBooks and emailed to its contact. Call again with confirm: true once they agree.", len(ready), len(drafts)),
			"invoices": previews}, nil
	}
	if len(ready) == 0 {
		return map[string]any{"summary": "No draft is ready to send.", "invoices": previews}, nil
	}
	by := callerName(req)
	// Each one talks to QuickBooks and mail: in the background, past this
	// call's time.
	if err := api.Background("send invoices", func(ctx context.Context, api *plugin.API) {
		for _, inv := range ready {
			if err := sendInvoice(ctx, api, inv, by); err != nil {
				api.Log(fmt.Sprintf("sending invoice %d: %v", inv.ID, err))
			}
		}
	}); err != nil {
		return nil, refused(err.Error())
	}
	return map[string]any{"summary": fmt.Sprintf("Sending %d invoices. list_invoices shows each once it's gone.", len(ready))}, nil
})

// ---- an engagement's billing ---------------------------------------------------------

func billingJSON(ctx context.Context, api *plugin.API, b *Billing) (map[string]any, error) {
	s, err := loadSettings(ctx, api)
	if err != nil {
		return nil, err
	}
	found, err := invoices(ctx, api, `engagement_id = ? AND discarded_at IS NULL ORDER BY id DESC`, b.EngagementID)
	if err != nil {
		return nil, err
	}
	list, err := listJSON(ctx, api, found)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"engagement_id": b.EngagementID, "ref": b.Ref, "title": b.Title, "shape": b.Shape, "state": b.State, "recurring": b.recurring(),
		"agreed_cents": b.AgreedCents, "agreed": money(b.AgreedCents), "agreed_cadence": nullStr(b.AgreedCadence),
		"price_cents": b.PriceCents, "price": money(b.PriceCents), "cadence": nullStr(b.Cadence), "price_set": b.PriceSet, "set_by": nullStr(b.SetBy),
		"invoiced_cents": b.InvoicedCents, "invoiced": money(b.InvoicedCents), "paid_cents": b.PaidCents, "paid": money(b.PaidCents),
		"invoices": list, "billed_by": nil,
	}
	if b.recurring() && b.UsageBy != "" {
		out["billed_by"] = b.UsageBy
		out["summary"] = fmt.Sprintf("%s %s is billed by its ad fee: each month's is drafted here once Ads has it final; %s invoiced, %s paid.", b.Ref, b.Title, money(b.InvoicedCents), money(b.PaidCents))
		return out, nil
	}
	if b.recurring() {
		out["cadence_label"] = cadenceLabels[b.Cadence]
		start, _ := period(b.Cadence, s.InvoiceDay, today(ctx, api))
		next := map[string]int{"weekly": 0, "monthly": 1, "quarterly": 3}
		var nextOn time.Time
		if b.Cadence == "weekly" {
			nextOn = start.AddDate(0, 0, 7)
		} else {
			nextOn = start.AddDate(0, next[b.Cadence], 0)
		}
		out["next_draft_on"] = nextOn.Format(day)
		out["summary"] = fmt.Sprintf("%s %s bills %s %s; the next invoice is drafted %s.", b.Ref, b.Title, money(b.PriceCents), cadenceLabels[b.Cadence], longDate(nextOn.Format(day)))
	} else {
		out["remaining_cents"], out["remaining"] = b.remaining(), money(max(b.remaining(), 0))
		out["summary"] = fmt.Sprintf("%s %s bills %s: %s invoiced, %s paid, %s left.", b.Ref, b.Title, money(b.PriceCents), money(b.InvoicedCents), money(b.PaidCents), money(max(b.remaining(), 0)))
	}
	return out, nil
}

var engagementBilling = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	b, err := billing(ctx, api, id)
	if err != nil {
		return nil, err
	}
	return billingJSON(ctx, api, b)
})

var draftFixed = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	b, err := billing(ctx, api, id)
	if err != nil {
		return nil, err
	}
	in, err := body(req, "invoice")
	if err != nil {
		return nil, err
	}
	by := callerName(req)
	if b.recurring() && b.UsageBy != "" {
		return nil, refused("Its ad fee is drafted each month from Ads (draft_ad_invoice drafts a final month now).")
	}
	if b.recurring() {
		// A service: this period's invoice, now rather than on its day.
		s, err := loadSettings(ctx, api)
		if err != nil {
			return nil, err
		}
		if b.PriceCents <= 0 {
			return nil, refused("Set what it bills first: nothing’s agreed for it.")
		}
		inv, fresh, err := draftPeriod(ctx, api, b, s, today(ctx, api), by)
		if err != nil {
			return nil, err
		}
		if !fresh {
			return nil, refused("This period’s invoice is already drafted or sent.")
		}
		return draftAnswer(ctx, api, inv)
	}
	if b.PriceCents <= 0 {
		return nil, refused("Set what it bills first: nothing’s agreed for it.")
	}
	switch str(in["portion"]) {
	case "deposit":
		amount, _ := num(in["amount_cents"])
		if amount <= 0 {
			pct, _ := num(in["percent"])
			amount = b.PriceCents * pct / 100
		}
		inv, err := draftDeposit(ctx, api, b, amount, by)
		if err != nil {
			return nil, err
		}
		return draftAnswer(ctx, api, inv)
	case "full", "":
		inv, err := draftRemaining(ctx, api, b, by)
		if err != nil {
			return nil, err
		}
		if inv == nil {
			return nil, refused("Everything agreed (" + money(b.PriceCents) + ") has been invoiced.")
		}
		return draftAnswer(ctx, api, inv)
	}
	return nil, invalid("portion", "must be full or deposit")
})

// draftDeposit drafts a deposit of amount on fixed-price work, before
// anything else of it is invoiced.
func draftDeposit(ctx context.Context, api *plugin.API, b *Billing, amount int64, by string) (*Invoice, error) {
	if b.InvoicedCents > 0 {
		return nil, refused("A deposit comes first: this has already been invoiced.")
	}
	if amount <= 0 || amount >= b.PriceCents {
		return nil, invalid("percent", "must make a deposit of more than nothing and less than the whole "+money(b.PriceCents))
	}
	share := (amount*100 + b.PriceCents/2) / b.PriceCents
	inv := &Invoice{ClientID: b.ClientID, EngagementID: b.EngagementID, Kind: "deposit", CreatedBy: by,
		Lines: []Line{{Description: fmt.Sprintf("Deposit (%d%%): %s %s", share, b.Ref, b.Title), AmountCents: amount}}}
	if _, err := newDraft(ctx, api, inv); err != nil {
		return nil, err
	}
	return inv, nil
}

func draftAnswer(ctx context.Context, api *plugin.API, inv *Invoice) (any, error) {
	inv, err := invoiceByID(ctx, api, inv.ID)
	if err != nil {
		return nil, err
	}
	o, err := showJSON(ctx, api, inv)
	if err != nil {
		return nil, err
	}
	return plugin.JSON(http.StatusCreated, map[string]any{"summary": fmt.Sprintf("Drafted an invoice for %s. Review it, then send it.", money(inv.TotalCents)), "invoice": o}), nil
}

var setPrice = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	b, err := billing(ctx, api, id)
	if err != nil {
		return nil, err
	}
	in, err := body(req, "price")
	if err != nil {
		return nil, err
	}
	if truthy(in["clear"]) {
		if _, err := api.Exec(ctx, `DELETE FROM invoicing_prices WHERE engagement_id = ?`, id); err != nil {
			return nil, err
		}
	} else {
		amount, ok := num(in["amount_cents"])
		if !ok || amount <= 0 {
			return nil, invalid("amount_cents", "must be more than nothing")
		}
		var cadence any
		if b.recurring() {
			c := str(in["cadence"])
			if c == "" {
				c = b.Cadence
			}
			if _, ok := cadenceLabels[c]; !ok {
				return nil, invalid("cadence", "must be weekly, monthly or quarterly")
			}
			cadence = c
		}
		if _, err := api.Exec(ctx, `INSERT INTO invoicing_prices (engagement_id, amount_cents, cadence, set_by, updated_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (engagement_id) DO UPDATE SET amount_cents = excluded.amount_cents, cadence = excluded.cadence, set_by = excluded.set_by, updated_at = excluded.updated_at`,
			id, amount, cadence, callerName(req), now()); err != nil {
			return nil, err
		}
	}
	if b, err = billing(ctx, api, id); err != nil {
		return nil, err
	}
	out, err := billingJSON(ctx, api, b)
	if err != nil {
		return nil, err
	}
	out["summary"] = "Saved. " + str(out["summary"])
	return out, nil
})

// ---- a client's billing ----------------------------------------------------------------

func clientJSON(ctx context.Context, api *plugin.API, clientID int64) (map[string]any, error) {
	cust, err := customerFor(ctx, api, clientID)
	if err != nil {
		return nil, err
	}
	people, err := contacts(ctx, api, clientID)
	if err != nil {
		return nil, err
	}
	list := make([]map[string]any, 0, len(people))
	for _, c := range people {
		list = append(list, map[string]any{"id": c.ID, "name": c.Name, "email": c.Email})
	}
	to, err := recipient(ctx, api, &Invoice{ClientID: clientID})
	if err != nil {
		return nil, err
	}
	found, err := invoices(ctx, api, `client_id = ? AND discarded_at IS NULL ORDER BY id DESC LIMIT 100`, clientID)
	if err != nil {
		return nil, err
	}
	inv, err := listJSON(ctx, api, found)
	if err != nil {
		return nil, err
	}
	var open, overdue int64
	t := today(ctx, api).Format(day)
	for _, i := range found {
		switch i.Status(t) {
		case "open", "partly_paid":
			open += i.BalanceCents
		case "overdue":
			open += i.BalanceCents
			overdue += i.BalanceCents
		}
	}
	var sendTo any
	if to.Email != "" {
		sendTo = map[string]any{"id": to.ID, "name": to.Name, "email": to.Email}
	}
	return map[string]any{
		"summary":   fmt.Sprintf("%s outstanding, %s overdue.", money(open), money(overdue)),
		"client_id": clientID, "qbo_id": nullStr(cust.QboID), "qbo_name": nullStr(cust.DisplayName), "contact_id": nullID(cust.ContactID),
		"send_to": sendTo, "contacts": list, "invoices": inv, "open_cents": open, "open": money(open), "overdue_cents": overdue, "overdue": money(overdue),
	}, nil
}

var clientBilling = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	return clientJSON(ctx, api, id)
})

var updateClientBilling = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	if clientName(ctx, api, id) == "" {
		return nil, notFound("that client")
	}
	in, err := body(req, "billing")
	if err != nil {
		return nil, err
	}
	cust, err := customerFor(ctx, api, id)
	if err != nil {
		return nil, err
	}
	if v, ok := in["contact_id"]; ok {
		cid, _ := num(v)
		if cid != 0 {
			people, err := contacts(ctx, api, id)
			if err != nil {
				return nil, err
			}
			if !slices.ContainsFunc(people, func(c contact) bool { return c.ID == cid }) {
				return nil, invalid("contact_id", "must be one of their contacts with an email address")
			}
		}
		cust.ContactID = cid
	}
	if v, ok := in["qbo_id"]; ok {
		cust.QboID, cust.DisplayName = str(v), ""
		if cust.QboID != "" {
			conn, err := loadConnection(ctx, api)
			if err != nil {
				return nil, err
			}
			if !conn.connected() {
				return nil, refused("Connect QuickBooks first, in Settings › Invoicing.")
			}
			found, err := conn.client(api).query(ctx, "Customer", "Id = '"+escape(cust.QboID)+"'")
			if err != nil {
				return nil, refused(err.Error())
			}
			if len(found) == 0 {
				return nil, invalid("qbo_id", "isn’t a customer in QuickBooks")
			}
			cust.DisplayName = str(found[0]["DisplayName"])
		}
	}
	if err := saveCustomer(ctx, api, id, cust); err != nil {
		return nil, err
	}
	out, err := clientJSON(ctx, api, id)
	if err != nil {
		return nil, err
	}
	out["summary"] = "Saved. " + str(out["summary"])
	return out, nil
})

// ---- the invoice a client opens ----------------------------------------------------------

// publicInvoice is the invoice for whoever holds its link (sent, never a
// draft): who it's from, its lines, what's due, and the pay link. The first
// open marks it viewed.
var publicInvoice = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	tok := req.Params["token"]
	if len(tok) < 20 {
		return nil, notFound("that invoice")
	}
	found, err := invoices(ctx, api, `token = ? AND sent_at IS NOT NULL AND discarded_at IS NULL`, tok)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, notFound("that invoice")
	}
	inv := found[0]
	if inv.ViewedAt == "" {
		_, _ = api.Exec(ctx, `UPDATE invoicing_invoices SET viewed_at = ? WHERE id = ?`, now(), inv.ID)
	}
	site, err := api.Site(ctx)
	if err != nil {
		return nil, err
	}
	s, err := loadSettings(ctx, api)
	if err != nil {
		return nil, err
	}
	n, err := loadNames(ctx, api, found)
	if err != nil {
		return nil, err
	}
	status := inv.Status(today(ctx, api).Format(day))
	lines := make([]map[string]any, 0, len(inv.Lines))
	for _, l := range inv.Lines {
		lines = append(lines, map[string]any{"description": l.Description, "amount": money(l.AmountCents)})
	}
	var to any
	if inv.SentTo != "" {
		to = inv.SentTo
	}
	pay := inv.PaymentLink
	if status == "paid" || status == "void" {
		pay = ""
	}
	return map[string]any{
		"from":  map[string]any{"name": site.Name, "email": nullStr(site.ContactEmail)},
		"label": inv.Label(), "number": nullStr(inv.Number), "status": status, "status_label": statusLabels[status],
		"bill_to": n.clients[inv.ClientID], "sent_to": to,
		"issued_on": inv.IssuedOn, "due_on": inv.DueOn, "lines": lines,
		"total": money(inv.TotalCents), "balance": money(inv.BalanceCents), "paid": money(inv.TotalCents - inv.BalanceCents),
		"memo": nullStr(inv.Memo), "footer": nullStr(s.Footer), "payment_link": nullStr(pay),
	}, nil
})
