<script>
  // The calendar (/calendar): a month, a week, the team (a row per person,
  // a column per day) or a four-week agenda of everything dated, with the
  // day picked open beside it. Every choice is in the address (view, date,
  // day, person, client, engagement, show, q), so a filtered calendar is a
  // link to keep or share. Open work drags to another day (and in the team
  // view to another person), with Undo after; the drawer below holds work
  // to plan. Keys: h / l the previous and next stretch, t today, ] the day
  // panel, r the drawer; j / k through the days and Enter to open one.
  import { Button } from "$lib/components/ui/button/index.js";
  import * as ToggleGroup from "$lib/components/ui/toggle-group/index.js";
  import * as DropdownMenu from "$lib/components/ui/dropdown-menu/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import ChevronLeft from "@lucide/svelte/icons/chevron-left";
  import ChevronRight from "@lucide/svelte/icons/chevron-right";
  import Plus from "@lucide/svelte/icons/plus";
  import SlidersHorizontal from "@lucide/svelte/icons/sliders-horizontal";
  import ListTodo from "@lucide/svelte/icons/list-todo";
  import IndexToolbar from "$lib/components/IndexToolbar.svelte";
  import { get, post } from "$lib/api.js";
  import { page } from "$lib/page.svelte.js";
  import { session } from "$lib/session.svelte.js";
  import { router, onQuery, go, withQuery } from "$lib/router.svelte.js";
  import { toastError, undoable } from "$lib/toast.svelte.js";
  import { cn } from "$lib/utils.js";
  import { cx, VIEWS, range, shift, title, isDay, localToday, shows, layout, filterQuery } from "./cal.js";
  import { drag } from "./drag.svelte.js";
  import MonthGrid from "./MonthGrid.svelte";
  import TeamView from "./TeamView.svelte";
  import Agenda from "./Agenda.svelte";
  import DayPanel from "./DayPanel.svelte";
  import Drawer from "./Drawer.svelte";
  import TimeOffDialog from "./TimeOffDialog.svelte";

  page.set("Calendar");

  // A new address draws the page afresh: it starts from the calendar as it
  // last was, so moving a month or filtering doesn't flash the skeleton.
  let options = $state(lastOptions), data = $state(last), dayData = $state(lastDay);
  let weekends = $state(layout.weekends), panel = $state(layout.panel), drawerOpen = $state(layout.drawer);
  let drawerVersion = $state(0);
  let dialog = $state(false), dialogStart = $state(null);

  const today = $derived(options?.today || localToday());
  const view = $derived(VIEWS.some(([v]) => v === router.query.get("view")) ? router.query.get("view") : "month");
  const anchor = $derived(isDay(router.query.get("date")) ? router.query.get("date") : today);
  const span = $derived(range(view, anchor));
  const selected = $derived(isDay(router.query.get("day")) ? router.query.get("day") : span.from <= today && today <= span.to ? today : span.from);
  const byDay = $derived(Object.fromEntries((data?.days || []).map((d) => [d.date, d])));

  get(cx("/options")).then((o) => (options = lastOptions = o)).catch(toastError);

  async function load() {
    const q = router.query;
    const v = VIEWS.some(([x]) => x === q.get("view")) ? q.get("view") : "month";
    const { from, to } = range(v, isDay(q.get("date")) ? q.get("date") : options?.today || localToday());
    try {
      const d = await get(cx("/calendar", { from, to, ...filterQuery(q) }));
      if (router.path === "/calendar") data = last = d;
    } catch (e) { toastError(e); }
    loadDay();
  }
  onQuery(load);

  async function loadDay() {
    if (!panel) return;
    const day = selected;
    try {
      const d = await get(cx(`/days/${day}`, filterQuery(router.query)), { quiet: true });
      if (day === selected) dayData = lastDay = d;
    } catch (e) { toastError(e); }
  }

  function refresh() {
    load();
    drawerVersion++;
  }

  // Moves keep the filters; a new stretch forgets the day picked in the last.
  const step = (n) => go(withQuery({ date: shift(view, anchor, n), day: null }), undefined, { transition: false });
  const goToday = () => go(withQuery({ date: null, day: null }), undefined, { transition: false });
  const pick = (day) => {
    if (!panel) { panel = layout.panel = true; }
    go(withQuery({ day, date: day >= span.from && day <= span.to ? anchor : day }), undefined, { replace: true, transition: false });
  };

  function togglePanel() {
    panel = layout.panel = !panel;
    if (panel) loadDay();
  }
  function toggleDrawer() { drawerOpen = layout.drawer = !drawerOpen; }
  function toggleWeekends() { weekends = layout.weekends = !weekends; }

  function addTimeOff(date = selected) { dialogStart = { date }; dialog = true; }
  function editTimeOff(item) { dialogStart = { timeOff: item.time_off, person: item.person }; dialog = true; }

  // A piece of work let go on a day (date "" in the drawer: no date), in the
  // team view on a person's row (to: their id, or null for nobody yet).
  async function dropOn(e, date, row = undefined) {
    e.preventDefault();
    const it = drag.item;
    drag.item = null;
    if (!it) return;
    const target = e.target.closest?.("[data-todo]")?.dataset.todo;
    const body = { todo_id: it.id, date, before: target && Number(target) !== it.id ? Number(target) : null };
    if (row !== undefined) Object.assign(body, { from: it.from ?? "none", to: row ?? "none" });
    try {
      const r = await post(cx("/drops"), body, { quiet: true });
      undoable(r.summary, async () => { await post(cx("/undo"), r.undo, { quiet: true }); refresh(); });
      refresh();
    } catch (err) { toastError(err); }
  }

  function onkey(e) {
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return;
    if (e.target?.closest?.("input, textarea, select, [contenteditable=true], [contenteditable='']")) return;
    if (document.querySelector("[role=dialog], [role=menu], [role=listbox]")) return;
    const act = { h: () => step(-1), l: () => step(1), t: goToday, "]": togglePanel, r: toggleDrawer }[e.key];
    if (!act) return;
    e.preventDefault();
    act();
  }

  // The filters, in the person's words.
  const filters = $derived(options ? [
    { param: "person", title: "Person", current: router.query.get("person") || "", options: [
      { value: "", label: "Anyone" }, { value: "me", label: "Me" },
      ...options.people.filter((p) => p.id !== options.me).map((p) => ({ value: String(p.id), label: p.name })),
    ] },
    { param: "client", title: session.term("client"), current: router.query.get("client") || "", options: [
      { value: "", label: `All ${session.term("client", 2).toLowerCase()}` },
      ...options.clients.map((c) => ({ value: String(c.id), label: c.name })),
    ] },
    { param: "engagement", title: session.term("engagement"), current: router.query.get("engagement") || "", options: [
      { value: "", label: `All ${session.term("engagement", 2).toLowerCase()}` },
      ...options.engagements.map((e) => ({ value: e.ref, label: `${e.ref} ${e.title}` })),
    ] },
    { param: "show", title: "Show", current: router.query.get("show") || "", options: shows().map((s) => ({ ...s, value: s.value === "all" ? "" : s.value })) },
  ] : []);
