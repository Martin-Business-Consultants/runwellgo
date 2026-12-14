package invoicing

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// Settings › Invoicing: the QuickBooks connection (the Intuit app's keys,
// then Connect, Intuit's consent screen and back), the product or service
// behind every line, and how invoices are made: payment terms, the day a
// service's invoice is drafted, a reply-to address and a footer.

func settingsJSON(ctx context.Context, api *plugin.API) (map[string]any, error) {
	conn, err := loadConnection(ctx, api)
	if err != nil {
		return nil, err
	}
	s, err := loadSettings(ctx, api)
	if err != nil {
		return nil, err
	}
	redirect, err := redirectURI(ctx, api)
	if err != nil {
		return nil, err
	}
	state := "not_set_up"
	switch {
	case conn.connected() && conn.refreshExpired():
		state = "expired"
	case conn.connected():
		state = "connected"
	case conn.configured():
		state = "ready_to_connect"
	}
	return map[string]any{
		"quickbooks": map[string]any{
			"state": state, "environment": conn.Environment, "client_id": nullStr(conn.ClientID), "has_secret": conn.ClientSecret != "",
			"company_name": nullStr(conn.CompanyName), "realm_id": nullStr(conn.RealmID), "connected_at": nullStr(conn.ConnectedAt),
			"item_id": nullStr(conn.ItemID), "item_name": nullStr(conn.ItemName), "last_synced_at": nullStr(conn.LastSyncedAt),
			"last_error": nullStr(conn.LastError), "redirect_uri": redirect, "blocker": nullStr(conn.blocker()),
		},
		"invoices": s,
	}, nil
}

var showSettings = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	return settingsJSON(ctx, api)
})

var saveSettings = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	in, err := body(req, "")
	if err != nil {
		return nil, err
	}
	if raw, ok := in["invoices"].(map[string]any); ok {
		s, err := loadSettings(ctx, api)
		if err != nil {
			return nil, err
		}
		if v, ok := num(raw["terms_days"]); ok {
			if v < 0 || v > 120 {
				return nil, invalid("terms_days", "must be between 0 and 120 days")
			}
			s.TermsDays = int(v)
		}
		if v, ok := num(raw["invoice_day"]); ok {
			if v < 1 || v > 28 {
				return nil, invalid("invoice_day", "must be a day from 1 to 28")
			}
			s.InvoiceDay = int(v)
		}
		if v, ok := raw["reply_to"]; ok {
			email := str(v)
			if email != "" && !strings.Contains(email, "@") {
				return nil, invalid("reply_to", "isn’t an email address")
			}
			s.ReplyTo = email
		}
		if v, ok := raw["footer"]; ok {
			s.Footer = strings.TrimSpace(str(v))
			if len(s.Footer) > 1000 {
				return nil, invalid("footer", "is too long (1,000 characters at most)")
			}
		}
		s.normalize()
		if err := writeSetting(ctx, api, "invoices", s); err != nil {
			return nil, err
		}
	}
	if raw, ok := in["quickbooks"].(map[string]any); ok {
		conn, err := loadConnection(ctx, api)
		if err != nil {
			return nil, err
		}
		if v, ok := raw["environment"]; ok {
			env := str(v)
			if env != "production" && env != "sandbox" {
				return nil, invalid("environment", "must be production or sandbox")
			}
			if env != conn.Environment && conn.connected() {
				return nil, refused("Disconnect QuickBooks before switching between production and the sandbox.")
			}
			conn.Environment = env
		}
		if v, ok := raw["client_id"]; ok {
			conn.ClientID = str(v)
		}
		if v := str(raw["client_secret"]); v != "" {
			if conn.ClientSecret, err = api.Seal(v); err != nil {
				return nil, err
			}
		}
		if v, ok := raw["item_id"]; ok {
			conn.ItemID, conn.ItemName = str(v), str(raw["item_name"])
		}
		if err := conn.save(ctx, api); err != nil {
			return nil, err
		}
	}
	out, err := settingsJSON(ctx, api)
	if err != nil {
		return nil, err
	}
	out["summary"] = "Saved."
	return out, nil
})

