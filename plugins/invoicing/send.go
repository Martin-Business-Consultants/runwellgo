package invoicing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/mail"
	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// Sending a draft: every reason it can't go is answered before anything is
// made, so a failure is "nothing happened", never half an invoice. Then it's
// posted to QuickBooks (which numbers it and gives its pay page), and Runwell
// emails the client its own invoice. QuickBooks' id is kept the moment it's
// made, so a retry after a failure later on never posts it twice.

// contact is who an invoice goes to.
type contact struct {
	ID          int64
	Name, Email string
}

// contacts are a client's contacts with an email address, those who can
// approve first.
func contacts(ctx context.Context, api *plugin.API, clientID int64) ([]contact, error) {
	list, err := api.Records(ctx, plugin.Query{Type: "Contact", ClientID: clientID, Limit: 200})
	if err != nil {
		return nil, err
	}
	var approvers, rest []contact
	for _, c := range list {
		email := str(c["email"])
		if email == "" {
			continue
		}
		id, _ := num(c["id"])
		ct := contact{ID: id, Name: str(c["name"]), Email: email}
		if b, _ := c["can_approve"].(bool); b {
			approvers = append(approvers, ct)
		} else {
			rest = append(rest, ct)
		}
	}
	return append(approvers, rest...), nil
}

// customerRow is a client's link to QuickBooks and who their invoices go to.
type customerRow struct {
	QboID, DisplayName string
	ContactID          int64
}

func customerFor(ctx context.Context, api *plugin.API, clientID int64) (customerRow, error) {
	var c customerRow
	err := api.QueryRow(ctx, `SELECT COALESCE(qbo_id, ''), COALESCE(display_name, ''), COALESCE(contact_id, 0) FROM invoicing_customers WHERE client_id = ?`, clientID).
		Scan(&c.QboID, &c.DisplayName, &c.ContactID)
	if errors.Is(err, sql.ErrNoRows) {
		return c, nil
	}
	return c, err
}

func saveCustomer(ctx context.Context, api *plugin.API, clientID int64, c customerRow) error {
	_, err := api.Exec(ctx, `INSERT INTO invoicing_customers (client_id, qbo_id, display_name, contact_id, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (client_id) DO UPDATE SET qbo_id = excluded.qbo_id, display_name = excluded.display_name, contact_id = excluded.contact_id, updated_at = excluded.updated_at`,
		clientID, nullStr(c.QboID), nullStr(c.DisplayName), nullID(c.ContactID), now())
	return err
}

// recipient is who an invoice goes to: its own contact, the client's
// billing contact, or their first contact with an address (approvers first).
func recipient(ctx context.Context, api *plugin.API, inv *Invoice) (contact, error) {
	list, err := contacts(ctx, api, inv.ClientID)
	if err != nil {
		return contact{}, err
	}
	cust, err := customerFor(ctx, api, inv.ClientID)
	if err != nil {
		return contact{}, err
	}
	for _, want := range []int64{inv.ContactID, cust.ContactID} {
		for _, c := range list {
			if want != 0 && c.ID == want {
				return c, nil
			}
		}
	}
	if len(list) > 0 {
		return list[0], nil
	}
	return contact{}, nil
}

func clientName(ctx context.Context, api *plugin.API, id int64) string {
	if c, err := api.Record(ctx, fmt.Sprintf("Client:%d", id)); err == nil {
		return str(c["name"])
	}
	return ""
}

// linkCustomer is the client's QuickBooks customer: the one linked, else the
// one with exactly their name (linked from now on), else one made for them.
func linkCustomer(ctx context.Context, api *plugin.API, q *qbo, clientID int64, to contact) (string, error) {
	cust, err := customerFor(ctx, api, clientID)
	if err != nil || cust.QboID != "" {
		return cust.QboID, err
	}
	name := clientName(ctx, api, clientID)
	if name == "" {
		return "", notFound("that client")
	}
	found, err := q.customerNamed(ctx, name)
	if err != nil {
		return "", err
	}
	if found == nil {
		payload := map[string]any{"DisplayName": name, "CompanyName": name}
		if to.Email != "" {
			payload["PrimaryEmailAddr"] = map[string]any{"Address": to.Email}
		}
		if found, err = q.createCustomer(ctx, payload); err != nil {
			return "", err
		}
	}
	cust.QboID, cust.DisplayName = str(found["Id"]), str(found["DisplayName"])
	return cust.QboID, saveCustomer(ctx, api, clientID, cust)
}

// sendBlocker is why a draft can't be sent, or "".
func sendBlocker(inv *Invoice, conn *Connection, to contact) string {
	switch {
	case !inv.draft():
		return "It’s been sent already."
	case len(inv.Lines) == 0 || inv.TotalCents <= 0:
		return "It has nothing to bill: add a line with an amount."
	case to.Email == "":
		return "Nobody to send it to: add a contact with an email address to the client, or choose one on the invoice."
	}
	if b := conn.blocker(); b != "" {
		return "It can’t go yet: " + b + "."
	}
	return ""
}