</script>

<script module>
  let last = null, lastOptions = null, lastDay = null;
</script>

<svelte:window onkeydowncapture={onkey} />

<IndexToolbar {filters} search="Search the calendar…" />

<div class="flex flex-wrap items-center gap-2">
  <div class="flex items-center gap-1">
    <Button variant="outline" size="icon-sm" aria-label="Back (h)" title="Back (h)" onclick={() => step(-1)}><ChevronLeft /></Button>
    <Button variant="outline" size="sm" onclick={goToday} title="Today (t)">Today</Button>
    <Button variant="outline" size="icon-sm" aria-label="Forward (l)" title="Forward (l)" onclick={() => step(1)}><ChevronRight /></Button>
  </div>
  <h2 class="text-xl font-semibold tracking-tight tabular-nums">{title(view, anchor)}</h2>
  <div class="ms-auto flex flex-wrap items-center justify-end gap-2">
    <ToggleGroup.Root type="single" variant="outline" size="sm" value={view} aria-label="View"
      onValueChange={(v) => v && go(withQuery({ view: v === "month" ? null : v }), undefined, { transition: false })}>
      {#each VIEWS as [v, label] (v)}<ToggleGroup.Item value={v}>{label}</ToggleGroup.Item>{/each}
    </ToggleGroup.Root>
    <Button variant={drawerOpen ? "secondary" : "outline"} size="sm" onclick={toggleDrawer} aria-pressed={drawerOpen} title="Work to plan (r)">
      <ListTodo />To plan
    </Button>
    <DropdownMenu.Root>
      <DropdownMenu.Trigger>
        {#snippet child({ props })}<Button {...props} variant="outline" size="icon-sm" aria-label="Calendar options"><SlidersHorizontal /></Button>{/snippet}
      </DropdownMenu.Trigger>
      <DropdownMenu.Content align="end" class="w-52">
        <DropdownMenu.CheckboxItem checked={weekends} onCheckedChange={toggleWeekends}>Weekends</DropdownMenu.CheckboxItem>
        <DropdownMenu.CheckboxItem checked={panel} onCheckedChange={togglePanel}>Day panel <DropdownMenu.Shortcut>]</DropdownMenu.Shortcut></DropdownMenu.CheckboxItem>
        <DropdownMenu.Separator />
        <DropdownMenu.Item onSelect={() => go("/calendar/time-off")}>Time off</DropdownMenu.Item>
        <DropdownMenu.Item onSelect={() => go("/calendar/subscribe")}>Subscribe in your calendar app</DropdownMenu.Item>
        {#if options?.can_manage_settings}<DropdownMenu.Item onSelect={() => go("/settings/calendar")}>Settings</DropdownMenu.Item>{/if}
      </DropdownMenu.Content>
    </DropdownMenu.Root>
    <Button size="sm" onclick={() => addTimeOff()} data-nav-new><Plus />Add time off</Button>
  </div>
</div>

<div class={cn("grid items-start gap-4", panel && "lg:grid-cols-[minmax(0,1fr)_20rem]")}>
  <div class="min-w-0">
    {#if !data || !options}
      <Skeleton class="h-[32rem] w-full" />
    {:else if view === "team"}
      <TeamView {span} {byDay} {today} {weekends} {selected} people={options.people} person={router.query.get("person")} me={options.me} {pick} {dropOn} onedit={editTimeOff} />
    {:else if view === "agenda"}
      <Agenda {span} {byDay} {today} {selected} {pick} {dropOn} onedit={editTimeOff} overdue={data.overdue} />
    {:else}
      <MonthGrid {view} {span} {anchor} {byDay} {today} {weekends} {selected} {pick} {dropOn} onedit={editTimeOff} />
    {/if}
  </div>
  {#if panel}
    <DayPanel data={dayData} date={selected} {today} onadd={addTimeOff} onedit={editTimeOff} onchanged={refresh} onclose={togglePanel} />
  {/if}
</div>

{#if drawerOpen && options}
  <Drawer {options} version={drawerVersion} {dropOn} onclose={toggleDrawer} />
{/if}

<TimeOffDialog bind:open={dialog} start={dialogStart} {options} saved={refresh} />
