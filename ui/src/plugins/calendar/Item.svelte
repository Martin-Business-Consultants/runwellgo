<script>
  // One thing on a day, as a line: a holiday, someone out, a piece of work
  // (overdue in red, done struck through), a date (a launch) or an
  // engagement closed. A clash (someone on it who's out) is flagged with an
  // icon and said in words. Open work drags to another day (ondrag gives
  // what's dragged: {id, from}); everything else opens its record, and
  // time off you may change opens to change.
  import TriangleAlert from "@lucide/svelte/icons/triangle-alert";
  import Plane from "@lucide/svelte/icons/plane";
  import Flag from "@lucide/svelte/icons/flag";
  import CalendarDays from "@lucide/svelte/icons/calendar-days";
  import CircleCheck from "@lucide/svelte/icons/circle-check";
  import Circle from "@lucide/svelte/icons/circle";
  import { cn } from "$lib/utils.js";
  import { clashText } from "./cal.js";
  import { drag } from "./drag.svelte.js";

  let { item, from = undefined, compact = false, onedit = undefined, class: klass = "" } = $props();

  const task = $derived(item.kind === "task");
  const movable = $derived(task && item.movable);
  const done = $derived(task && !item.movable);
  const href = $derived(item.record?.path);
  const words = $derived.by(() => {
    if (item.kind === "time_off") return `${item.title}: ${item.detail.toLowerCase()}`;
    if (item.kind === "holiday") return `${item.title} (holiday)`;
    if (item.kind === "date") return `${item.detail}: ${item.title}`;
    if (item.kind === "closed") return `${item.title}: ${item.detail.toLowerCase()}`;
    return item.title;
  });
  const status = $derived(item.overdue ? "Overdue" : done ? "Done" : "");
  const label = $derived([words, status, item.clash ? clashText(item.clash) : ""].filter(Boolean).join(". "));
  const icons = { holiday: Flag, time_off: Plane, date: CalendarDays, closed: CircleCheck, task: Circle };
  const Icon = $derived(done ? CircleCheck : icons[item.kind] || Circle);

  function start(e) {
    drag.item = { id: item.record.id, from: from ?? null, title: item.title };
    e.dataTransfer.effectAllowed = "move";
    e.dataTransfer.setData("text/plain", item.title);
  }
</script>

{#snippet body()}
  <Icon class={cn("size-3.5 shrink-0", item.kind === "time_off" || item.kind === "holiday" ? "text-muted-foreground" : "", item.overdue && "text-destructive")} aria-hidden="true" />
  <span class={cn("min-w-0 truncate", done && "text-muted-foreground line-through", item.overdue && "text-destructive")}>
    {#if item.kind === "date" && !compact}<span class="text-muted-foreground">{item.detail}:</span>{" "}{/if}{item.kind === "time_off" ? `${item.title} out${item.time_off?.half_day ? " (½)" : ""}` : item.title}
  </span>
  {#if item.clash}<TriangleAlert class="text-destructive size-3.5 shrink-0" aria-hidden="true" />{/if}
  <span class="sr-only">{[status, item.clash ? clashText(item.clash) : ""].filter(Boolean).join(". ")}</span>
{/snippet}

{#if href}
  <a {href} title={label} draggable={movable ? "true" : "false"} ondragstart={movable ? start : undefined} ondragend={() => (drag.item = null)}
    data-todo={task ? item.record.id : undefined}
    class={cn("hover:bg-muted focus-visible:ring-ring flex min-w-0 items-center gap-1.5 rounded-md px-1.5 py-0.5 text-xs outline-none focus-visible:ring-2", movable && "cursor-grab active:cursor-grabbing", klass)}>
    {@render body()}
  </a>
{:else if item.kind === "time_off" && item.time_off?.removable && onedit}
  <button type="button" title={label} onclick={() => onedit(item)}
    class={cn("hover:bg-muted focus-visible:ring-ring bg-muted/60 flex w-full min-w-0 items-center gap-1.5 rounded-md px-1.5 py-0.5 text-left text-xs outline-none focus-visible:ring-2", klass)}>
    {@render body()}
  </button>
{:else}
  <div title={label} class={cn("flex min-w-0 items-center gap-1.5 rounded-md px-1.5 py-0.5 text-xs", (item.kind === "time_off" || item.kind === "holiday") && "bg-muted/60", klass)}>
    {@render body()}
  </div>
{/if}
