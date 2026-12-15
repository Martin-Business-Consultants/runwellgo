package ads

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// LuminAds' API, as much of it as Ads reads: the ad accounts the token can
// see, and what each spent between two dates (GET
// /api/v1/accounts/:id/performance, its totals' cost_cents, the same figure
// as LuminAds' own reports). Read only. Each answer is LuminAds' envelope:
// {status, summary, data}.

type luminads struct {
	base, token string
	http        *http.Client
}

// luminadsError is LuminAds not answering, or answering an error: kept on
// the plan and shown, never the plugin failing.
type luminadsError struct{ msg string }

func (e *luminadsError) Error() string { return e.msg }

func newLuminads(api *plugin.API, s *Settings) (*luminads, error) {
	if b := s.luminadsBlocker(); b != "" {
		return nil, &luminadsError{b}
	}
	tok, err := api.Unseal(s.LuminadsToken)
	if err != nil {
		return nil, &luminadsError{"The LuminAds token can’t be read: enter it again in Settings › Ads"}
	}
	// A LuminAds run beside Runwell is reached once an owner ticks "Reach
	// this server's network"; otherwise any public address.
	var c *http.Client
	if api.Grants().PrivateHTTP {
		c, err = api.PrivateHTTP()
	} else {
		c, err = api.PublicHTTP()
	}
	if err != nil {
		return nil, &luminadsError{"Ads may not reach LuminAds: grant it “Reach any public address” in Settings › Plugins"}
	}
	return &luminads{base: s.LuminadsURL, token: tok, http: c}, nil
}

// Account is a LuminAds ad account, as a plan keeps it: its id and name.
type Account struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// listing is a directory's answer: its items, or why it's empty.
type listing struct {
	Items []map[string]any
	Error string
}

func (l *luminads) get(ctx context.Context, path string, q url.Values) (map[string]any, error) {
	u := l.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, &luminadsError{"LuminAds’ address isn’t one Runwell can call: " + err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+l.token)
	req.Header.Set("Accept", "application/json")
	res, err := l.http.Do(req)
	if err != nil {
		return nil, &luminadsError{fmt.Sprintf("Couldn’t reach LuminAds at %s: %v", l.base, err)}
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var b map[string]any
	_ = json.Unmarshal(raw, &b)
	if res.StatusCode >= 200 && res.StatusCode < 300 && b != nil && str(b["status"]) != "error" {
		return b, nil
	}
	why := str(b["summary"])
	if why == "" {
		why = str(b["error"])
	}
	if why == "" {
		why = strings.TrimSpace(string(raw))
		if len(why) > 200 {
			why = why[:200] + "…"
		}
	}
	return nil, &luminadsError{fmt.Sprintf("LuminAds answered %d: %s", res.StatusCode, why)}
}

func dig(m map[string]any, keys ...string) any {
	var v any = m
	for _, k := range keys {
		o, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = o[k]
	}
	return v
}

// accounts are every ad account the token can see: [{id, name, domain,
// platform, connected}].
func (l *luminads) accounts(ctx context.Context) ([]map[string]any, error) {
	b, err := l.get(ctx, "/api/v1/accounts", nil)
	if err != nil {
		return nil, err
	}
	list, _ := dig(b, "data", "accounts").([]any)
	out := make([]map[string]any, 0, len(list))
	for _, a := range list {
		if m, ok := a.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out, nil
}

// SpendLine is one account's spend over a range.
type SpendLine struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Cents int64  `json:"cents"`
}

// spend is what the accounts spent from first to last, in cents, and by
// account.
func (l *luminads) spend(ctx context.Context, accounts []Account, first, last time.Time) (int64, []SpendLine, error) {
	var total int64
	detail := make([]SpendLine, 0, len(accounts))
	for _, a := range accounts {
		b, err := l.get(ctx, fmt.Sprintf("/api/v1/accounts/%d/performance", a.ID), url.Values{"start_date": {first.Format(day)}, "end_date": {last.Format(day)}})
		if err != nil {
			return 0, nil, err
		}
		cents, _ := num(dig(b, "data", "totals", "cost_cents"))
		detail = append(detail, SpendLine{ID: a.ID, Name: a.Name, Cents: cents})
		total += cents
	}
	return total, detail, nil
}

// ---- the directory -----------------------------------------------------------------

// The choices a plan's form offers: LuminAds' ad accounts, kept ten minutes
// so the Ads tab doesn't ask LuminAds every time it opens. One that can't
// be reached gives an empty list and says why.

const directoryTTL = 10 * time.Minute

var directory struct {
	sync.Mutex
	items []map[string]any
	at    time.Time
}

// forget drops what's kept (the address or token changed).
func forget() {
	directory.Lock()
	directory.items, directory.at = nil, time.Time{}
	directory.Unlock()
}

// accountName is an account's name with its platform: "Bloom (Google Ads)".
func accountName(a map[string]any) string {
	name := str(a["name"])
	platform := strings.Fields(strings.ReplaceAll(str(a["platform"]), "_", " "))
	for i, w := range platform {
		platform[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	if len(platform) > 0 {
		return name + " (" + strings.Join(platform, " ") + ")"
	}
	return name
}

func accounts(ctx context.Context, api *plugin.API, s *Settings) listing {
	directory.Lock()
	if directory.items != nil && time.Since(directory.at) < directoryTTL {
		items := directory.items
		directory.Unlock()
		return listing{Items: items}
	}
	directory.Unlock()
	l, err := newLuminads(api, s)
	if err != nil {
		return listing{Items: []map[string]any{}, Error: err.Error()}
	}
	raw, err := l.accounts(ctx)
	if err != nil {
		return listing{Items: []map[string]any{}, Error: err.Error()}
	}
	items := make([]map[string]any, 0, len(raw))
	for _, a := range raw {
		id, _ := num(a["id"])
		items = append(items, map[string]any{"id": id, "name": accountName(a), "connected": a["connected"]})
	}
	sort.SliceStable(items, func(i, j int) bool {
		return strings.ToLower(str(items[i]["name"])) < strings.ToLower(str(items[j]["name"]))
	})
	directory.Lock()
	directory.items, directory.at = items, time.Now()
	directory.Unlock()
	return listing{Items: items}
}
