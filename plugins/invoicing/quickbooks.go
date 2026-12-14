package invoicing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// The install's connection to one QuickBooks company (Quickbooks::Connection),
// in two halves that arrive at different times: the credentials of the
// install's own Intuit app, pasted into Settings › Invoicing, then after
// Intuit's consent screen the tokens and the realm id that say which company
// file this is. The secret and the tokens are sealed with the install's key.

const (
	authorizeURL = "https://appcenter.intuit.com/connect/oauth2"
	tokenURL     = "https://" + intuitTokens + "/oauth2/v1/tokens/bearer"
	revokeURL    = "https://" + intuitRevoke + "/v2/oauth2/tokens/revoke"
	oauthScope   = "com.intuit.quickbooks.accounting"
	minorVersion = "75"
	// Intuit's access tokens last an hour: refresh early, so a call that
	// starts at 59 minutes doesn't fail at 61.
	refreshMargin = 5 * time.Minute
)

// Connection is the QuickBooks connection as stored (its sealed values sealed).
type Connection struct {
	Environment      string `json:"environment"` // production or sandbox
	ClientID         string `json:"client_id"`
	ClientSecret     string `json:"client_secret"` // sealed
	RealmID          string `json:"realm_id"`
	CompanyName      string `json:"company_name"`
	AccessToken      string `json:"access_token"`  // sealed
	RefreshToken     string `json:"refresh_token"` // sealed
	AccessExpiresAt  string `json:"access_expires_at"`
	RefreshExpiresAt string `json:"refresh_expires_at"`
	OAuthState       string `json:"oauth_state"`
	ItemID           string `json:"item_id"`
	ItemName         string `json:"item_name"`
	ConnectedAt      string `json:"connected_at"`
	LastError        string `json:"last_error"`
	LastSyncedAt     string `json:"last_synced_at"`
}

func loadConnection(ctx context.Context, api *plugin.API) (*Connection, error) {
	c := &Connection{Environment: "production"}
	return c, readSetting(ctx, api, "quickbooks", c)
}

func (c *Connection) save(ctx context.Context, api *plugin.API) error {
	return writeSetting(ctx, api, "quickbooks", c)
}

func (c *Connection) configured() bool { return c.ClientID != "" && c.ClientSecret != "" }
func (c *Connection) connected() bool {
	return c.configured() && c.RealmID != "" && c.RefreshToken != ""
}

func (c *Connection) refreshExpired() bool {
	t, err := time.Parse(time.RFC3339, c.RefreshExpiresAt)
	return err == nil && !t.After(time.Now())
}

// blocker is why it can't invoice, in words, or "" when it can.
func (c *Connection) blocker() string {
	switch {
	case !c.configured():
		return "QuickBooks isn’t set up: an owner adds the Intuit app’s keys in Settings › Invoicing"
	case !c.connected():
		return "QuickBooks isn’t connected: an owner connects it in Settings › Invoicing"
	case c.refreshExpired():
		return "QuickBooks needs reconnecting in Settings › Invoicing: its sign-in has expired"
	case c.ItemID == "":
		return "no QuickBooks product or service is chosen for invoice lines (Settings › Invoicing)"
	}
	return ""
}

// apiHost is the company's API: pointing production keys at the sandbox
// answers with a confusing 401.
func (c *Connection) apiHost() string {
	if c.Environment == "sandbox" {
		return qboSandbox
	}
	return qboProduction
}

// redirectURI is where Intuit sends the browser back, which must be
// registered on the Intuit app exactly as this.
func redirectURI(ctx context.Context, api *plugin.API) (string, error) {
	site, err := api.Site(ctx)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(site.URL, "/") + "/api/x/" + Key + "/quickbooks/callback", nil
}

// ---- OAuth -----------------------------------------------------------------------

// authorizeURL starts the consent screen. The state is a nonce checked on the
// way back: without it, anyone could hand a signed-in owner a callback URL
// and attach their own QuickBooks company to this Runwell.
func (c *Connection) authorizeURL(redirect string) string {
	c.OAuthState = token()
	q := url.Values{"client_id": {c.ClientID}, "response_type": {"code"}, "scope": {oauthScope}, "redirect_uri": {redirect}, "state": {c.OAuthState}}
	return authorizeURL + "?" + q.Encode()
}

