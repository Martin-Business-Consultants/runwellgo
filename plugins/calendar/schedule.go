package calendar

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// The calendar: everything dated in a range of days, as the page and the
// tools show it. Work by its due date (open, overdue or done), who's out
// (time off, holidays), every date field's value (an engagement's launch, a
// client's renewal) and engagements closed. Narrowed by person, client,
// engagement and what to show, and by a search, all from the query, so the
// page and list_calendar read the same.
//
// A clash is what makes it more than a picture: a piece of work due on a
// day someone on it is out, or a date on an engagement (a launch) while
// someone working on it is out. Out is time off or a holiday (everyone);
// clashes are worked out from everyone's time off whatever the filters
// show. Someone with more open work due in a day than the workload limit
// is overloaded that day.

// shows are what the calendar can show, in the order the filter offers them.
var shows = []string{"all", "open", "overdue", "done", "time_off", "dates", "closed"}

// kinds are what can be on a day, in the order a day lists them (busy and
// plugin are the Rails plugin's, kept so the order reads the same).
var kinds = []string{"holiday", "time_off", "busy", "date", "plugin", "task", "closed"}

// maxDays is the longest stretch list_calendar reads.
const maxDays = 92

// task is a piece of work on the calendar.
type task struct {
	ID       int64
	Title    string
	Status   string
	Due      string
	Owners   []int64 // the lead first, then everyone else on it
	EngID    int64
	Ref      string
	ETitle   string
	ClientID int64
	Client   string
	ref      map[string]any
}

// taskFrom reads a Todo record.
func taskFrom(m map[string]any) *task {
	t := &task{ID: asInt(m["id"]), Title: str(m["title"]), Status: str(m["status"]), Due: str(m["due_on"])}
	if o := obj(m["owner"]); o != nil {
		t.Owners = append(t.Owners, asInt(o["id"]))
	}
	if others, ok := m["other_owners"].([]any); ok {
		for _, o := range others {
			if id := asInt(obj(o)["id"]); id != 0 && !slices.Contains(t.Owners, id) {
				t.Owners = append(t.Owners, id)
			}
		}
	}
	if e := obj(m["engagement"]); e != nil {
		t.EngID, t.Ref = asInt(e["id"]), str(e["ref"])
		t.ETitle = strings.TrimPrefix(str(e["display_name"]), t.Ref+" ")
	}
	if c := obj(m["client"]); c != nil {
		t.ClientID, t.Client = asInt(c["id"]), str(c["display_name"])
	}
	t.ref = agentRef(m)
	t.ref["path"] = fmt.Sprintf("/work/%d", t.ID)
	return t
}

// movable: open work moves (onto a day, within one, off the calendar); done
// work keeps the date it was done by. Overdue is open work due before today.
func (t *task) movable() bool              { return t.Status != "done" }
func (t *task) overdue(today string) bool  { return t.movable() && t.Due != "" && t.Due < today }
func (t *task) assigned(userID int64) bool { return slices.Contains(t.Owners, userID) }

// agentRef is a record's agent ref: type, id, record, display_name, url
// (and ref, for an engagement).
func agentRef(m map[string]any) map[string]any {
	out := map[string]any{}
	for _, k := range []string{"type", "id", "record", "ref", "display_name", "url"} {
		if v, ok := m[k]; ok && v != nil {
			out[k] = v
		}
	}
	return out
}

// item is one thing on a day. People are who it's about (the people on a
// piece of work, lead first; the person out); Clash who's on it but out.
type item struct {
	Kind, Date, Title, Detail, Status string
	People                            []int64
	Clash                             []int64
	task                              *task
	off                               *timeOff
	holiday                           *holiday
	record                            map[string]any
	field                             map[string]any
}

func (it *item) movable() bool { return it.task != nil && it.task.movable() }
func (it *item) done() bool    { return it.task != nil && !it.task.movable() }

// filters narrow the calendar.
type filters struct {
	person   *person
	client   map[string]any // the client's ref
	clientID int64
	eng      map[string]any // the engagement's ref
	engID    int64
	show     string
	q        string
}