// connect answers the address of Intuit's consent screen, for the browser to go to.
var connect = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	conn, err := loadConnection(ctx, api)
	if err != nil {
		return nil, err
	}
	if !conn.configured() {
		return nil, refused("Add the Intuit app’s client id and secret first.")
	}
	redirect, err := redirectURI(ctx, api)
	if err != nil {
		return nil, err
	}
	u := conn.authorizeURL(redirect)
	if err := conn.save(ctx, api); err != nil {
		return nil, err
	}
	return map[string]any{"url": u}, nil
})

// back is a redirect to Settings › Invoicing with a notice or an alert.
func back(key, msg string) *plugin.Response {
	return &plugin.Response{Status: http.StatusFound, Headers: map[string]string{"Location": "/settings/invoicing?" + url.Values{key: {msg}}.Encode()}}
}

// callback is where Intuit sends the browser back with a code and the
// company's realm id.
var callback = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	conn, err := loadConnection(ctx, api)
	if err != nil {
		return nil, err
	}
	if e := req.Query.Get("error"); e != "" {
		return back("alert", "QuickBooks wasn’t connected: "+e+"."), nil
	}
	state, code, realm := req.Query.Get("state"), req.Query.Get("code"), req.Query.Get("realmId")
	if conn.OAuthState == "" || state != conn.OAuthState || code == "" || realm == "" {
		return back("alert", "That QuickBooks sign-in didn’t come from here, or it expired. Press Connect again."), nil
	}
	redirect, err := redirectURI(ctx, api)
	if err != nil {
		return nil, err
	}
	p, err := conn.tokenRequest(ctx, api, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}})
	if err != nil {
		return back("alert", "QuickBooks wasn’t connected: "+err.Error()+"."), nil
	}
	if conn.RealmID != "" && conn.RealmID != realm {
		// Another company: what was linked to the old one no longer holds.
		if _, err := api.Exec(ctx, `UPDATE invoicing_customers SET qbo_id = NULL, display_name = NULL`); err != nil {
			return nil, err
		}
		conn.ItemID, conn.ItemName = "", ""
	}
	conn.RealmID, conn.OAuthState, conn.ConnectedAt = realm, "", now()
	if err := conn.storeTokens(api, p); err != nil {
		return nil, err
	}
	if err := conn.save(ctx, api); err != nil {
		return nil, err
	}
	if info, err := conn.client(api).company(ctx); err == nil && info != nil {
		conn.CompanyName = str(info["CompanyName"])
		_ = conn.save(ctx, api)
	}
	name := conn.CompanyName
	if name == "" {
		name = "QuickBooks"
	}
	return back("notice", fmt.Sprintf("Connected to %s. Choose the product or service invoice lines go on.", name)), nil
})

var disconnect = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	conn, err := loadConnection(ctx, api)
	if err != nil {
		return nil, err
	}
	conn.revoke(ctx, api)
	conn.RealmID, conn.CompanyName, conn.AccessToken, conn.RefreshToken = "", "", "", ""
	conn.AccessExpiresAt, conn.RefreshExpiresAt, conn.ConnectedAt, conn.OAuthState, conn.LastError = "", "", "", "", ""
	if err := conn.save(ctx, api); err != nil {
		return nil, err
	}
	out, err := settingsJSON(ctx, api)
	if err != nil {
		return nil, err
	}
	out["summary"] = "Disconnected QuickBooks. Invoices already sent stay in QuickBooks."
	return out, nil
})

// items are the products and services to choose from for invoice lines.
var items = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	conn, err := loadConnection(ctx, api)
	if err != nil {
		return nil, err
	}
	if !conn.connected() {
		return nil, refused("Connect QuickBooks first.")
	}
	list, err := conn.client(api).items(ctx)
	if err != nil {
		return nil, refused(err.Error())
	}
	out := make([]map[string]any, 0, len(list))
	for _, it := range list {
		out = append(out, map[string]any{"id": str(it["Id"]), "name": str(it["FullyQualifiedName"]), "type": str(it["Type"])})
	}
	return map[string]any{"items": out}, nil
})

var syncNow = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	if err := api.Background("sync", func(ctx context.Context, api *plugin.API) {
		if err := syncPayments(ctx, api); err != nil {
			api.Log("sync: " + err.Error())
		}
	}); err != nil {
		return nil, refused(err.Error())
	}
	return map[string]any{"summary": "Checking QuickBooks for payments. Invoices update in a moment."}, nil
})