// sendInvoice posts a draft to QuickBooks and emails it to its contact.
func sendInvoice(ctx context.Context, api *plugin.API, inv *Invoice, by string) error {
	conn, err := loadConnection(ctx, api)
	if err != nil {
		return err
	}
	to, err := recipient(ctx, api, inv)
	if err != nil {
		return err
	}
	if b := sendBlocker(inv, conn, to); b != "" {
		return refused(b)
	}
	fail := func(err error) error {
		_, _ = api.Exec(ctx, `UPDATE invoicing_invoices SET last_error = ?, updated_at = ? WHERE id = ?`, err.Error(), now(), inv.ID)
		return refused(err.Error())
	}
	q := conn.client(api)
	if inv.QboID == "" {
		customer, err := linkCustomer(ctx, api, q, inv.ClientID, to)
		if err != nil {
			return fail(err)
		}
		lines := make([]any, 0, len(inv.Lines))
		for _, l := range inv.Lines {
			lines = append(lines, q.line(l.Description, l.AmountCents))
		}
		payload := map[string]any{
			"CustomerRef": map[string]any{"value": customer}, "TxnDate": today(ctx, api).Format(day), "DueDate": inv.DueOn, "Line": lines,
			"BillEmail": map[string]any{"Address": to.Email}, "AllowOnlineACHPayment": true, "AllowOnlineCreditCardPayment": true,
			"PrivateNote": fmt.Sprintf("Runwell invoice %d", inv.ID),
		}
		if inv.Memo != "" {
			payload["CustomerMemo"] = map[string]any{"value": inv.Memo}
		}
		created, err := q.createInvoice(ctx, payload)
		if err != nil {
			return fail(err)
		}
		inv.QboID = str(created["Id"])
		inv.Number = str(created["DocNumber"])
		if _, err := api.Exec(ctx, `UPDATE invoicing_invoices SET qbo_id = ?, number = ?, updated_at = ? WHERE id = ?`, inv.QboID, nullStr(inv.Number), now(), inv.ID); err != nil {
			return err
		}
	}
	// Read back for its number and pay link (asked for by name).
	if full, err := q.invoice(ctx, inv.QboID); err == nil && full != nil {
		if n := str(full["DocNumber"]); n != "" {
			inv.Number = n
		}
		inv.PaymentLink = str(full["InvoiceLink"])
		inv.TotalCents = cents(full["TotalAmt"])
		inv.BalanceCents = cents(full["Balance"])
	} else {
		inv.BalanceCents = inv.TotalCents
	}
	inv.SentAt, inv.SentTo, inv.SentBy, inv.ContactID, inv.IssuedOn = now(), to.Email, by, to.ID, today(ctx, api).Format(day)
	if _, err := api.Exec(ctx, `UPDATE invoicing_invoices SET number = ?, payment_link = ?, total_cents = ?, balance_cents = ?, sent_at = ?, sent_to = ?, sent_by = ?,
		contact_id = ?, issued_on = ?, last_error = NULL, updated_at = ? WHERE id = ?`,
		nullStr(inv.Number), nullStr(inv.PaymentLink), inv.TotalCents, inv.BalanceCents, inv.SentAt, inv.SentTo, inv.SentBy, nullID(inv.ContactID), inv.IssuedOn, now(), inv.ID); err != nil {
		return err
	}
	record := fmt.Sprintf("Client:%d", inv.ClientID)
	if inv.EngagementID != 0 {
		record = fmt.Sprintf("Engagement:%d", inv.EngagementID)
	}
	_, _ = api.RecordEvent(ctx, plugin.Event{Record: record, Kind: "invoicing.sent",
		Payload: map[string]any{"invoice_id": inv.ID, "number": inv.Number, "amount": money(inv.TotalCents), "to": to.Name}})
	if err := emailInvoice(ctx, api, inv, to); err != nil {
		// It's in the books and marked sent; the email can go again.
		_, _ = api.Exec(ctx, `UPDATE invoicing_invoices SET last_error = ?, updated_at = ? WHERE id = ?`, "Posted to QuickBooks, but the email didn’t go: "+err.Error(), now(), inv.ID)
		return refused("It’s in QuickBooks as invoice " + inv.Number + ", but the email didn’t go: " + err.Error() + ". Send the email again from the invoice.")
	}
	return nil
}

// ---- the email -----------------------------------------------------------------------

// publicURL is the invoice's page, for anyone holding its link.
func publicURL(site plugin.Site, inv *Invoice) string {
	return strings.TrimRight(site.URL, "/") + "/i/" + inv.Token
}