func (f filters) shows(kinds ...string) bool {
	return f.show == "all" || slices.Contains(kinds, f.show)
}

// readFilters reads the calendar's filters from the query: person, client
// (an id or name), engagement (a ref; work, its Rails name, too), show and q.
func readFilters(ctx context.Context, api *plugin.API, req *plugin.Request, t *team) (filters, error) {
	q := req.Query
	f := filters{show: q.Get("show"), q: strings.TrimSpace(q.Get("q"))}
	if !slices.Contains(shows, f.show) {
		f.show = "all"
	}
	var err error
	if f.person, err = t.find(q.Get("person"), req.Actor); err != nil {
		return f, err
	}
	if c := strings.TrimSpace(q.Get("client")); c != "" && c != "all" {
		client, err := findClient(ctx, api, c)
		if err != nil {
			return f, err
		}
		f.client, f.clientID = client, asInt(client["id"])
	}
	e := strings.TrimSpace(q.Get("engagement"))
	if e == "" {
		e = strings.TrimSpace(q.Get("work"))
	}
	if e != "" && e != "all" {
		eng, err := findEngagement(ctx, api, e)
		if err != nil {
			return f, err
		}
		f.eng, f.engID = eng, asInt(eng["id"])
	}
	return f, nil
}

func findClient(ctx context.Context, api *plugin.API, value string) (map[string]any, error) {
	if id, err := strconv.ParseInt(value, 10, 64); err == nil {
		if list, err := api.Records(ctx, plugin.Query{Type: "Client", ID: id}); err != nil {
			return nil, err
		} else if len(list) > 0 {
			return agentRef(list[0]), nil
		}
	}
	list, err := api.Records(ctx, plugin.Query{Type: "Client", Limit: 500})
	if err != nil {
		return nil, err
	}
	for _, c := range list {
		if strings.EqualFold(str(c["name"]), value) {
			return agentRef(c), nil
		}
	}
	return nil, notFound("a client called " + value)
}

func findEngagement(ctx context.Context, api *plugin.API, ref string) (map[string]any, error) {
	for _, r := range []string{ref, strings.ToUpper(ref)} {
		list, err := api.Records(ctx, plugin.Query{Type: "Engagement", Ref: r, Limit: 1})
		if err != nil {
			return nil, err
		}
		if len(list) > 0 {
			return agentRef(list[0]), nil
		}
	}
	return nil, notFound(ref)
}

// schedule is the calendar from one day to another.
type schedule struct {
	from, to, today string
	f               filters
	caller          *plugin.Caller
	team            *team
	limit           int
	offs            []*timeOff // everyone's, whatever the filters
	holidays        []*holiday
	items           []*item
	byDay           map[string][]*item
	overdue         []*task
	m               *matcher
	// The person filter's open work, by engagement and client, for the dates
	// and closings they're on.
	mineEng, mineClient map[int64]bool
}

