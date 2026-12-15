package calendar

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// A person's private calendar feed: a link Google Calendar, Outlook or
// Apple's Calendar subscribes to (.ics), with their open work that has a
// due date, everyone's time off and every date field's value, from a month
// back to six months ahead. Only the token's digest is kept, so the link
// shows once, when it's made; resetting it makes a new one and the old
// stops working. Made, reset and turned off only by its person, in the
// browser: a link that reads the calendar is a key, and an agent can't
// mint one.

func digest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

const base58 = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

// newToken is "cal_" and 32 random base58 characters, as the Rails plugin made them.
func newToken() string {
	b := make([]byte, 32)
	for i := range b {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(base58))))
		b[i] = base58[n.Int64()]
	}
	return "cal_" + string(b)
}

type feedRow struct {
	ID          int64
	UserID      int64
	CreatedAt   string
	LastFetched string
}

func feedWhere(ctx context.Context, api *plugin.API, where string, arg any) (*feedRow, error) {
	var f feedRow
	err := api.QueryRow(ctx, `SELECT id, user_id, created_at, COALESCE(last_fetched_at, '') FROM calendar_feeds WHERE `+where, arg).
		Scan(&f.ID, &f.UserID, &f.CreatedAt, &f.LastFetched)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &f, err
}

func feedJSON(f *feedRow) map[string]any {
	if f == nil {
		return map[string]any{"on": false}
	}
	return map[string]any{"on": true, "created_at": f.CreatedAt, "last_fetched_at": nullStr(f.LastFetched)}
}

func showFeed(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	f, err := feedWhere(ctx, api, `user_id = ?`, req.Actor.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"feed": feedJSON(f)}, nil
}

func browserOnly(req *plugin.Request) error {
	if req.Actor == nil || req.Actor.Agent {
		return refused("A calendar link is a key to the calendar: only its person makes, resets or turns it off, in the browser.")
	}
	return nil
}

// issueFeed makes the person a new link, replacing any they had, and shows
// it this once.
func issueFeed(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	if err := browserOnly(req); err != nil {
		return nil, err
	}
	token, now := newToken(), stamp()
	if _, err := api.Exec(ctx, `INSERT INTO calendar_feeds (user_id, token_digest, last_fetched_at, created_at, updated_at) VALUES (?, ?, NULL, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET token_digest = excluded.token_digest, last_fetched_at = NULL, created_at = excluded.created_at, updated_at = excluded.updated_at`,
		req.Actor.ID, digest(token), now, now); err != nil {
		return nil, err
	}
	site, err := api.Site(ctx)
	if err != nil {
		return nil, err
	}
	f, err := feedWhere(ctx, api, `user_id = ?`, req.Actor.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"summary": "Here’s your calendar link. Copy it now: it’s shown only once.", "feed": feedJSON(f),
		"url": strings.TrimRight(site.URL, "/") + "/api/x/" + Key + "/feed/" + token + ".ics"}, nil
}

func stopFeed(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	if err := browserOnly(req); err != nil {
		return nil, err
	}
	if _, err := api.Exec(ctx, `DELETE FROM calendar_feeds WHERE user_id = ?`, req.Actor.ID); err != nil {
		return nil, err
	}
	return map[string]any{"summary": "Your calendar link is off. Calendars subscribed to it stop updating.", "feed": feedJSON(nil)}, nil
}

