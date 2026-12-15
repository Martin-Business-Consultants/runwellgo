package calendar

import (
	"context"
	"slices"
	"strings"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// The drawer under the calendar: open work to put on a day, searched and
// filtered on its own, apart from the calendar's filters. By default the
// work with no due date yet, waiting to be planned; or overdue, due in the
// next two weeks, or any. owner: anyone, me, none (nobody on it yet) or
// someone; client: an id; engagement: a ref; q: its search.

var dues = []string{"none", "overdue", "soon", "any"}

const drawerLimit = 100

func drawer(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	qv := req.Query
	due := qv.Get("due")
	if !slices.Contains(dues, due) {
		due = "none"
	}
	t, err := loadTeam(ctx, api)
	if err != nil {
		return nil, err
	}
	now := today(ctx, api)
	q := plugin.Query{Type: "Todo", Open: true, Limit: 500}
	switch due {
	case "none":
		q.NoDate = true
	case "overdue":
		q.To = addDays(now, -1)
	case "soon":
		q.From, q.To = now, addDays(now, 14)
	}
	nobody := false
	switch owner := strings.TrimSpace(qv.Get("owner")); owner {
	case "none":
		nobody = true
	default:
		who, err := t.find(owner, req.Actor)
		if err != nil {
			return nil, err
		}
		if who != nil {
			q.OwnerID = who.ID
		}
	}
	if c := strings.TrimSpace(qv.Get("client")); c != "" && c != "all" {
		client, err := findClient(ctx, api, c)
		if err != nil {
			return nil, err
		}
		q.ClientID = asInt(client["id"])
	}
	if e := strings.TrimSpace(qv.Get("engagement")); e != "" && e != "all" {
		eng, err := findEngagement(ctx, api, e)
		if err != nil {
			return nil, err
		}
		q.EngagementID = asInt(eng["id"])
	}
	list, err := api.Records(ctx, q)
	if err != nil {
		return nil, err
	}
	s := &schedule{team: t, m: newMatcher(qv.Get("q")), today: now}
	var found []*task
	for _, m := range list {
		w := taskFrom(m)
		if (nobody && len(w.Owners) > 0) || !s.matchesTask(w) {
			continue
		}
		found = append(found, w)
	}
	// Newest first when none has a date; otherwise those with none, then by date.
	if due == "none" {
		slices.Reverse(found)
	} else {
		slices.SortStableFunc(found, func(a, b *task) int {
			if (a.Due == "") == (b.Due == "") {
				return 0
			}
			if a.Due == "" {
				return -1
			}
			return 1
		})
	}
	out := []map[string]any{}
	for _, w := range found[:min(len(found), drawerLimit)] {
		o := map[string]any{"id": w.ID, "record": w.ref, "title": w.Title, "status": w.Status, "due_on": nullStr(w.Due),
			"overdue": w.overdue(now), "people": t.list(w.Owners), "client": map[string]any{"id": w.ClientID, "name": w.Client}, "path": w.ref["path"]}
		if w.EngID != 0 {
			o["engagement"] = map[string]any{"id": w.EngID, "ref": w.Ref, "title": w.ETitle}
		}
		out = append(out, o)
	}
	return map[string]any{"tasks": out, "total": len(found), "more": len(found) > drawerLimit, "due": due}, nil
}