func buildSchedule(ctx context.Context, api *plugin.API, caller *plugin.Caller, t *team, from, to string, f filters) (*schedule, error) {
	s := &schedule{from: from, to: to, today: today(ctx, api), f: f, caller: caller, team: t, byDay: map[string][]*item{}, m: newMatcher(f.q)}
	set, err := loadSettings(ctx, api)
	if err != nil {
		return nil, err
	}
	s.limit = set.WorkloadLimit
	if s.offs, err = timeOffsBetween(ctx, api, from, to, 0); err != nil {
		return nil, err
	}
	if s.holidays, err = holidaysBetween(ctx, api, from, to); err != nil {
		return nil, err
	}
	if f.person != nil && (f.shows("dates", "closed")) {
		mine, err := api.Records(ctx, plugin.Query{Type: "Todo", OwnerID: f.person.ID, Open: true, Limit: 500})
		if err != nil {
			return nil, err
		}
		s.mineEng, s.mineClient = map[int64]bool{}, map[int64]bool{}
		for _, m := range mine {
			w := taskFrom(m)
			s.mineEng[w.EngID], s.mineClient[w.ClientID] = true, true
		}
	}
	for _, step := range []func(context.Context, *plugin.API) error{s.holidayItems, s.taskItems, s.timeOffItems, s.dateItems, s.closedItems, s.loadOverdue} {
		if err := step(ctx, api); err != nil {
			return nil, err
		}
	}
	positions, err := placements(ctx, api, s.taskIDs())
	if err != nil {
		return nil, err
	}
	pos := func(it *item) float64 {
		if it.task != nil {
			if p, ok := positions[it.task.ID]; ok {
				return float64(p)
			}
		}
		return math.Inf(1)
	}
	done := func(it *item) int {
		if it.done() {
			return 1
		}
		return 0
	}
	sort.SliceStable(s.items, func(i, j int) bool {
		a, b := s.items[i], s.items[j]
		if a.Date != b.Date {
			return a.Date < b.Date
		}
		if ka, kb := slices.Index(kinds, a.Kind), slices.Index(kinds, b.Kind); ka != kb {
			return ka < kb
		}
		if done(a) != done(b) {
			return done(a) < done(b)
		}
		if pa, pb := pos(a), pos(b); pa != pb {
			return pa < pb
		}
		return strings.ToLower(a.Title) < strings.ToLower(b.Title)
	})
	for _, it := range s.items {
		s.byDay[it.Date] = append(s.byDay[it.Date], it)
	}
	return s, nil
}

func (s *schedule) taskIDs() []int64 {
	var ids []int64
	for _, it := range s.items {
		if it.task != nil {
			ids = append(ids, it.task.ID)
		}
	}
	return ids
}

func (s *schedule) on(date string) []*item { return s.byDay[date] }

// out is whether someone's out on a day: their time off, or a holiday.
func (s *schedule) out(userID int64, date string) bool {
	if s.holidayOn(date) {
		return true
	}
	for _, o := range s.offs {
		if o.UserID == userID && o.covers(date) {
			return true
		}
	}
	return false
}

func (s *schedule) holidayOn(date string) bool {
	return slices.ContainsFunc(s.holidays, func(h *holiday) bool { return h.Date == date })
}

// outOn is everyone's time off on a day, whatever the filters.
func (s *schedule) outOn(date string) []*timeOff {
	var out []*timeOff
	for _, o := range s.offs {
		if o.covers(date) {
			out = append(out, o)
		}
	}
	return out
}

func (s *schedule) clashes(people []int64, date string) []int64 {
	var out []int64
	for _, id := range people {
		if s.out(id, date) {
			out = append(out, id)
		}
	}
	return out
}

// narrow is the work query with the person, client and engagement filters.
func (s *schedule) narrow(q plugin.Query) plugin.Query {
	if s.f.person != nil {
		q.OwnerID = s.f.person.ID
	}
	q.ClientID, q.EngagementID = s.f.clientID, s.f.engID
	if q.Limit == 0 {
		q.Limit = 500
	}
	return q
}

// matchesTask is whether the search finds a piece of work: its title, its
// engagement, its client or someone on it.
func (s *schedule) matchesTask(t *task) bool {
	if s.m == nil {
		return true
	}
	texts := []string{t.Title, t.Ref + " " + t.ETitle, t.Client}
	for _, id := range t.Owners {
		texts = append(texts, s.team.name(id))
	}
	return s.m.any(texts...)
}

func (s *schedule) taskItems(ctx context.Context, api *plugin.API) error {
	if !s.f.shows("open", "overdue", "done") {
		return nil
	}
	list, err := api.Records(ctx, s.narrow(plugin.Query{Type: "Todo", From: s.from, To: s.to}))
	if err != nil {
		return err
	}
	for _, m := range list {
		t := taskFrom(m)
		switch {
		case s.f.show == "open" && !t.movable(), s.f.show == "done" && t.movable(), s.f.show == "overdue" && !t.overdue(s.today):
			continue
		case !s.matchesTask(t):
			continue
		}
		it := &item{Kind: "task", Date: t.Due, Title: t.Title, Status: t.Status, People: t.Owners, task: t, record: t.ref}
		it.Detail = t.ETitle
		if it.Detail == "" {
			it.Detail = t.Client
		}
		if t.movable() {
			it.Clash = s.clashes(t.Owners, t.Due)
		}
		s.items = append(s.items, it)
	}
	return nil
}

