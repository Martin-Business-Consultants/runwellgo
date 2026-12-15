<script>
  // Time off (/calendar/time-off): who's out from today on, soonest first,
  // or one person's (?person=). Add your own, or anyone's if you manage
  // time off; change or remove what you may.
  import * as Table from "$lib/components/ui/table/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Badge } from "$lib/components/ui/badge/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Pencil from "@lucide/svelte/icons/pencil";
  import Trash from "@lucide/svelte/icons/trash-2";
  import IndexToolbar from "$lib/components/IndexToolbar.svelte";
  import EmptyState from "$lib/components/EmptyState.svelte";
  import PersonAvatar from "$lib/components/PersonAvatar.svelte";
  import { get, del } from "$lib/api.js";
  import { page } from "$lib/page.svelte.js";
  import { router, onQuery } from "$lib/router.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { confirm } from "$lib/confirm.svelte.js";
  import { cx } from "./cal.js";
  import TimeOffDialog from "./TimeOffDialog.svelte";

  page.set("Time off", [{ label: "Calendar", href: "/calendar" }]);

  let data = $state(null), options = $state(null);
  let dialog = $state(false), start = $state(null);
  get(cx("/options")).then((o) => (options = o)).catch(toastError);

  async function load() {
    try { data = await get(cx("/time-off", { person: router.query.get("person") || "" })); } catch (e) { toastError(e); }
  }
  onQuery(load);

  const filters = $derived(options ? [{ param: "person", title: "Person", current: router.query.get("person") || "", options: [
    { value: "", label: "Everyone" }, { value: "me", label: "Me" },
    ...options.people.filter((p) => p.id !== options.me).map((p) => ({ value: String(p.id), label: p.name })),
  ] }] : []);

  const STATES = { now: ["Out now", "default"], upcoming: ["Coming up", "outline"], past: ["Past", "secondary"] };

  async function remove(off) {
    if (!(await confirm({ title: "Remove this time off?", message: `${off.person.name}, ${off.span}. The calendar stops showing them out.`, confirmLabel: "Remove", destructive: true }))) return;
    try { toast((await del(cx(`/time-off/${off.id}`))).summary); load(); } catch (e) { toastError(e); }
  }
</script>

<IndexToolbar {filters}>
  <Button size="sm" class="ms-auto" data-nav-new onclick={() => { start = { date: "" }; dialog = true; }}>Add time off</Button>
</IndexToolbar>

{#if !data}
  <Skeleton class="h-48 w-full" />
{:else if !data.time_off.length}
  <EmptyState icon="calendar" title="No one’s out from today on."
    description="Time off added here or on the calendar shows here and on the days it covers, and work due then is flagged." />
{:else}
  <Table.Root>
    <Table.Header>
      <Table.Row>
        <Table.Head>Person</Table.Head>
        <Table.Head>When</Table.Head>
        <Table.Head class="hidden sm:table-cell">Note</Table.Head>
        <Table.Head><span class="sr-only">Actions</span></Table.Head>
      </Table.Row>
    </Table.Header>
    <Table.Body>
      {#each data.time_off as off (off.id)}
        <Table.Row>
          <Table.Cell>
            <span class="flex items-center gap-2"><PersonAvatar person={off.person} size="size-5" />{off.person.name}</span>
          </Table.Cell>
          <Table.Cell>
            <span class="flex flex-wrap items-center gap-2">
              <span class="tabular-nums">{off.span}</span>
              {#if off.half_day}<span class="text-muted-foreground text-xs">Half a day</span>{/if}
              {#if STATES[off.state]}<Badge variant={STATES[off.state][1]}>{STATES[off.state][0]}</Badge>{/if}
            </span>
          </Table.Cell>
          <Table.Cell class="text-muted-foreground hidden max-w-64 truncate sm:table-cell">{off.note || ""}</Table.Cell>
          <Table.Cell class="text-right">
            {#if off.removable}
              <Button variant="ghost" size="icon-sm" aria-label={`Change ${off.person.name}’s time off`} onclick={() => { start = { timeOff: off, person: off.person }; dialog = true; }}><Pencil /></Button>
              <Button variant="ghost" size="icon-sm" aria-label={`Remove ${off.person.name}’s time off`} onclick={() => remove(off)}><Trash /></Button>
            {/if}
          </Table.Cell>
        </Table.Row>
      {/each}
    </Table.Body>
  </Table.Root>
{/if}

<TimeOffDialog bind:open={dialog} {start} {options} saved={load} />