// subscription is the .ics at a private link: no sign-in, found by its
// token, read as the link's person while they can still use Runwell.
func subscription(ctx context.Context, api *plugin.API, req *plugin.Request) (*plugin.Response, error) {
	notFound := &plugin.Response{Status: http.StatusNotFound, Headers: map[string]string{"Content-Type": "text/plain; charset=utf-8"}, Body: []byte("Not found\n")}
	token := strings.TrimSuffix(req.Params["token"], ".ics")
	if !strings.HasPrefix(token, "cal_") {
		return notFound, nil
	}
	f, err := feedWhere(ctx, api, `token_digest = ?`, digest(token))
	if err != nil {
		return nil, err
	} else if f == nil {
		return notFound, nil
	}
	users, err := api.Records(ctx, plugin.Query{Type: "User", ID: f.UserID})
	if err != nil {
		return nil, err
	}
	if len(users) == 0 || users[0]["active"] != true || str(users[0]["role"]) == "client" {
		return notFound, nil
	}
	if f.LastFetched == "" || f.LastFetched < stampAgo(1) {
		_, _ = api.Exec(ctx, `UPDATE calendar_feeds SET last_fetched_at = ? WHERE id = ?`, stamp(), f.ID)
	}
	text, err := feedICS(ctx, api, f.UserID, str(users[0]["name"]))
	if err != nil {
		return nil, err
	}
	return &plugin.Response{Status: http.StatusOK, Body: []byte(text), Headers: map[string]string{
		"Content-Type": "text/calendar; charset=utf-8", "Content-Disposition": `inline; filename="runwell.ics"`, "Cache-Control": "private, max-age=300"}}, nil
}

// stampAgo is the time some hours ago, as stamp writes it.
func stampAgo(hours int) string {
	return time.Now().UTC().Add(-time.Duration(hours) * time.Hour).Format("2006-01-02 15:04:05.000000")
}

// feedICS is the person's calendar: their open work with a due date,
// everyone's time off (notes only on their own) and every date field's
// value, a month back to six months ahead.
func feedICS(ctx context.Context, api *plugin.API, userID int64, name string) (string, error) {
	site, err := api.Site(ctx)
	if err != nil {
		return "", err
	}
	base := strings.TrimRight(site.URL, "/")
	host := "runwell"
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		host = u.Host
	}
	now := today(ctx, api)
	t0, _ := parseDay(now)
	from, to := t0.AddDate(0, -1, 0).Format(day), t0.AddDate(0, 6, 0).Format(day)
	var events []icsEvent

	work, err := api.Records(ctx, plugin.Query{Type: "Todo", OwnerID: userID, Open: true, From: from, To: to, Limit: 500})
	if err != nil {
		return "", err
	}
	for _, m := range work {
		t := taskFrom(m)
		var about []string
		for _, s := range []string{t.ETitle, t.Client} {
			if s != "" && !slices.Contains(about, s) {
				about = append(about, s)
			}
		}
		events = append(events, icsEvent{uid: fmt.Sprintf("task-%d", t.ID), starts: t.Due, ends: t.Due, summary: t.Title,
			description: strings.Join(about, " · "), url: fmt.Sprintf("%s/work/%d", base, t.ID)})
	}

	team, err := loadTeam(ctx, api)
	if err != nil {
		return "", err
	}
	offs, err := timeOffsBetween(ctx, api, from, to, 0)
	if err != nil {
		return "", err
	}
	for _, o := range offs {
		e := icsEvent{uid: fmt.Sprintf("time-off-%d", o.ID), starts: o.StartsOn, ends: o.EndsOn,
			summary: team.name(o.UserID) + ": " + strings.ToLower(o.label())}
		if o.UserID == userID {
			e.description = o.Note
		}
		events = append(events, e)
	}

	dated, err := api.Records(ctx, plugin.Query{Type: "CustomDate", From: from, To: to, Limit: 500})
	if err != nil {
		return "", err
	}
	// The Rails plugin's names for each, so a feed made there keeps its events.
	kinds := map[string]string{"Todo": "task", "Engagement": "work", "Client": "client"}
	for _, d := range dated {
		subject, field := withPath(obj(d["subject"])), obj(d["field"])
		title := str(subject["display_name"])
		if str(subject["type"]) == "Engagement" {
			title = strings.TrimPrefix(title, str(subject["ref"])+" ")
		}
		events = append(events, icsEvent{uid: fmt.Sprintf("date-%s-%d-%s", kinds[str(subject["type"])], asInt(subject["id"]), str(field["key"])),
			starts: str(d["date"]), ends: str(d["date"]), summary: str(field["label"]) + ": " + title, url: base + str(subject["path"])})
	}
	brand := site.Name
	if brand == "" {
		brand = "Runwell"
	}
	return writeICS(brand+" · "+name, host, events), nil
}