type tokenPayload struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	ExpiresIn        int64  `json:"expires_in"`
	RefreshExpiresIn int64  `json:"x_refresh_token_expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func (c *Connection) tokenRequest(ctx context.Context, api *plugin.API, form url.Values) (*tokenPayload, error) {
	secret, err := api.Unseal(c.ClientSecret)
	if err != nil {
		return nil, errors.New("the Intuit client secret can't be read: save it again in Settings › Invoicing")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(c.ClientID, secret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := api.HTTP().Do(req)
	if err != nil {
		return nil, fmt.Errorf("couldn't reach Intuit: %w", err)
	}
	defer res.Body.Close()
	var p tokenPayload
	_ = json.NewDecoder(res.Body).Decode(&p)
	if res.StatusCode >= 300 || p.AccessToken == "" {
		msg := p.ErrorDescription
		if msg == "" {
			msg = p.Error
		}
		return nil, fmt.Errorf("intuit refused the token request (%d): %s", res.StatusCode, msg)
	}
	return &p, nil
}

// storeTokens keeps a token answer. The refresh token ROTATES on every use,
// so the new one must be saved or the connection dies at the next refresh.
func (c *Connection) storeTokens(api *plugin.API, p *tokenPayload) error {
	access, err := api.Seal(p.AccessToken)
	if err != nil {
		return err
	}
	c.AccessToken = access
	if p.RefreshToken != "" {
		if c.RefreshToken, err = api.Seal(p.RefreshToken); err != nil {
			return err
		}
	}
	c.AccessExpiresAt = time.Now().Add(time.Duration(p.ExpiresIn) * time.Second).UTC().Format(time.RFC3339)
	if p.RefreshExpiresIn > 0 {
		c.RefreshExpiresAt = time.Now().Add(time.Duration(p.RefreshExpiresIn) * time.Second).UTC().Format(time.RFC3339)
	}
	c.LastError = ""
	return nil
}

// accessToken is a live access token, refreshed (and saved) when it's about
// to run out.
func (c *Connection) accessToken(ctx context.Context, api *plugin.API) (string, error) {
	if t, err := time.Parse(time.RFC3339, c.AccessExpiresAt); err == nil && time.Until(t) > refreshMargin {
		return api.Unseal(c.AccessToken)
	}
	if c.refreshExpired() {
		return "", errors.New("QuickBooks needs reconnecting: its sign-in has expired")
	}
	refresh, err := api.Unseal(c.RefreshToken)
	if err != nil {
		return "", errors.New("QuickBooks needs reconnecting: its sign-in can't be read")
	}
	p, err := c.tokenRequest(ctx, api, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
	if err != nil {
		return "", err
	}
	if err := c.storeTokens(api, p); err != nil {
		return "", err
	}
	if err := c.save(ctx, api); err != nil {
		return "", err
	}
	return p.AccessToken, nil
}

// revoke tells Intuit to forget the tokens. Best effort: Intuit refusing
// mustn't stop someone disconnecting here.
func (c *Connection) revoke(ctx context.Context, api *plugin.API) {
	refresh, err := api.Unseal(c.RefreshToken)
	secret, err2 := api.Unseal(c.ClientSecret)
	if err != nil || err2 != nil || refresh == "" {
		return
	}
	b, _ := json.Marshal(map[string]string{"token": refresh})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, revokeURL, bytes.NewReader(b))
	if err != nil {
		return
	}
	req.SetBasicAuth(c.ClientID, secret)
	req.Header.Set("Content-Type", "application/json")
	if res, err := api.HTTP().Do(req); err == nil {
		res.Body.Close()
	}
}

// ---- the accounting API ------------------------------------------------------------
//
// As much of QuickBooks Online as invoicing uses. The writes are two, each a
// named method: create a customer, create an invoice. Nothing deletes or
// voids, and nothing touches a payment.

type qbo struct {
	c   *Connection
	api *plugin.API
}

func (c *Connection) client(api *plugin.API) *qbo { return &qbo{c: c, api: api} }

func (q *qbo) do(ctx context.Context, method, path string, query url.Values, payload any) (map[string]any, error) {
	tok, err := q.c.accessToken(ctx, q.api)
	if err != nil {
		return nil, err
	}
	if query == nil {
		query = url.Values{}
	}
	query.Set("minorversion", minorVersion)
	u := "https://" + q.c.apiHost() + "/v3/company/" + url.PathEscape(q.c.RealmID) + path + "?" + query.Encode()
	var rd io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := q.api.HTTP().Do(req)
	if err != nil {
		return nil, fmt.Errorf("couldn't reach QuickBooks: %w", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	if res.StatusCode >= 300 {
		if fault, ok := out["Fault"].(map[string]any); ok {
			if list, ok := fault["Error"].([]any); ok && len(list) > 0 {
				if e, ok := list[0].(map[string]any); ok {
					return nil, fmt.Errorf("QuickBooks said: %s. %s", str(e["Message"]), str(e["Detail"]))
				}
			}
		}
		return nil, fmt.Errorf("QuickBooks answered %d", res.StatusCode)
	}
	return out, nil
}

// query runs QuickBooks' SQL-ish query, paged (Intuit caps a page at 1000).
func (q *qbo) query(ctx context.Context, entity, where string) ([]map[string]any, error) {
	var out []map[string]any
	const size = 200
	for start := 1; ; start += size {
		stmt := "SELECT * FROM " + entity
		if where != "" {
			stmt += " WHERE " + where
		}
		stmt += fmt.Sprintf(" STARTPOSITION %d MAXRESULTS %d", start, size)
		res, err := q.do(ctx, http.MethodGet, "/query", url.Values{"query": {stmt}}, nil)
		if err != nil {
			return nil, err
		}
		page, _ := res["QueryResponse"].(map[string]any)[entity].([]any)
		for _, p := range page {
			if m, ok := p.(map[string]any); ok {
				out = append(out, m)
			}
		}
		if len(page) < size {
			return out, nil
		}
	}
}

// escape quotes a value for a query.
func escape(s string) string { return strings.ReplaceAll(s, "'", `\'`) }

