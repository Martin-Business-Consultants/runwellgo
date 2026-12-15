<script>
  // The team's week: a row per person (and one for work nobody's on yet), a
  // column per day. Each cell holds their work due that day and whether
  // they're out. Drag a piece of work to another day, another person's row,
  // or both: it's handed from the row it came from to the one it lands on.
  import { cn } from "$lib/utils.js";
  import PersonAvatar from "$lib/components/PersonAvatar.svelte";
  import Item from "./Item.svelte";
  import { days, weekend, dayTitle, weekdayShort } from "./cal.js";
  import { drag } from "./drag.svelte.js";

  let { span, byDay, today, weekends = true, selected, people = [], person = "", me, pick, dropOn, onedit } = $props();

  const cols = $derived(days(span.from, span.to).filter((d) => weekends || !weekend(d)));
  // The person filter narrows the rows; nobody-yet shows unless it does.
  const rows = $derived.by(() => {
    const id = person === "me" ? me : Number(person);
    const list = person ? people.filter((p) => p.id === id) : people;
    return person ? list : [...list, null];
  });
  let over = $state(null);

  const holiday = (d) => (byDay[d]?.items || []).find((i) => i.kind === "holiday");
  function cell(p, d) {
    return (byDay[d]?.items || []).filter((i) => {
      if (p === null) return i.kind === "task" && !i.people?.length;
      if (i.kind === "time_off") return i.person?.id === p.id;
      return i.kind === "task" && i.people?.some((x) => x.id === p.id);
    });
  }
  const key = (p, d) => `${p?.id ?? "none"}:${d}`;
</script>

<div class="bg-muted/72 rounded-2xl p-1">
  <div class="bg-card relative overflow-x-auto rounded-xl border">
    <table class="w-full min-w-[44rem] table-fixed border-collapse text-sm">
      <caption class="sr-only">Each person’s work by day</caption>
      <thead>
        <tr>
          <th scope="col" class="text-muted-foreground w-36 border-b px-2 py-2 text-left text-xs font-medium">Person</th>
          {#each cols as d (d)}
            <th scope="col" class={cn("border-b border-l px-2 py-1.5 text-left text-xs font-medium", d === selected && "bg-primary/5")}>
              <button type="button" onclick={() => pick(d)} aria-label={dayTitle(d, today)} aria-pressed={d === selected}
                class={cn("hover:underline outline-none focus-visible:underline", d === today ? "text-primary font-semibold" : "text-muted-foreground")}>
                {weekdayShort(d)} <span class="tabular-nums">{Number(d.slice(8))}</span>
              </button>
              {#if holiday(d)}<span class="text-muted-foreground block truncate font-normal" title={holiday(d).title}>{holiday(d).title}</span>{/if}
            </th>
          {/each}
        </tr>
      </thead>
      <tbody>
        {#each rows as p (p?.id ?? "none")}
          <tr data-nav-item>
            <th scope="row" class="border-b px-2 py-2 text-left align-top font-normal">
              <span class="flex min-w-0 items-center gap-2">
                {#if p}<PersonAvatar person={p} size="size-5" />{/if}
                <span class={cn("truncate text-xs", !p && "text-muted-foreground")}>{p ? p.name : "Nobody yet"}</span>
              </span>
            </th>
            {#each cols as d (d)}
              {@const list = cell(p, d)}
              <td class={cn("h-16 border-b border-l p-1 align-top", over === key(p, d) && "bg-primary/5", holiday(d) && "bg-muted/40")}
                ondragover={(e) => { if (drag.item) { e.preventDefault(); over = key(p, d); } }}
                ondragleave={() => { if (over === key(p, d)) over = null; }}
                ondrop={(e) => { over = null; dropOn(e, d, p ? p.id : null); }}>
                <div class="flex min-w-0 flex-col gap-0.5">
                  {#each list as item, n (n)}<Item {item} compact from={p ? p.id : null} {onedit} />{/each}
                </div>
              </td>
            {/each}
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
</div>