// loadOverdue is open work due before today, under the same filters
// (wherever the range is): what today leads with.
func (s *schedule) loadOverdue(ctx context.Context, api *plugin.API) error {
	if s.from > s.today || s.to < s.today {
		return nil
	}
	list, err := api.Records(ctx, s.narrow(plugin.Query{Type: "Todo", Open: true, To: addDays(s.today, -1)}))
	if err != nil {
		return err
	}
	for _, m := range list {
		if t := taskFrom(m); t.Due != "" && s.matchesTask(t) {
			s.overdue = append(s.overdue, t)
		}
	}
	return nil
}

func (s *schedule) timeOffItems(context.Context, *plugin.API) error {
	if !s.f.shows("time_off") {
		return nil
	}
	for _, o := range s.offs {
		if s.f.person != nil && o.UserID != s.f.person.ID {
			continue
		}
		if s.m != nil && !s.m.any(s.team.name(o.UserID)) {
			continue
		}
		for _, d := range days(max(o.StartsOn, s.from), min(o.EndsOn, s.to)) {
			s.items = append(s.items, &item{Kind: "time_off", Date: d, Title: s.team.name(o.UserID), Detail: o.label(), People: []int64{o.UserID}, off: o})
		}
	}
	return nil
}

func (s *schedule) holidayItems(context.Context, *plugin.API) error {
	if !s.f.shows("time_off") {
		return nil
	}
	for _, h := range s.holidays {
		s.items = append(s.items, &item{Kind: "holiday", Date: h.Date, Title: h.Name, Detail: "Holiday", holiday: h})
	}
	return nil
}

// dateItems are the date fields' values: on work (its people), on an
// engagement (everyone on its open work) or on a client (no one, so never a
// clash).
func (s *schedule) dateItems(ctx context.Context, api *plugin.API) error {
	if !s.f.shows("dates") {
		return nil
	}
	dated, err := api.Records(ctx, plugin.Query{Type: "CustomDate", From: s.from, To: s.to, ClientID: s.f.clientID, EngagementID: s.f.engID, Limit: 500})
	if err != nil || len(dated) == 0 {
		return err
	}
	var todoIDs, engIDs []int64
	for _, d := range dated {
		switch subject := obj(d["subject"]); str(subject["type"]) {
		case "Todo":
			todoIDs = append(todoIDs, asInt(subject["id"]))
		case "Engagement":
			engIDs = append(engIDs, asInt(subject["id"]))
		}
	}
	work := map[int64]*task{}
	if len(todoIDs) > 0 {
		list, err := api.Records(ctx, plugin.Query{Type: "Todo", IDs: todoIDs, Limit: 500})
		if err != nil {
			return err
		}
		for _, m := range list {
			t := taskFrom(m)
			work[t.ID] = t
		}
	}
	onEng := map[int64][]int64{}
	if len(engIDs) > 0 {
		list, err := api.Records(ctx, plugin.Query{Type: "Todo", EngagementIDs: engIDs, Open: true, Limit: 500})
		if err != nil {
			return err
		}
		for _, m := range list {
			t := taskFrom(m)
			for _, id := range t.Owners {
				if !slices.Contains(onEng[t.EngID], id) {
					onEng[t.EngID] = append(onEng[t.EngID], id)
				}
			}
		}
	}
	for _, d := range dated {
		subject, field := obj(d["subject"]), obj(d["field"])
		client, eng := obj(d["client"]), obj(d["engagement"])
		clientID, engID := asInt(client["id"]), asInt(eng["id"])
		title := str(subject["display_name"])
		var people []int64
		var t *task
		switch str(subject["type"]) {
		case "Todo":
			if t = work[asInt(subject["id"])]; t != nil {
				people, title = t.Owners, t.Title
			}
		case "Engagement":
			people = onEng[engID]
			title = strings.TrimPrefix(title, str(eng["ref"])+" ")
		}
		if !s.keeps(t, engID, clientID, people, title, str(eng["display_name"]), str(client["display_name"])) {
			continue
		}
		it := &item{Kind: "date", Date: str(d["date"]), Title: title, Detail: str(field["label"]), People: people, record: withPath(agentRef(subject)), field: field}
		if str(subject["type"]) != "Client" {
			it.Clash = s.clashes(people, it.Date)
		}
		s.items = append(s.items, it)
	}
	return nil
}