func (q *qbo) company(ctx context.Context) (map[string]any, error) {
	res, err := q.do(ctx, http.MethodGet, "/companyinfo/"+url.PathEscape(q.c.RealmID), nil, nil)
	if err != nil {
		return nil, err
	}
	m, _ := res["CompanyInfo"].(map[string]any)
	return m, nil
}

// items are the products and services invoice lines can stand on.
func (q *qbo) items(ctx context.Context) ([]map[string]any, error) {
	return q.query(ctx, "Item", "Active = true AND Type IN ('Service', 'NonInventory')")
}

// customerNamed is the active customer with exactly this display name, or nil.
func (q *qbo) customerNamed(ctx context.Context, name string) (map[string]any, error) {
	list, err := q.query(ctx, "Customer", "DisplayName = '"+escape(name)+"'")
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

func (q *qbo) createCustomer(ctx context.Context, payload map[string]any) (map[string]any, error) {
	res, err := q.do(ctx, http.MethodPost, "/customer", nil, payload)
	if err != nil {
		return nil, err
	}
	m, _ := res["Customer"].(map[string]any)
	return m, nil
}

func (q *qbo) createInvoice(ctx context.Context, payload map[string]any) (map[string]any, error) {
	res, err := q.do(ctx, http.MethodPost, "/invoice", nil, payload)
	if err != nil {
		return nil, err
	}
	m, _ := res["Invoice"].(map[string]any)
	return m, nil
}

// invoice reads one back. The hosted pay link (InvoiceLink) comes only when
// asked for by name, and only when the company has QuickBooks Payments on.
func (q *qbo) invoice(ctx context.Context, id string) (map[string]any, error) {
	res, err := q.do(ctx, http.MethodGet, "/invoice/"+url.PathEscape(id), url.Values{"include": {"invoiceLink"}}, nil)
	if err != nil {
		return nil, err
	}
	m, _ := res["Invoice"].(map[string]any)
	return m, nil
}

// line is one of an invoice's lines as QuickBooks takes them: in dollars, on
// the chosen item, keeping its own words.
func (q *qbo) line(description string, cents int64) map[string]any {
	if len(description) > 4000 {
		description = description[:4000]
	}
	return map[string]any{
		"DetailType": "SalesItemLineDetail", "Amount": dollars(cents), "Description": description,
		"SalesItemLineDetail": map[string]any{"ItemRef": map[string]any{"value": q.c.ItemID}},
	}
}

func dollars(cents int64) float64 { return float64(cents) / 100 }

// cents reads a QuickBooks amount (a JSON number, or text).
func cents(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(math.Round(x * 100))
	case string:
		f, _ := strconv.ParseFloat(x, 64)
		return int64(math.Round(f * 100))
	}
	return 0
}
