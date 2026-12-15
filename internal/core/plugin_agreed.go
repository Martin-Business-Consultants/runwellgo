package core

import (
	"context"
	"fmt"
	"html"
	"slices"
	"strings"

	"github.com/Martin-Business-Consultants/runwellgo/internal/apierr"
	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
	"github.com/Martin-Business-Consultants/runwellgo/internal/store"
)

// agreed records a yes a plugin collected (a document the client signed)
// as the engagement's newest agreement version, sent and approved at its
// price, so the engagement is approved on the terms they signed and
// what bills it (invoicing) reads them. A fixed engagement's first is its
// whole price; later ones are change orders of their amount. A service's
// is a revision to its amount per period. Versions still waiting on the
// client are superseded by it; the approval keeps the evidence.
func (e pluginEnv) agreed(ctx context.Context, t *Tx, key string, w plugin.Agreed) (map[string]any, error) {
	a := e.a
	eng, err := a.engagementByRef(ctx, t, w.Ref)
	if err != nil {
		return nil, err
	}
	if err := a.loadItems(ctx, t, eng.Versions); err != nil {
		return nil, err
	}
	inv := apierr.Invalid{}
	w.Summary = strings.TrimSpace(w.Summary)
	if w.Summary == "" {
		inv.Add("summary", "can't be blank")
	}
	if w.AmountCents < 0 {
		inv.Add("amount_cents", "must be greater than or equal to 0")
	}
	if eng.Recurring() && !slices.Contains(AgreementCadences, w.Cadence) {
		inv.Add("cadence", "is not included in the list")
	}
	if strings.TrimSpace(w.Evidence) == "" {
		inv.Add("evidence", "can't be blank")
	}
	if err := inv.Err(); err != nil {
		return nil, err
	}
	switch {
	case eng.Closed():
		return nil, refused(eng.Ref + " is closed")
	case eng.Internal():
		return nil, refused(eng.ClientName + " is internal: its projects have no agreement")
	}

	kind := "initial"
	if eng.CurrentVersion() != nil {
		kind = "change_order"
		if eng.Recurring() {
			kind = "revision"
		}
	}
	number := 1
	for _, v := range eng.Versions {
		number = max(number, v.Number+1)
	}
	var cadence any
	if eng.Recurring() {
		cadence = w.Cadence
	}
	now := store.Now().DB()
	reason := fmt.Sprintf("<p>%s</p>", strings.ReplaceAll(html.EscapeString(w.Evidence), "\n", "<br>"))
	id, err := t.Insert(`INSERT INTO agreement_versions (engagement_id, number, kind, summary, reason, cadence, amount_cents, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		eng.ID, number, kind, w.Summary, reason, cadence, w.AmountCents, now, now)
	if err != nil {
		return nil, err
	}
	v := &AgreementVersion{ID: id, EngagementID: eng.ID, Number: number, Kind: kind, Summary: w.Summary, Reason: reason, Cadence: str(cadence), AmountCents: w.AmountCents}
	if kind != "revision" {
		// Its one item is what was signed for, at its price.
		itemID, err := t.Insert(`INSERT INTO scope_items (agreement_version_id, description, price_cents, position, created_at, updated_at) VALUES (?, ?, ?, 1, ?, ?)`,
			id, w.Summary, w.AmountCents, now, now)
		if err != nil {
			return nil, err
		}
		v.Items = []*ScopeItem{{ID: itemID, VersionID: id, Description: w.Summary, PriceCents: w.AmountCents, Position: 1}}
	}
	eng.Versions = append(eng.Versions, v)
	if err := t.sendVersion(eng, v); err != nil {
		return nil, err
	}
	contactID := w.ContactID
	if contactID != 0 {
		if n, err := store.Count(ctx, t, `SELECT count(*) FROM contacts WHERE id = ? AND client_id = ?`, contactID, eng.ClientID); err != nil {
			return nil, err
		} else if n == 0 {
			contactID = 0
		}
	}
	if err := t.decideVersion(eng, v, Decision{Decision: "approved", Method: "recorded", ContactID: contactID, ApproverName: strings.TrimSpace(w.Name),
		Evidence: strings.TrimSpace(w.Evidence), IPAddress: w.IP, UserAgent: w.UserAgent, NoWork: true}); err != nil {
		return nil, err
	}
	return map[string]any{"id": v.ID, "record": fmt.Sprintf("AgreementVersion:%d", v.ID), "number": v.Number, "kind": v.Kind,
		"amount_cents": v.AmountCents, "engagement": map[string]any{"id": eng.ID, "ref": eng.Ref}, "plugin": key}, nil
}