func firstWord(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return s
}

// longDate is 2026-12-29 as Dec 29, 2026.
func longDate(ymd string) string {
	if t, err := time.Parse(day, ymd); err == nil {
		return t.Format("Jan 2, 2006")
	}
	return ymd
}

// emailInvoice sends the client their invoice: what it's for, how much and by
// when, a Pay button (QuickBooks' pay page) and a link to the invoice itself.
func emailInvoice(ctx context.Context, api *plugin.API, inv *Invoice, to contact) error {
	site, err := api.Site(ctx)
	if err != nil {
		return err
	}
	s, err := loadSettings(ctx, api)
	if err != nil {
		return err
	}
	brand := site.Name
	if brand == "" {
		brand = "Runwell"
	}
	view := publicURL(site, inv)
	amount := money(inv.BalanceCents)
	if inv.BalanceCents <= 0 {
		amount = money(inv.TotalCents)
	}
	subject := fmt.Sprintf("%s from %s: %s due %s", inv.Label(), brand, amount, longDate(inv.DueOn))
	hi := "Hi"
	if n := firstWord(to.Name); n != "" {
		hi += " " + n
	}
	esc := html.EscapeString
	const ink, slate, line, indigo = "#1B1E2E", "#5B6175", "#E4E5EA", "#5D63CD"

	var text strings.Builder
	fmt.Fprintf(&text, "%s,\n\nHere’s %s from %s for %s, due %s.\n\n", hi, strings.ToLower(inv.Label()[:1])+inv.Label()[1:], brand, amount, longDate(inv.DueOn))
	for _, l := range inv.Lines {
		fmt.Fprintf(&text, "  %s  %s\n", l.Description, money(l.AmountCents))
	}
	fmt.Fprintf(&text, "\nTotal: %s\n\n", money(inv.TotalCents))
	if inv.PaymentLink != "" {
		fmt.Fprintf(&text, "Pay online: %s\n", inv.PaymentLink)
	}
	fmt.Fprintf(&text, "View or print it: %s\n", view)
	if s.Footer != "" {
		fmt.Fprintf(&text, "\n%s\n", s.Footer)
	}
	fmt.Fprintf(&text, "\nThank you,\n%s\n", brand)

	var rows strings.Builder
	for _, l := range inv.Lines {
		rows.WriteString(`<tr><td style="padding:10px 0;border-bottom:1px solid ` + line + `;color:` + ink + `;font-size:14px;">` + esc(l.Description) + `</td>` +
			`<td style="padding:10px 0 10px 16px;border-bottom:1px solid ` + line + `;color:` + ink + `;font-size:14px;text-align:right;white-space:nowrap;font-variant-numeric:tabular-nums;">` + esc(money(l.AmountCents)) + `</td></tr>`)
	}
	button := func(href, label string, primary bool) string {
		bg, fg, border := indigo, "#ffffff", indigo
		if !primary {
			bg, fg, border = "#ffffff", ink, line
		}
		return `<td style="padding:0 8px 8px 0;"><a href="` + esc(href) + `" style="display:inline-block;padding:12px 22px;border-radius:8px;border:1px solid ` + border + `;background:` + bg + `;color:` + fg + `;font-size:15px;font-weight:600;text-decoration:none;">` + esc(label) + `</a></td>`
	}
	buttons := ""
	if inv.PaymentLink != "" && inv.BalanceCents > 0 {
		buttons += button(inv.PaymentLink, "Pay "+amount, true)
		buttons += button(view, "View invoice", false)
	} else {
		buttons += button(view, "View invoice", true)
	}
	footer := ""
	if s.Footer != "" {
		footer = `<p style="color:` + slate + `;font-size:13px;line-height:1.5;margin:16px 0 0;white-space:pre-line;">` + esc(s.Footer) + `</p>`
	}
	body := `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"></head>` +
		`<body style="margin:0;padding:0;background:#F5F6FA;font-family:Manrope,-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">` +
		`<div style="display:none;max-height:0;overflow:hidden;">` + esc(amount+" due "+longDate(inv.DueOn)) + `</div>` +
		`<div style="max-width:560px;margin:0 auto;padding:32px 20px;">` +
		`<p style="color:` + ink + `;font-size:15px;font-weight:700;margin:0 0 20px;">` + esc(brand) + `</p>` +
		`<div style="background:#ffffff;border:1px solid ` + line + `;border-radius:12px;padding:28px;">` +
		`<p style="color:` + slate + `;font-size:14px;margin:0 0 4px;">` + esc(inv.Label()) + `</p>` +
		`<p style="color:` + ink + `;font-size:30px;font-weight:700;letter-spacing:-0.01em;margin:0;font-variant-numeric:tabular-nums;">` + esc(amount) + `</p>` +
		`<p style="color:` + slate + `;font-size:14px;margin:4px 0 24px;">Due ` + esc(longDate(inv.DueOn)) + `</p>` +
		`<p style="color:` + ink + `;font-size:15px;line-height:1.5;margin:0 0 16px;">` + esc(hi) + `, here’s your invoice. Thank you!</p>` +
		`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="border-collapse:collapse;margin:0 0 8px;">` + rows.String() +
		`<tr><td style="padding:12px 0 0;color:` + ink + `;font-size:15px;font-weight:700;">Total</td><td style="padding:12px 0 0 16px;color:` + ink + `;font-size:15px;font-weight:700;text-align:right;font-variant-numeric:tabular-nums;">` + esc(money(inv.TotalCents)) + `</td></tr></table>` +
		`<table role="presentation" cellpadding="0" cellspacing="0" border="0" style="margin:24px 0 0;"><tr>` + buttons + `</tr></table>` +
		footer + `</div>` +
		`<p style="color:` + slate + `;font-size:12px;line-height:1.5;margin:16px 0 0;">Questions? Reply to this email.</p></div></body></html>`

	m := mail.Message{To: []string{to.Email}, Subject: subject, Text: text.String(), HTML: body, ReplyTo: s.ReplyTo}
	return api.Mail(ctx, m)
}