// closedItems are the engagements closed in the range, completed or cancelled.
func (s *schedule) closedItems(ctx context.Context, api *plugin.API) error {
	if !s.f.shows("closed") {
		return nil
	}
	list, err := api.Records(ctx, plugin.Query{Type: "Engagement", From: s.from, To: s.to, ClientID: s.f.clientID, EngagementID: s.f.engID, Limit: 500})
	if err != nil {
		return err
	}
	loc := zone(ctx, api)
	for _, e := range list {
		closed, ok := closedOn(e["closed_at"], loc)
		if !ok {
			continue
		}
		client := obj(e["client"])
		title := str(e["title"])
		if !s.keeps(nil, asInt(e["id"]), asInt(client["id"]), nil, title, str(e["ref"]), str(client["display_name"])) {
			continue
		}
		outcome := str(e["close_outcome"])
		detail := "Closed"
		if outcome != "" {
			detail = strings.ToUpper(outcome[:1]) + strings.ReplaceAll(outcome[1:], "_", " ")
		}
		s.items = append(s.items, &item{Kind: "closed", Date: closed, Title: title, Detail: detail, Status: outcome, record: withPath(agentRef(e))})
	}
	return nil
}

// keeps is whether the filters keep a date or a closing: its client, its
// engagement, the person on it (their work, or their open work on its
// engagement or client), and the search finding any of those or someone on
// it.
func (s *schedule) keeps(t *task, engID, clientID int64, people []int64, texts ...string) bool {
	if s.f.clientID != 0 && clientID != s.f.clientID {
		return false
	}
	if s.f.engID != 0 && engID != s.f.engID {
		return false
	}
	if p := s.f.person; p != nil {
		switch {
		case t != nil:
			if !t.assigned(p.ID) {
				return false
			}
		case engID != 0:
			if !s.mineEng[engID] {
				return false
			}
		case !s.mineClient[clientID]:
			return false
		}
	}
	if s.m == nil {
		return true
	}
	for _, id := range people {
		texts = append(texts, s.team.name(id))
	}
	return s.m.any(texts...)
}

// withPath adds the app's path to a record's ref.
func withPath(ref map[string]any) map[string]any {
	switch str(ref["type"]) {
	case "Todo":
		ref["path"] = fmt.Sprintf("/work/%d", asInt(ref["id"]))
	case "Engagement":
		ref["path"] = "/engagements/" + str(ref["ref"])
	case "Client":
		ref["path"] = fmt.Sprintf("/clients/%d", asInt(ref["id"]))
	}
	return ref
}

// load is how much open work each person has due on a day (the lead and
// everyone on it), most first.
type loadRow struct {
	ID    int64
	Count int
}

