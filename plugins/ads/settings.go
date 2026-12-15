package ads

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// Settings › Ads (one row, ads_settings): where LuminAds is and the token
// spend is read with (sealed with the install's key, like the Rails
// encrypts), the default fee terms, and the day of the month last month's
// figure becomes final. The Rails row's invoicing columns stay unused:
// Invoicing drafts every final month.
type Settings struct {
	ID            int64
	LuminadsURL   string
	LuminadsToken string // sealed
	DefaultRule   string
	DefaultMin    int64
	DefaultPct    float64
	RunOnDay      int
}

func loadSettings(ctx context.Context, api *plugin.API) (*Settings, error) {
	s := &Settings{}
	var u, tok sql.NullString
	err := api.QueryRow(ctx, `SELECT id, luminads_url, luminads_token, default_rule, default_minimum_cents, default_percent, run_on_day FROM ads_settings ORDER BY id LIMIT 1`).
		Scan(&s.ID, &u, &tok, &s.DefaultRule, &s.DefaultMin, &s.DefaultPct, &s.RunOnDay)
	if errors.Is(err, sql.ErrNoRows) {
		at := now()
		res, err := api.Exec(ctx, `INSERT INTO ads_settings (created_at, updated_at) VALUES (?, ?)`, at, at)
		if err != nil {
			return nil, err
		}
		s.ID, _ = res.LastInsertId()
		s.DefaultRule, s.DefaultMin, s.DefaultPct, s.RunOnDay = "greater_of", 100_000, 20, 3
		return s, nil
	} else if err != nil {
		return nil, err
	}
	s.LuminadsURL, s.LuminadsToken = u.String, tok.String
	return s, nil
}

func (s *Settings) save(ctx context.Context, api *plugin.API) error {
	_, err := api.Exec(ctx, `UPDATE ads_settings SET luminads_url = ?, luminads_token = ?, default_rule = ?, default_minimum_cents = ?, default_percent = ?, run_on_day = ?, updated_at = ? WHERE id = ?`,
		nullStr(s.LuminadsURL), nullStr(s.LuminadsToken), s.DefaultRule, s.DefaultMin, s.DefaultPct, s.RunOnDay, now(), s.ID)
	return err
}

func (s *Settings) terms() Terms { return newTerms(s.DefaultRule, s.DefaultMin, s.DefaultPct) }

func (s *Settings) luminadsReady() bool { return s.LuminadsURL != "" && s.LuminadsToken != "" }

// luminadsBlocker is why spend can't be read, in words, or "".
func (s *Settings) luminadsBlocker() string {
	if !s.luminadsReady() {
		return "LuminAds isn’t connected: give its address and a token in Settings › Ads"
	}
	return ""
}

// final is whether a month is settled: over, and its run day (in the month
// after) has come.
func (s *Settings) final(period, today time.Time) bool {
	return !today.Before(monthStart(period).AddDate(0, 1, s.RunOnDay-1))
}

func settingsJSON(ctx context.Context, api *plugin.API, s *Settings) map[string]any {
	connected := "connected"
	if b := s.luminadsBlocker(); b != "" {
		connected = b
	}
	ruleList := make([]map[string]any, 0, len(ruleOrder))
	for _, r := range ruleOrder {
		ruleList = append(ruleList, map[string]any{"value": r, "label": rules[r]})
	}
	return map[string]any{
		"summary": fmt.Sprintf("Ad services' fees are %s by default; a month is final on day %d of the next, and its fee is then drafted in Invoicing. LuminAds: %s.",
			s.terms(), s.RunOnDay, connected),
		"default_rule": s.DefaultRule, "default_minimum_cents": s.DefaultMin, "default_minimum": money(s.DefaultMin),
		"default_percent": s.DefaultPct, "run_on_day": s.RunOnDay, "terms": s.terms().String(),
		"luminads_connected": s.luminadsBlocker() == "", "luminads_url": nullStr(s.LuminadsURL), "has_token": s.LuminadsToken != "",
		"private_network": api.Grants().PrivateHTTP, "rules": ruleList,
	}
}

var showSettings = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	s, err := loadSettings(ctx, api)
	if err != nil {
		return nil, err
	}
	return settingsJSON(ctx, api, s), nil
})

var saveSettings = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	in, err := body(req, "setting")
	if err != nil {
		return nil, err
	}
	s, err := loadSettings(ctx, api)
	if err != nil {
		return nil, err
	}
	if v, ok := in["default_rule"]; ok {
		r := str(v)
		if _, ok := rules[r]; !ok {
			return nil, invalid("default_rule", "is not included in the list")
		}
		s.DefaultRule = r
	}
	if v, ok := in["default_minimum_cents"]; ok {
		n, ok := num(v)
		if !ok || n < 0 {
			return nil, invalid("default_minimum_cents", "must be greater than or equal to 0")
		}
		s.DefaultMin = n
	}
	if v, ok := in["default_percent"]; ok {
		f, ok := decimal(v)
		if !ok || f < 0 || f > 100 {
			return nil, invalid("default_percent", "must be between 0 and 100")
		}
		s.DefaultPct = f
	}
	if v, ok := in["run_on_day"]; ok {
		n, ok := num(v)
		if !ok || n < 1 || n > 28 {
			return nil, invalid("run_on_day", "must be in 1..28")
		}
		s.RunOnDay = int(n)
	}
	if err := s.save(ctx, api); err != nil {
		return nil, err
	}
	out := settingsJSON(ctx, api, s)
	out["summary"] = fmt.Sprintf("Saved. Fees are %s, unless a service has terms of its own.", s.terms())
	return out, nil
})

// saveConnection keeps LuminAds' address and token, typed by a person in
// the browser (never an agent), then tries them: the token is write-only,
// so a blank one keeps what's saved.
var saveConnection = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	if req.Actor != nil && req.Actor.Agent {
		return nil, refused("Keys to LuminAds are entered by a person in the browser, in Settings › Ads.")
	}
	in, err := body(req, "luminads")
	if err != nil {
		return nil, err
	}
	s, err := loadSettings(ctx, api)
	if err != nil {
		return nil, err
	}
	if v, ok := in["luminads_url"]; ok {
		u := strings.TrimSuffix(str(v), "/")
		if u != "" {
			p, err := url.Parse(u)
			if err != nil || (p.Scheme != "https" && p.Scheme != "http") || p.Host == "" || strings.ContainsAny(u, " \t") {
				return nil, invalid("luminads_url", "must be an address starting with https://")
			}
		}
		s.LuminadsURL = u
	}
	if tok := str(in["luminads_token"]); tok != "" {
		if s.LuminadsToken, err = api.Seal(tok); err != nil {
			return nil, err
		}
	}
	if err := s.save(ctx, api); err != nil {
		return nil, err
	}
	forget()
	out := settingsJSON(ctx, api, s)
	if !s.luminadsReady() {
		out["summary"] = "Saved. Give LuminAds’ address and a token to read spend."
		return out, nil
	}
	l := accounts(ctx, api, s)
	if l.Error != "" {
		out["summary"] = "Saved, but LuminAds didn’t answer: " + l.Error
		out["luminads_error"] = l.Error
	} else {
		out["summary"] = fmt.Sprintf("Connected to LuminAds: %s.", plural(len(l.Items), "ad account", "ad accounts"))
	}
	return out, nil
})
