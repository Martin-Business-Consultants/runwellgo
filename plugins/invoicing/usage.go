package invoicing

import (
	"context"
	"fmt"
	"maps"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// Billed by usage: a piece of work another plugin bills by what it used
// rather than a fixed amount each period. Today that's Ads: a service
// tagged PPC there is billed its ad management fee each month, and not a
// service's flat amount as well. Ads says so with events on the engagement,
// which this hears:
//
//   - ads.tagged, ads.changed: it's billed by its ad fee (invoicing_usage);
//     ads.untagged: back to what it agreed.
//   - ads.month_final (a month became final), ads.invoice_requested
//     (draft_ad_invoice) and ads.restored (a skipped month put back):
//     draft the month's fee, once per engagement and month (the period's
//     unique index). An unsent draft for the month (a flat one drafted
//     before it was tagged) becomes the fee; a discarded one stays discarded
//     unless the month was asked for again.
//   - ads.skipped: its unsent draft for the month is discarded.
//
// Each answer goes back as invoicing.drafted ({kind: "ads", invoice_id,
// statement_id}) or invoicing.not_drafted ({kind: "ads", statement_id,
// reason}); discarding an ads draft here says invoicing.discarded.

var usageHooks = []string{"ads.tagged", "ads.changed", "ads.untagged", "ads.month_final", "ads.invoice_requested", "ads.restored", "ads.skipped"}

// applyUsage marks the engagements billed by usage.
func applyUsage(ctx context.Context, api *plugin.API, out map[int64]*Billing) error {
	rows, err := api.Query(ctx, `SELECT engagement_id, billed_by FROM invoicing_usage`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var by string
		if err := rows.Scan(&id, &by); err != nil {
			return err
		}
		if b := out[id]; b != nil {
			b.UsageBy = by
		}
	}
	return rows.Err()
}

func billedBy(ctx context.Context, api *plugin.API, engagementID int64, by string) error {
	if by == "" {
		_, err := api.Exec(ctx, `DELETE FROM invoicing_usage WHERE engagement_id = ?`, engagementID)
		return err
	}
	_, err := api.Exec(ctx, `INSERT INTO invoicing_usage (engagement_id, billed_by, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (engagement_id) DO UPDATE SET billed_by = excluded.billed_by, updated_at = excluded.updated_at`, engagementID, by, now())
	return err
}

func onAds(ctx context.Context, api *plugin.API, kind, typ string, id int64, payload map[string]any) error {
	if typ != "Engagement" {
		return nil
	}
	switch kind {
	case "ads.untagged":
		return billedBy(ctx, api, id, "")
	case "ads.tagged", "ads.changed":
		return billedBy(ctx, api, id, "ads")
	case "ads.skipped":
		_, err := api.Exec(ctx, `UPDATE invoicing_invoices SET discarded_at = ?, updated_at = ? WHERE engagement_id = ? AND period_start = ? AND kind = 'ads' AND sent_at IS NULL AND discarded_at IS NULL`,
			now(), now(), id, str(payload["period"]))
		return err
	case "ads.month_final", "ads.invoice_requested", "ads.restored":
		if err := billedBy(ctx, api, id, "ads"); err != nil {
			return err
		}
		if !truthy(payload["final"]) {
			return nil
		}
		return draftAdFee(ctx, api, id, kind != "ads.month_final", payload)
	}
	return nil
}

// draftAdFee drafts a month's ad fee on an engagement (again, when asked,
// even after its draft was discarded).
func draftAdFee(ctx context.Context, api *plugin.API, id int64, asked bool, payload map[string]any) error {
	fee, _ := num(payload["fee_cents"])
	start, err := time.Parse(day, str(payload["period"]))
	if fee <= 0 || err != nil {
		return nil //nolint:nilerr // nothing to bill
	}
	end := start.AddDate(0, 1, -1)
	spend, _ := num(payload["spend_cents"])
	b, err := billing(ctx, api, id)
	if err != nil {
		return nil //nolint:nilerr // the engagement is gone
	}
	answer := func(kind string, extra map[string]any) error {
		p := map[string]any{"kind": "ads", "statement_id": payload["statement_id"], "period": start.Format(day)}
		maps.Copy(p, extra)
		_, err := api.RecordEvent(ctx, plugin.Event{Record: fmt.Sprintf("Engagement:%d", id), Kind: kind, Payload: p})
		return err
	}
	line := Line{Description: fmt.Sprintf("Ad management, %s (spend %s)", start.Format("January 2006"), money(spend)), AmountCents: fee}
	had, err := invoiceRows(ctx, api, `engagement_id = ? AND period_start = ?`, id, start.Format(day))
	if err != nil {
		return err
	}
	if len(had) > 0 {
		inv := had[0]
		switch {
		case inv.SentAt != "" && inv.Kind == "ads":
			return answer("invoicing.drafted", map[string]any{"invoice_id": inv.ID, "amount": money(inv.TotalCents), "sent": true})
		case inv.SentAt != "":
			return answer("invoicing.not_drafted", map[string]any{"reason": inv.Label() + " already covers " + start.Format("January 2006") + " and was sent"})
		case inv.DiscardedAt != "" && inv.Kind == "ads" && !asked:
			return answer("invoicing.not_drafted", map[string]any{"reason": "its draft was discarded"})
		}
		// An unsent draft for the month (or one discarded and asked for
		// again) becomes the fee.
		err := api.Tx(ctx, func(tx plugin.Querier) error {
			if _, err := tx.Exec(ctx, `UPDATE invoicing_invoices SET kind = 'ads', period_end = ?, total_cents = ?, balance_cents = ?, discarded_at = NULL, updated_at = ? WHERE id = ?`,
				end.Format(day), fee, fee, now(), inv.ID); err != nil {
				return err
			}
			return writeLines(ctx, tx, inv.ID, []Line{line})
		})
		if err != nil {
			return err
		}
		return answer("invoicing.drafted", map[string]any{"invoice_id": inv.ID, "amount": money(fee)})
	}
	inv := &Invoice{ClientID: b.ClientID, EngagementID: id, Kind: "ads", PeriodStart: start.Format(day), PeriodEnd: end.Format(day),
		CreatedBy: "Ads", Lines: []Line{line}}
	if _, err := newDraft(ctx, api, inv); err != nil {
		return err
	}
	return answer("invoicing.drafted", map[string]any{"invoice_id": inv.ID, "amount": money(inv.TotalCents)})
}
