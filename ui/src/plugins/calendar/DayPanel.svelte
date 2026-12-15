<script>
  // The day picked, beside the calendar: who's out (change or remove your
  // own, or anyone's if you manage time off), what's due (overdue first,
  // on today) with any clash said in words, the dates on it, what closed,
  // and how much open work each person has due (over the limit flagged).
  import * as Card from "$lib/components/ui/card/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Plus from "@lucide/svelte/icons/plus";
  import X from "@lucide/svelte/icons/x";
  import Pencil from "@lucide/svelte/icons/pencil";
  import Trash from "@lucide/svelte/icons/trash-2";
  import TriangleAlert from "@lucide/svelte/icons/triangle-alert";
  import { del } from "$lib/api.js";
  import { confirm } from "$lib/confirm.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { session } from "$lib/session.svelte.js";
  import { date as longDate } from "$lib/format.js";
  import Item from "./Item.svelte";
  import { cx, dayTitle, clashText } from "./cal.js";

  let { data = null, date, today, onadd, onedit, onchanged, onclose } = $props();

  const fresh = $derived(data?.date === date);
  const items = $derived(fresh ? data.items : []);
  const due = $derived(items.filter((i) => i.kind === "task"));
  const dates = $derived(items.filter((i) => i.kind === "date"));
  const closed = $derived(items.filter((i) => i.kind === "closed"));
  const holidays = $derived(items.filter((i) => i.kind === "holiday"));

  async function remove(off) {
    const ok = await confirm({ title: "Remove this time off?", message: `${off.person.name}, ${off.span}. The calendar stops showing them out.`, confirmLabel: "Remove", destructive: true });
    if (!ok) return;
    try { toast((await del(cx(`/time-off/${off.id}`))).summary); onchanged(); } catch (e) { toastError(e); }
  }
</script>

{#snippet heading(text)}
  <h3 class="text-muted-foreground mb-1 text-xs font-medium">{text}</h3>
{/snippet}

<Card.Root class="lg:sticky lg:top-4">
  <Card.Header>
    <Card.Title>{dayTitle(date, today)}</Card.Title>
    <Card.Description>{date === today ? "Today" : longDate(date)}</Card.Description>
    <Card.Action>
      <Button variant="ghost" size="icon-sm" aria-label="Hide the day panel (])" title="Hide the day panel (])" onclick={onclose}><X /></Button>
    </Card.Action>
  </Card.Header>
  <Card.Content class="flex flex-col gap-4">
    {#if !fresh}
      <Skeleton class="h-32 w-full" />
    {:else}
      {#if holidays.length}
        <p class="text-sm">{holidays.map((h) => h.title).join(", ")}: a day off for everyone.</p>
      {/if}

      <div>
        {@render heading("Out")}
        {#if data.out.length}
          <ul class="flex flex-col gap-1">
            {#each data.out as off (off.id)}
              <li class="flex items-center gap-2 text-sm">
                <span class="min-w-0 flex-1 truncate">
                  {off.person.name} <span class="text-muted-foreground">{off.label.toLowerCase()}, {off.span}</span>
                  {#if off.note}<span class="text-muted-foreground block truncate text-xs">{off.note}</span>{/if}
                </span>
                {#if off.removable}
                  <Button variant="ghost" size="icon-xs" aria-label={`Change ${off.person.name}’s time off`} onclick={() => onedit({ time_off: off, person: off.person })}><Pencil /></Button>
                  <Button variant="ghost" size="icon-xs" aria-label={`Remove ${off.person.name}’s time off`} onclick={() => remove(off)}><Trash /></Button>
                {/if}
              </li>
            {/each}
          </ul>
        {:else}
          <p class="text-muted-foreground text-sm">No one’s out.</p>
        {/if}
      </div>

      {#if data.overdue?.length}
        <div>
          <h3 class="text-destructive mb-1 text-xs font-medium">Overdue</h3>
          <ul class="flex flex-col">
            {#each data.overdue as t (t.id)}
              <li><a href={t.path} class="hover:bg-muted text-destructive flex items-center justify-between gap-2 rounded-md px-1.5 py-0.5 text-sm">
                <span class="truncate">{t.title}</span><span class="shrink-0 text-xs tabular-nums">{longDate(t.due_on)}</span>
              </a></li>
            {/each}
          </ul>
        </div>
      {/if}

      <div>
        {@render heading("Due")}
        {#if due.length}
          <ul class="flex flex-col gap-0.5">
            {#each due as item (item.record.id)}
              <li>
                <Item {item} class="text-sm" />
                <p class="text-muted-foreground truncate px-1.5 text-xs">
                  {[item.engagement ? `${item.engagement.ref} ${item.engagement.title}` : item.client?.name, item.people.map((p) => p.name).join(", ") || "Nobody on it yet"].filter(Boolean).join(" · ")}
                </p>
                {#if item.clash}<p class="text-destructive flex items-center gap-1 px-1.5 text-xs"><TriangleAlert class="size-3" />{clashText(item.clash)}</p>{/if}
              </li>
            {/each}
          </ul>
        {:else}
          <p class="text-muted-foreground text-sm">Nothing due.</p>
        {/if}
      </div>

      {#if dates.length}
        <div>
          {@render heading("Dates")}
          <ul class="flex flex-col gap-0.5">
            {#each dates as item, n (n)}
              <li>
                <Item {item} class="text-sm" />
                {#if item.clash}<p class="text-destructive flex items-center gap-1 px-1.5 text-xs"><TriangleAlert class="size-3" />{clashText(item.clash)}</p>{/if}
              </li>
            {/each}
          </ul>
        </div>
      {/if}

      {#if closed.length}
        <div>
          {@render heading(`${session.term("engagement", 2)} closed`)}
          <ul class="flex flex-col gap-0.5">{#each closed as item, n (n)}<li><Item {item} class="text-sm" /></li>{/each}</ul>
        </div>
      {/if}

      {#if data.load.length}
        <div>
          {@render heading("Open work due, by person")}
          <ul class="flex flex-col gap-0.5 text-sm">
            {#each data.load as l (l.person.id)}
              <li class="flex items-center justify-between gap-2">
                <span class="truncate">{l.person.name}</span>
                <span class={l.overloaded ? "text-destructive font-medium tabular-nums" : "text-muted-foreground tabular-nums"}>
                  {l.open_tasks_due}{#if l.overloaded} · over the limit of {data.workload_limit}{/if}
                </span>
              </li>
            {/each}
          </ul>
        </div>
      {/if}

      <Button variant="outline" size="sm" onclick={() => onadd(date)}><Plus />Add time off this day</Button>
    {/if}
  </Card.Content>
</Card.Root>