// ---- payments, from QuickBooks ------------------------------------------------------------

// syncPayments reads each sent, unpaid invoice back from QuickBooks: its
// balance (paid, partly paid), its pay link, and whether it was voided or
// deleted there (Task "sync", hourly; Sync now).
func syncPayments(ctx context.Context, api *plugin.API) error {
	conn, err := loadConnection(ctx, api)
	if err != nil || !conn.connected() || conn.refreshExpired() {
		return err
	}
	open, err := invoices(ctx, api, `sent_at IS NOT NULL AND qbo_id IS NOT NULL AND voided_at IS NULL AND (balance_cents > 0 OR payment_link IS NULL) ORDER BY id`)
	if err != nil {
		return err
	}
	q := conn.client(api)
	for start := 0; start < len(open); start += 100 {
		batch := open[start:min(start+100, len(open))]
		ids := make([]string, len(batch))
		for i, inv := range batch {
			ids[i] = "'" + escape(inv.QboID) + "'"
		}
		found, err := q.query(ctx, "Invoice", "Id IN ("+strings.Join(ids, ", ")+")")
		if err != nil {
			conn.LastError = err.Error()
			_ = conn.save(ctx, api)
			return err
		}
		byID := map[string]map[string]any{}
		for _, f := range found {
			byID[str(f["Id"])] = f
		}
		for _, inv := range batch {
			if err := mirror(ctx, api, q, inv, byID[inv.QboID]); err != nil {
				api.Log(fmt.Sprintf("syncing invoice %d: %v", inv.ID, err))
			}
		}
	}
	conn.LastSyncedAt, conn.LastError = now(), ""
	return conn.save(ctx, api)
}

// mirror brings one invoice into step with QuickBooks' copy (nil: deleted there).
func mirror(ctx context.Context, api *plugin.API, q *qbo, inv *Invoice, f map[string]any) error {
	at := now()
	if f == nil || strings.HasPrefix(str(f["PrivateNote"]), "Voided") {
		_, err := api.Exec(ctx, `UPDATE invoicing_invoices SET voided_at = ?, balance_cents = 0, updated_at = ? WHERE id = ?`, at, at, inv.ID)
		return err
	}
	balance := cents(f["Balance"])
	link := inv.PaymentLink
	if link == "" && balance > 0 {
		// The query doesn't carry the pay link; one read does.
		if full, err := q.invoice(ctx, inv.QboID); err == nil && full != nil {
			link = str(full["InvoiceLink"])
		}
	}
	paidAt := inv.PaidAt
	if balance <= 0 && paidAt == "" {
		paidAt = at
	}
	if _, err := api.Exec(ctx, `UPDATE invoicing_invoices SET balance_cents = ?, total_cents = ?, number = COALESCE(?, number), payment_link = ?, paid_at = ?, updated_at = ? WHERE id = ?`,
		balance, cents(f["TotalAmt"]), nullStr(str(f["DocNumber"])), nullStr(link), nullStr(paidAt), at, inv.ID); err != nil {
		return err
	}
	if inv.PaidAt == "" && paidAt != "" {
		record := fmt.Sprintf("Client:%d", inv.ClientID)
		if inv.EngagementID != 0 {
			record = fmt.Sprintf("Engagement:%d", inv.EngagementID)
		}
		_, _ = api.RecordEvent(ctx, plugin.Event{Record: record, Kind: "invoicing.paid",
			Payload: map[string]any{"invoice_id": inv.ID, "number": inv.Number, "amount": money(inv.TotalCents)}})
	}
	return nil
}
