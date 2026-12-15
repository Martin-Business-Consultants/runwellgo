<script>
  // A month (whole weeks around it) or a week as a grid of days. A month's
  // day shows its first three things and how many more; a week's shows
  // them all. With weekends off the grid is five days wide (a Friday then
  // says what's on the weekend). Each day is a drop target for work, and
  // picking its number opens it in the panel.
  import TriangleAlert from "@lucide/svelte/icons/triangle-alert";
  import { cn } from "$lib/utils.js";
  import { plural } from "$lib/format.js";
  import Item from "./Item.svelte";
  import { days, weekend, addDays, dayTitle, weekdayShort } from "./cal.js";
  import { drag } from "./drag.svelte.js";

  let { view = "month", span, anchor, byDay, today, weekends = true, selected, pick, dropOn, onedit } = $props();

  const LIMIT = 3;
  const all = $derived(days(span.from, span.to));
  const shown = $derived(weekends ? all : all.filter((d) => !weekend(d)));
  const head = $derived(shown.slice(0, weekends ? 7 : 5));
  let over = $state(null);

  const items = (d) => byDay[d]?.items || [];
  const overloaded = (d) => byDay[d]?.overloaded || [];
  const outside = (d) => view === "month" && d.slice(0, 7) !== anchor.slice(0, 7);
  // With weekends hidden, Friday says how much is on the weekend.
  const weekendCount = (d) => (!weekends && new Date(d + "T00:00:00Z").getUTCDay() === 5 ? items(addDays(d, 1)).length + items(addDays(d, 2)).length : 0);

  function summary(d) {
    const list = items(d);
    const due = list.filter((i) => i.kind === "task" && i.movable).length;
    const out = list.filter((i) => i.kind === "time_off").length;
    const clashes = list.filter((i) => i.clash).length;
    return [dayTitle(d, today), d === today ? "today" : "", due ? plural(due, "due") : "", out ? `${out} out` : "", clashes ? plural(clashes, "clash", "clashes") : "", overloaded(d).length ? "overloaded" : ""].filter(Boolean).join(", ");
  }
</script>

<div class="bg-muted/72 rounded-2xl p-1">
  <div class={cn("grid", weekends ? "grid-cols-7" : "grid-cols-5")} aria-hidden="true">
    {#each head as d (d)}
      <div class="text-muted-foreground px-2 py-1.5 text-xs font-medium">{weekdayShort(d)}</div>
    {/each}
  </div>
  <div class={cn("bg-card grid overflow-hidden rounded-xl border", weekends ? "grid-cols-7" : "grid-cols-5")}>
    {#each shown as d, i (d)}
      {@const list = items(d)}
      {@const extra = view === "month" ? Math.max(0, list.length - LIMIT) : 0}
      <div data-nav-item
        class={cn("flex min-h-16 min-w-0 flex-col gap-0.5 border-b border-r p-1 sm:min-h-28",
          view === "week" && "min-h-64 sm:min-h-80",
          (i + 1) % (weekends ? 7 : 5) === 0 && "border-r-0",
          outside(d) && "bg-muted/30",
          d === selected && "ring-primary ring-2 ring-inset",
          over === d && "bg-primary/5")}
        role="group" aria-label={summary(d)}
        ondragover={(e) => { if (drag.item) { e.preventDefault(); over = d; } }}
        ondragleave={() => { if (over === d) over = null; }}
        ondrop={(e) => { over = null; dropOn(e, d); }}>
        <div class="flex items-center justify-between gap-1">
          <button type="button" data-nav-open onclick={() => pick(d)} aria-pressed={d === selected} aria-label={summary(d)}
            class={cn("focus-visible:ring-ring hover:bg-muted flex size-7 items-center justify-center rounded-full text-xs tabular-nums outline-none focus-visible:ring-2",
              d === today && "bg-primary text-primary-foreground hover:bg-primary/90 font-semibold",
              outside(d) && d !== today && "text-muted-foreground")}>
            {Number(d.slice(8))}
          </button>
          {#if overloaded(d).length}
            <span class="text-destructive hidden truncate text-[11px] font-medium sm:inline" title={`Over the workload limit: ${overloaded(d).map((o) => o.person.name).join(", ")}`}>Overloaded</span>
          {/if}
        </div>
        <!-- On a phone a day shows how many things it has; the panel lists them. -->
        {#if list.length}
          <button type="button" class={cn("text-left text-[11px] tabular-nums sm:hidden", overloaded(d).length ? "text-destructive font-semibold" : "text-muted-foreground")} onclick={() => pick(d)} tabindex="-1"
            aria-label={overloaded(d).length ? `${list.length}, overloaded` : String(list.length)}><span class="inline-flex items-center gap-0.5">{list.length}{#if overloaded(d).length}<TriangleAlert class="size-3" aria-hidden="true" />{/if}</span></button>
        {/if}
        <div class="hidden min-w-0 flex-col gap-0.5 sm:flex">
          {#each view === "month" ? list.slice(0, LIMIT) : list as item, n (n)}
            <Item {item} compact {onedit} />
          {/each}
          {#if extra}
            <button type="button" onclick={() => pick(d)} class="text-muted-foreground hover:text-foreground px-1.5 text-left text-xs tabular-nums">{extra} more</button>
          {/if}
          {#if weekendCount(d)}
            <span class="text-muted-foreground px-1.5 text-xs">{plural(weekendCount(d), "thing")} on the weekend</span>
          {/if}
        </div>
      </div>
    {/each}
  </div>
</div>
