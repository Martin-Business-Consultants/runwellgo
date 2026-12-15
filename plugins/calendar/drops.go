package calendar

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// Dragging work on the calendar: an open piece of work dropped on another
// day is due that day, where it was let go among that day's work (before:
// the one it now sits above), which is also how a day's work is rearranged;
// dropped in the drawer it has no date again. In the team view it can go to
// another person's row too: handed from the row it came from to this one.
// Each change is the core's own (ChangeWork), so its history and events are
// the Work pages'. The answer says how it stood before, for Undo.

// placements are where these pieces of work sit in their days, by id.
func placements(ctx context.Context, api *plugin.API, ids []int64) (map[int64]int, error) {
	out := map[int64]int{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := api.Query(ctx, `SELECT task_id, position FROM calendar_placements WHERE task_id IN (`+strings.TrimSuffix(strings.Repeat("?, ", len(ids)), ", ")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var pos int
		if err := rows.Scan(&id, &pos); err != nil {
			return nil, err
		}
		out[id] = pos
	}
	return out, rows.Err()
}

// dayOrder is the work due on a day in the order it's arranged (placed
// first, then by title).
func dayOrder(ctx context.Context, api *plugin.API, date string) ([]int64, error) {
	list, err := api.Records(ctx, plugin.Query{Type: "Todo", From: date, To: date, Limit: 500})
	if err != nil {
		return nil, err
	}
	type entry struct {
		id    int64
		title string
	}
	var all []entry
	var ids []int64
	for _, m := range list {
		all = append(all, entry{asInt(m["id"]), strings.ToLower(str(m["title"]))})
		ids = append(ids, asInt(m["id"]))
	}
	pos, err := placements(ctx, api, ids)
	if err != nil {
		return nil, err
	}
	at := func(id int64) float64 {
		if p, ok := pos[id]; ok {
			return float64(p)
		}
		return math.Inf(1)
	}
	sort.SliceStable(all, func(i, j int) bool {
		if a, b := at(all[i].id), at(all[j].id); a != b {
			return a < b
		}
		return all[i].title < all[j].title
	})
	out := make([]int64, len(all))
	for i, e := range all {
		out[i] = e.id
	}
	return out, nil
}

// place puts a piece of work on its day just before another (or at the
// end), numbering that day's work again in its new order.
func place(ctx context.Context, api *plugin.API, id int64, date string, before int64) error {
	order, err := dayOrder(ctx, api, date)
	if err != nil {
		return err
	}
	order = slices.DeleteFunc(order, func(x int64) bool { return x == id })
	at := slices.Index(order, before)
	if before == 0 || at < 0 {
		at = len(order)
	}
	order = slices.Insert(order, at, id)
	now := stamp()
	return api.Tx(ctx, func(tx plugin.Querier) error {
		for i, x := range order {
			if _, err := tx.Exec(ctx, `INSERT INTO calendar_placements (task_id, position, created_at, updated_at) VALUES (?, ?, ?, ?)
				ON CONFLICT (task_id) DO UPDATE SET position = excluded.position, updated_at = excluded.updated_at`, x, i, now, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func loadTask(ctx context.Context, api *plugin.API, id int64) (*task, error) {
	if id <= 0 {
		return nil, notFound("that work")
	}
	list, err := api.Records(ctx, plugin.Query{Type: "Todo", ID: id})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, notFound("that work")
	}
	return taskFrom(list[0]), nil
}

// before is how a piece of work stands now, for Undo: its date, who's on
// it, and the work after it on its day.
func before(ctx context.Context, api *plugin.API, t *task) (map[string]any, error) {
	o := map[string]any{"todo_id": t.ID, "due_on": nullStr(t.Due), "owner_ids": append([]int64{}, t.Owners...), "before": nil}
	if t.Due != "" {
		order, err := dayOrder(ctx, api, t.Due)
		if err != nil {
			return nil, err
		}
		if i := slices.Index(order, t.ID); i >= 0 && i+1 < len(order) {
			o["before"] = order[i+1]
		}
	}
	return o, nil
}

// handed is who's on it after the hand-over: from out, to in its place (or
// at the end); to 0 takes from off; from 0 (the Nobody yet row) gives it to
// to.
func handed(owners []int64, from, to int64) []int64 {
	if from == to {
		return owners
	}
	at := slices.Index(owners, from)
	out := slices.DeleteFunc(slices.Clone(owners), func(x int64) bool { return from != 0 && x == from })
	if to == 0 || slices.Contains(out, to) {
		return out
	}
	if at >= 0 {
		return slices.Insert(out, at, to)
	}
	return append(out, to)
}

// personID reads a row's person: an id, or 0 for "none" (nobody yet).
func personID(v any) int64 {
	n, _ := strconv.ParseInt(str(v), 10, 64)
	return n
}

func setOwners(ch *plugin.WorkChange, owners []int64) {
	lead, others := int64(0), []int64{}
	if len(owners) > 0 {
		lead, others = owners[0], append(others, owners[1:]...)
	}
	ch.OwnerID, ch.OtherOwnerIDs = &lead, &others
}

// drop is a piece of work dragged: {todo_id, date (blank: no date), before,
// and in the team view from and to, the rows' people (an id, or none)}.
func drop(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	b, err := body(req, "drop")
	if err != nil {
		return nil, err
	}
	t, err := loadTask(ctx, api, asInt(b["todo_id"]))
	if err != nil {
		return nil, err
	}
	if !t.movable() {
		return nil, &answerError{status: 409, code: "refused", msg: "Done work keeps the date it was done by."}
	}
	date := str(b["date"])
	if date != "" {
		d, ok := parseDay(date)
		if !ok {
			return nil, invalid{"due_on": {"is not a date"}}.err()
		}
		date = d.Format(day)
	}
	was, err := before(ctx, api, t)
	if err != nil {
		return nil, err
	}
	ch := plugin.WorkChange{ID: t.ID, DueOn: &date}
	said := ""
	if to, ok := b["to"]; ok {
		owners := handed(t.Owners, personID(b["from"]), personID(to))
		if !slices.Equal(owners, t.Owners) {
			setOwners(&ch, owners)
			if id := personID(to); id != 0 {
				team, err := loadTeam(ctx, api)
				if err != nil {
					return nil, err
				}
				said = ", on " + team.name(id)
			} else {
				said = ", nobody on it"
			}
		}
	}
	if _, err := api.ChangeWork(ctx, ch); err != nil {
		return nil, err
	}
	summary := t.Title + ": no date now"
	if date != "" {
		if err := place(ctx, api, t.ID, date, asInt(b["before"])); err != nil {
			return nil, err
		}
		summary = fmt.Sprintf("%s: due %s%s", t.Title, weekday(date), said)
	}
	return map[string]any{"summary": summary + ".", "undo": was}, nil
}

// undo puts a piece of work back as it stood before a drag: {todo_id,
// due_on, owner_ids, before}, what drop answered.
func undo(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	b, err := body(req, "undo")
	if err != nil {
		return nil, err
	}
	t, err := loadTask(ctx, api, asInt(b["todo_id"]))
	if err != nil {
		return nil, err
	}
	date := str(b["due_on"])
	if date != "" {
		if _, ok := parseDay(date); !ok {
			return nil, invalid{"due_on": {"is not a date"}}.err()
		}
	}
	ch := plugin.WorkChange{ID: t.ID, DueOn: &date}
	if list, ok := b["owner_ids"].([]any); ok {
		var owners []int64
		for _, v := range list {
			owners = append(owners, asInt(v))
		}
		setOwners(&ch, owners)
	}
	if _, err := api.ChangeWork(ctx, ch); err != nil {
		return nil, err
	}
	if date != "" {
		if err := place(ctx, api, t.ID, date, asInt(b["before"])); err != nil {
			return nil, err
		}
	}
	return map[string]any{"summary": t.Title + " is back as it was."}, nil
}