func (s *schedule) load(date string) []loadRow {
	count := map[int64]int{}
	for _, it := range s.on(date) {
		if it.movable() {
			for _, id := range it.People {
				count[id]++
			}
		}
	}
	out := make([]loadRow, 0, len(count))
	for id, n := range count {
		out = append(out, loadRow{id, n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return strings.ToLower(s.team.name(out[i].ID)) < strings.ToLower(s.team.name(out[j].ID))
	})
	return out
}

func (s *schedule) overloaded(count int) bool { return count > s.limit }

// ---- answers -----------------------------------------------------------------------

// itemJSON is an item as agents and the app read it (the Rails shared/_item).
func (s *schedule) itemJSON(it *item) map[string]any {
	o := map[string]any{"kind": it.Kind, "date": it.Date, "title": it.Title, "detail": it.Detail, "movable": it.movable()}
	switch it.Kind {
	case "holiday":
		o["holiday"] = it.Title
	case "time_off":
		o["person"] = s.team.json(it.off.UserID)
		j := it.off.json(s.caller)
		j["state"] = it.off.state(s.today)
		o["time_off"] = j
	case "task":
		o["status"] = it.Status
		o["overdue"] = it.task.overdue(s.today)
		o["record"] = it.record
		o["people"] = s.team.list(it.People)
		if it.task.EngID != 0 {
			o["engagement"] = map[string]any{"id": it.task.EngID, "ref": it.task.Ref, "title": it.task.ETitle}
		}
		o["client"] = map[string]any{"id": it.task.ClientID, "name": it.task.Client}
	default:
		if it.Status != "" {
			o["status"] = it.Status
		}
		o["record"] = it.record
		o["people"] = s.team.list(it.People)
	}
	if len(it.Clash) > 0 {
		names := []string{}
		for _, id := range it.Clash {
			names = append(names, s.team.name(id))
		}
		o["clash"] = names
	}
	return o
}

func (s *schedule) itemsJSON(date string) []map[string]any {
	out := []map[string]any{}
	for _, it := range s.on(date) {
		out = append(out, s.itemJSON(it))
	}
	return out
}

func (s *schedule) overdueJSON() []map[string]any {
	out := []map[string]any{}
	for _, t := range s.overdue {
		o := maps.Clone(t.ref)
		o["title"], o["due_on"], o["people"] = t.Title, t.Due, s.team.list(t.Owners)
		out = append(out, o)
	}
	return out
}

func (s *schedule) filtersJSON() map[string]any {
	o := map[string]any{"show": s.f.show}
	if s.f.person != nil {
		o["person"] = s.f.person.json()
	}
	if s.f.client != nil {
		o["client"] = s.f.client
	}
	if s.f.eng != nil {
		o["work"] = s.f.eng
		o["engagement"] = s.f.eng
	}
	if s.f.q != "" {
		o["q"] = s.f.q
	}
	return o
}

func (s *schedule) clashCount() int {
	n := 0
	for _, it := range s.items {
		if len(it.Clash) > 0 {
			n++
		}
	}
	return n
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// listCalendar is list_calendar: day by day from `from` to `to`, and the
// page's month, week, team view or agenda.
func listCalendar(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	t, err := loadTeam(ctx, api)
	if err != nil {
		return nil, err
	}
	f, err := readFilters(ctx, api, req, t)
	if err != nil {
		return nil, err
	}
	now := today(ctx, api)
	from := now
	if d, ok := parseDay(req.Query.Get("from")); ok {
		from = d.Format(day)
	}
	to := addDays(from, 13)
	if d, ok := parseDay(req.Query.Get("to")); ok {
		to = d.Format(day)
	}
	to = min(to, addDays(from, maxDays-1))
	to = max(to, from)
	s, err := buildSchedule(ctx, api, req.Actor, t, from, to, f)
	if err != nil {
		return nil, err
	}
	parts := []string{fmt.Sprintf("%d on the calendar from %s to %s", len(s.items), from, to)}
	if n := s.clashCount(); n > 0 {
		parts = append(parts, plural(n, "clash", "clashes")+" (someone out when their work or date lands)")
	}
	if len(s.overdue) > 0 {
		parts = append(parts, fmt.Sprintf("%d overdue", len(s.overdue)))
	}
	daysOut := []map[string]any{}
	for _, d := range days(from, to) {
		items := s.on(d)
		over := []map[string]any{}
		for _, l := range s.load(d) {
			if s.overloaded(l.Count) {
				over = append(over, map[string]any{"person": t.json(l.ID), "open_tasks_due": l.Count})
			}
		}
		if len(items) == 0 && len(over) == 0 {
			continue
		}
		daysOut = append(daysOut, map[string]any{"date": d, "items": s.itemsJSON(d), "overloaded": over})
	}
	out := map[string]any{
		"summary": strings.Join(parts, "; ") + ".", "from": from, "to": to, "today": now,
		"filters": s.filtersJSON(), "days": daysOut, "workload_limit": s.limit,
	}
	if s.from <= now && now <= s.to {
		out["overdue"] = s.overdueJSON()
	}
	return out, nil
}

// showDay is show_calendar_day: who's out, what's due, its dates, what
// closed and each person's load.
func showDay(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	d, ok := parseDay(req.Params["date"])
	if !ok {
		return nil, notFound("that day")
	}
	date := d.Format(day)
	t, err := loadTeam(ctx, api)
	if err != nil {
		return nil, err
	}
	f, err := readFilters(ctx, api, req, t)
	if err != nil {
		return nil, err
	}
	s, err := buildSchedule(ctx, api, req.Actor, t, date, date, f)
	if err != nil {
		return nil, err
	}
	items := s.on(date)
	out, due, clash := s.outOn(date), 0, 0
	for _, it := range items {
		if it.movable() {
			due++
		}
		if len(it.Clash) > 0 {
			clash++
		}
	}
	parts := []string{fmt.Sprintf("%s: %d out, %d due", d.Format("Monday, January 2"), len(out), due)}
	if clash > 0 {
		parts = append(parts, fmt.Sprintf("%d clash", clash))
	}
	if date == s.today && len(s.overdue) > 0 {
		parts = append(parts, fmt.Sprintf("%d overdue", len(s.overdue)))
	}
	outJSON := []map[string]any{}
	for _, o := range out {
		j := o.json(req.Actor)
		j["person"] = t.json(o.UserID)
		outJSON = append(outJSON, j)
	}
	load := []map[string]any{}
	for _, l := range s.load(date) {
		load = append(load, map[string]any{"person": t.json(l.ID), "open_tasks_due": l.Count, "overloaded": s.overloaded(l.Count)})
	}
	site, _ := api.Site(ctx)
	answer := map[string]any{
		"summary": strings.Join(parts, ", ") + ".", "date": date, "today": s.today, "out": outJSON, "items": s.itemsJSON(date),
		"load": load, "workload_limit": s.limit, "holiday": s.holidayOn(date),
		"url": site.URL + "/calendar?date=" + date + "&day=" + date,
	}
	if date == s.today {
		answer["overdue"] = s.overdueJSON()
	}
	return answer, nil
}

// options are the filters' choices and who's looking, for the page.
func options(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	t, err := loadTeam(ctx, api)
	if err != nil {
		return nil, err
	}
	people := []map[string]any{}
	for _, p := range t.active {
		people = append(people, p.json())
	}
	clients, err := api.Records(ctx, plugin.Query{Type: "Client", Status: "active", Limit: 500})
	if err != nil {
		return nil, err
	}
	cl := []map[string]any{}
	for _, c := range clients {
		cl = append(cl, map[string]any{"id": c["id"], "name": c["name"]})
	}
	engs, err := api.Records(ctx, plugin.Query{Type: "Engagement", Open: true, Limit: 500})
	if err != nil {
		return nil, err
	}
	en := []map[string]any{}
	for _, e := range engs {
		en = append(en, map[string]any{"id": e["id"], "ref": e["ref"], "title": e["title"], "client": obj(e["client"])["display_name"]})
	}
	slices.SortFunc(en, func(a, b map[string]any) int {
		return strings.Compare(strings.ToLower(str(a["title"])), strings.ToLower(str(b["title"])))
	})
	set, err := loadSettings(ctx, api)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"me": req.Actor.ID, "can_manage_time_off": req.Actor.Can(manageTimeOff), "can_manage_settings": req.Actor.Can("manage_settings"),
		"people": people, "clients": cl, "engagements": en, "today": today(ctx, api), "workload_limit": set.WorkloadLimit,
	}, nil
}
