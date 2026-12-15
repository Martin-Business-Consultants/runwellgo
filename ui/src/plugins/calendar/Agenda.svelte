<script>
  // Four weeks as a list: each day with something on it (and today, which
  // leads with what's overdue), in order. Each day is a drop target.
  import EmptyState from "$lib/components/EmptyState.svelte";
  import { cn } from "$lib/utils.js";
  import Item from "./Item.svelte";
  import { days, dayTitle, short } from "./cal.js";
  import { drag } from "./drag.svelte.js";

  let { span, byDay, today, selected, pick, dropOn, onedit, overdue = [] } = $props();

  const list = $derived(days(span.from, span.to).filter((d) => byDay[d]?.items?.length || d === today));
  let over = $state(null);
</script>

{#if !list.length}
  <EmptyState icon="calendar" title="Nothing in these four weeks."
    description="Work with a due date, time off, holidays and date fields show here as they’re added." />
{:else}
  <div class="bg-muted/72 flex flex-col gap-1 rounded-2xl p-1">
    {#each list as d (d)}
      {@const items = byDay[d]?.items || []}
      <section data-nav-item aria-label={dayTitle(d, today)}
        class={cn("bg-card rounded-xl border p-3", d === selected && "ring-primary ring-2", over === d && "bg-primary/5")}
        ondragover={(e) => { if (drag.item) { e.preventDefault(); over = d; } }}
        ondragleave={() => { if (over === d) over = null; }}
        ondrop={(e) => { over = null; dropOn(e, d); }}>
        <h3 class="mb-1 flex items-center gap-2 text-sm font-semibold">
          <button type="button" data-nav-open class="hover:underline focus-visible:underline outline-none" onclick={() => pick(d)}>{dayTitle(d, today)}</button>
          {#if d === today}<span class="text-primary text-xs font-medium">Today</span>{/if}
        </h3>
        {#if d === today && overdue?.length}
          <ul class="mb-1 flex flex-col gap-0.5">
            {#each overdue as t (t.id)}
              <li><a href={t.path} class="hover:bg-muted text-destructive flex min-w-0 items-center gap-1.5 rounded-md px-1.5 py-0.5 text-xs">
                <span class="truncate">{t.title}</span><span class="shrink-0">Overdue, due {short(t.due_on)}</span>
              </a></li>
            {/each}
          </ul>
        {/if}
        {#if items.length}
          <div class="flex flex-col gap-0.5">
            {#each items as item, n (n)}
              <div class="flex min-w-0 items-center gap-2">
                <Item {item} {onedit} class="flex-1" />
                {#if item.kind === "task" && item.people?.length}
                  <span class="text-muted-foreground hidden shrink-0 truncate text-xs sm:inline">{item.people.map((p) => p.name).join(", ")}</span>
                {/if}
              </div>
            {/each}
          </div>
        {:else}
          <p class="text-muted-foreground text-xs">Nothing due.</p>
        {/if}
      </section>
    {/each}
  </div>
{/if}
