<script>
  // Work to plan, under the calendar: open work with no due date (or what's
  // overdue, or due in the next two weeks), narrowed by who's on it and
  // search. Drag a row onto a day to give it that date; drag work from the
  // calendar onto the drawer to take its date away. Its choices are its
  // own (kept in this browser), so the calendar's address stays the
  // calendar's.
  import * as Select from "$lib/components/ui/select/index.js";
  import * as InputGroup from "$lib/components/ui/input-group/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import Search from "@lucide/svelte/icons/search";
  import X from "@lucide/svelte/icons/x";
  import GripVertical from "@lucide/svelte/icons/grip-vertical";
  import Frame from "$lib/components/Frame.svelte";
  import EmptyState from "$lib/components/EmptyState.svelte";
  import { get } from "$lib/api.js";
  import { prefs } from "$lib/prefs.svelte.js";
  import { toastError } from "$lib/toast.svelte.js";
  import { session } from "$lib/session.svelte.js";
  import { date as longDate } from "$lib/format.js";
  import { cn } from "$lib/utils.js";
  import { cx } from "./cal.js";
  import { drag } from "./drag.svelte.js";

  let { options, version = 0, dropOn, onclose } = $props();

  const DUES = [["none", "No date"], ["overdue", "Overdue"], ["soon", "Due in two weeks"], ["any", "Any date"]];
  let due = $state(prefs.get("calendar:drawer-due", "none"));
  let owner = $state(prefs.get("calendar:drawer-owner", "anyone"));
  let q = $state("");
  let data = $state(null), over = $state(false);
  const owners = $derived([["anyone", "Anyone"], ["me", "Me"], ["none", "Nobody yet"], ...options.people.filter((p) => p.id !== options.me).map((p) => [String(p.id), p.name])]);

  async function load() {
    try { data = await get(cx("/drawer", { due, owner, q: q.trim() }), { quiet: true }); } catch (e) { toastError(e); }
  }
  let timer;
  // Read again on a new choice, a drop (version) or, after a pause, typing.
  let typed = "";
  $effect(() => {
    version; due; owner;
    const wait = q !== typed;
    typed = q;
    clearTimeout(timer);
    timer = setTimeout(load, wait ? 250 : 0);
  });
  $effect(() => { prefs.set("calendar:drawer-due", due); prefs.set("calendar:drawer-owner", owner); });

  function start(e, t) {
    drag.item = { id: t.id, from: null, title: t.title };
    e.dataTransfer.effectAllowed = "move";
    e.dataTransfer.setData("text/plain", t.title);
  }
</script>

<Frame title="To plan" description="Drag work onto a day to give it a date; drag it back here to take the date away." flush
  class={cn(over && "ring-primary ring-2")}
  ondragover={(e) => { if (drag.item) { e.preventDefault(); over = true; } }}
  ondragleave={() => (over = false)}
  ondrop={(e) => { over = false; dropOn(e, ""); }}>
  {#snippet actions()}
    <Button variant="ghost" size="icon-sm" aria-label="Close work to plan (r)" onclick={onclose}><X /></Button>
  {/snippet}
  <div class="flex flex-wrap items-center gap-2 border-b p-2">
    <Select.Root type="single" bind:value={due}>
      <Select.Trigger size="sm" class="w-40" aria-label="Due">{DUES.find(([v]) => v === due)?.[1]}</Select.Trigger>
      <Select.Content>{#each DUES as [v, l] (v)}<Select.Item value={v}>{l}</Select.Item>{/each}</Select.Content>
    </Select.Root>
    <Select.Root type="single" bind:value={owner}>
      <Select.Trigger size="sm" class="w-40" aria-label="Who’s on it">{owners.find(([v]) => v === owner)?.[1] || "Anyone"}</Select.Trigger>
      <Select.Content>{#each owners as [v, l] (v)}<Select.Item value={v}>{l}</Select.Item>{/each}</Select.Content>
    </Select.Root>
    <InputGroup.Root class="h-8 w-full sm:h-7 sm:w-56">
      <InputGroup.Input bind:value={q} placeholder={`Search ${session.term("work", 2).toLowerCase()}…`} aria-label="Search work to plan" />
      <InputGroup.Addon><Search /></InputGroup.Addon>
    </InputGroup.Root>
    {#if data}<span class="text-muted-foreground ms-auto text-xs tabular-nums">{data.more ? `First ${data.tasks.length} of ${data.total}` : data.total}</span>{/if}
  </div>
  {#if data && !data.tasks.length}
    <div class="p-3">
      <EmptyState variant="inline" icon="list-todo" title="Nothing to plan here."
        description={due === "none" ? "Open work without a due date shows here, ready to drag onto a day." : "Change what the drawer shows to see more."} />
    </div>
  {:else if data}
    <ul class="max-h-72 divide-y overflow-y-auto">
      {#each data.tasks as t (t.id)}
        <li data-nav-item draggable="true" ondragstart={(e) => start(e, t)} ondragend={() => (drag.item = null)}
          class="hover:bg-muted/50 flex cursor-grab items-center gap-2 px-3 py-1.5 text-sm active:cursor-grabbing">
          <GripVertical class="text-muted-foreground size-3.5 shrink-0" aria-hidden="true" />
          <a href={t.path} data-nav-open class="min-w-0 flex-1 truncate hover:underline">{t.title}</a>
          <span class="text-muted-foreground hidden min-w-0 truncate text-xs sm:inline">{t.engagement ? t.engagement.ref : t.client.name}</span>
          <span class="text-muted-foreground hidden truncate text-xs md:inline">{t.people.map((p) => p.name).join(", ") || "Nobody yet"}</span>
          {#if t.due_on}<span class={cn("shrink-0 text-xs tabular-nums", t.overdue ? "text-destructive" : "text-muted-foreground")}>{t.overdue ? "Overdue, " : ""}{longDate(t.due_on)}</span>{/if}
        </li>
      {/each}
    </ul>
  {/if}
</Frame>
