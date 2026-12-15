package calendar

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// person is someone on staff, as the calendar names them.
type person struct {
	ID     int64
	Name   string
	Email  string
	Role   string
	Active bool
}

func (p *person) json() map[string]any {
	if p == nil {
		return nil
	}
	return map[string]any{"id": p.ID, "name": p.Name}
}

// team is everyone on staff (people who've left too, so old time off still
// has a name), by id, and those active, by name.
type team struct {
	byID   map[int64]*person
	active []*person
}

func loadTeam(ctx context.Context, api *plugin.API) (*team, error) {
	list, err := api.Records(ctx, plugin.Query{Type: "User", Limit: 500})
	if err != nil {
		return nil, err
	}
	t := &team{byID: map[int64]*person{}}
	for _, u := range list {
		p := &person{ID: asInt(u["id"]), Name: str(u["name"]), Email: str(u["email_address"]), Role: str(u["role"]), Active: u["active"] == true}
		t.byID[p.ID] = p
		if p.Active {
			t.active = append(t.active, p)
		}
	}
	slices.SortFunc(t.active, func(a, b *person) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return t, nil
}

// name is someone's name, "Someone" for an id no one has now.
func (t *team) name(id int64) string {
	if p := t.byID[id]; p != nil {
		return p.Name
	}
	return "Someone"
}

func (t *team) json(id int64) map[string]any {
	if p := t.byID[id]; p != nil {
		return p.json()
	}
	return map[string]any{"id": id, "name": "Someone"}
}

func (t *team) list(ids []int64) []map[string]any {
	out := []map[string]any{}
	for _, id := range ids {
		out = append(out, t.json(id))
	}
	return out
}

// find is the person a filter names: "me" (whoever's asking, or the person
// their agent acts for), nobody for anyone or blank, or someone active by
// id, then by name, then by part of one.
func (t *team) find(value string, caller *plugin.Caller) (*person, error) {
	value = strings.TrimSpace(value)
	switch strings.ToLower(value) {
	case "", "anyone", "all":
		return nil, nil
	case "me":
		if caller == nil {
			return nil, nil
		}
		if p := t.byID[caller.ID]; p != nil {
			return p, nil
		}
		return &person{ID: caller.ID, Name: caller.Name, Active: true}, nil
	}
	if id, err := strconv.ParseInt(value, 10, 64); err == nil {
		for _, p := range t.active {
			if p.ID == id {
				return p, nil
			}
		}
	}
	lower := strings.ToLower(value)
	for _, p := range t.active {
		if strings.ToLower(p.Name) == lower {
			return p, nil
		}
	}
	for _, p := range t.active {
		if strings.Contains(strings.ToLower(p.Name), lower) {
			return p, nil
		}
	}
	return nil, &answerError{status: 404, code: "not_found", msg: "No one on the team called " + value + "."}
}

// canManage is whether the caller may change someone's time off: their own,
// or anyone's with manage_time_off.
func canManage(caller *plugin.Caller, userID int64) bool {
	return caller != nil && (caller.ID == userID || caller.Can(manageTimeOff))
}
