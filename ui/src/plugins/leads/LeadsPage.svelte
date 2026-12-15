<script>
  // Every lead (/leads): what's due today or late and what needs someone at
  // the top, then the list, filtered by what to show, who has it, its stage
  // and where it came from, and searched. The board shows the open ones by
  // stage: drag a card to move it on. New lead adds one by hand (a call, a
  // referral); forms add theirs themselves.
  import * as Table from "$lib/components/ui/table/index.js";
  import * as Card from "$lib/components/ui/card/index.js";
  import * as Dialog from "$lib/components/ui/dialog/index.js";
  import * as Field from "$lib/components/ui/field/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Textarea } from "$lib/components/ui/textarea/index.js";
  import { Checkbox } from "$lib/components/ui/checkbox/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Plus from "@lucide/svelte/icons/plus";
  import Funnel from "@lucide/svelte/icons/funnel";
  import IndexToolbar from "$lib/components/IndexToolbar.svelte";
  import EmptyState from "$lib/components/EmptyState.svelte";
  import StatusBadge from "$lib/components/StatusBadge.svelte";
  import PersonAvatar from "$lib/components/PersonAvatar.svelte";
  import { get, post, patch } from "$lib/api.js";
  import { page } from "$lib/page.svelte.js";
  import { session } from "$lib/session.svelte.js";
  import { router, onQuery, go } from "$lib/router.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { focusInvalid } from "$lib/forms.js";
  import { date, plural, timeAgo } from "$lib/format.js";
  import { ld, badgeOf, toCents } from "./leads.js";

  page.set("Leads");
  let data = $state(null), adding = $state(false), busy = $state(false), errors = $state({});
  let form = $state({});
  let dragging = $state(null), over = $state(null);

  const view = $derived(router.query.get("view") === "board" ? "board" : "table");
  const show = $derived(router.query.get("show") || "open");

  async function load() {
    const q = router.query;
    try {
      data = await get(ld("/leads", { show: q.get("view") === "board" ? "open" : q.get("show"), owner: q.get("owner"), stage: q.get("stage"), source: q.get("source"), q: q.get("q") }));
    } catch (e) { toastError(e); }
  }
  onQuery(load);

  const filters = $derived(data ? [
    ...(view === "board" ? [] : [{ param: "show", current: show, title: "Show", options: [
      { value: "open", label: "Open", count: data.counts.open },
      { value: "due", label: "Due today or late", count: data.counts.due },
      { value: "attention", label: "Needs attention", count: data.counts.attention },
      { value: "won", label: "Won", count: data.counts.won },
      { value: "lost", label: "Lost", count: data.counts.lost },
      { value: "all", label: "All" },
    ] }]),
    { param: "owner", current: router.query.get("owner") || "", title: "Who", options: [
      { value: "", label: "Anyone" }, { value: "me", label: "Me" }, { value: "nobody", label: "Nobody yet" },
      ...data.people.map((p) => ({ value: String(p.id), label: p.name })),
    ] },
    ...(view === "board" ? [] : [{ param: "stage", current: router.query.get("stage") || "", title: "Stage", options: [
      { value: "", label: "Any stage" }, ...data.stages.map((s) => ({ value: String(s.id), label: s.name })),
    ] }]),
    ...(data.sources.length ? [{ param: "source", current: router.query.get("source") || "", title: "Source", options: [
      { value: "", label: "Any source" }, ...data.sources.map((s) => ({ value: s, label: s })),
    ] }] : []),
  ] : []);

  function openNew() {
    form = { name: "", email: "", phone: "", company: "", message: "", source: "", value: "", mine: true };
    errors = {};
    adding = true;
  }

  async function create(e) {
    e.preventDefault();
    busy = true;
    errors = {};
    try {
      const { mine, value, ...lead } = form;
      const r = await post(ld("/leads"), { lead: { ...lead, value_cents: toCents(value), owner_id: mine ? "me" : null } });
      adding = false;
      toast(r.summary);
      go(r.lead.url);
    } catch (err) {
      errors = err.errors || {};
      if (!err.errors) toastError(err);
      else focusInvalid();
    } finally { busy = false; }
  }

  // The board: a card dropped on another stage moves the lead there.
  async function drop(stage) {
    const lead = dragging;
    dragging = over = null;
    if (!lead || lead.stage?.id === stage.id) return;
    data.leads = data.leads.map((l) => (l.id === lead.id ? { ...l, stage: { id: stage.id, name: stage.name } } : l));
    try {
      await patch(ld(`/leads/${lead.id}`), { lead: { stage_id: stage.id } }, { quiet: true });
      toast(`Moved ${lead.display_name} to ${stage.name}.`);
    } catch (e) { toastError(e); }
    load();
  }

  const overdue = (lead) => lead.next_step_on && lead.state === "open" && lead.attention === "overdue";
</script>

<IndexToolbar {filters} search="Search leads…" {view} views={["table", "board"]}>
  {#snippet children()}
    <Button size="sm" onclick={openNew} data-nav-new><Plus />New lead</Button>
  {/snippet}
</IndexToolbar>

{#if !data}
  <Skeleton class="h-48" />
{:else}
  {#if view === "table"}
    <div class="grid grid-cols-2 gap-3 sm:grid-cols-3">
      {#each [
        ["Due today or late", data.counts.due, "due", "follow-ups to do"],
        ["Needs attention", data.counts.attention, "attention", "late, no follow-up, or going cold"],
        ["Open", data.counts.open, "open", "being worked"],
      ] as [label, count, value, line] (value)}
        <a href={`/leads?show=${value}`} class="bg-card hover:bg-muted/50 focus-visible:ring-ring flex flex-col gap-1 rounded-xl border p-4 outline-none focus-visible:ring-2 last:max-sm:col-span-2"
          aria-current={show === value ? "page" : undefined}>
          <span class="text-muted-foreground text-sm">{label}</span>
          <span class="text-2xl font-bold tabular-nums" class:text-destructive={value === "due" && count > 0}>{count}</span>
          <span class="text-muted-foreground text-xs">{line}</span>
        </a>
      {/each}
    </div>
  {/if}

  {#if !data.leads.length}
    <EmptyState icon={Funnel} title={router.query.get("q") || show !== "open" ? "No leads here." : "No leads yet."}
      description="Leads come in from your website's forms (Settings › Leads gives each form its address), or add one after a call.">
      {#snippet actions()}<Button size="sm" onclick={openNew}><Plus />New lead</Button>{/snippet}
    </EmptyState>
  {:else if view === "board"}
    <div class="relative flex max-w-full min-w-0 gap-3 overflow-x-auto pb-2">
      {#each data.stages as stage (stage.id)}
        {@const leads = data.leads.filter((l) => l.stage?.id === stage.id)}
        <section aria-label={stage.name}
          class="bg-muted/72 flex w-72 shrink-0 flex-col gap-2 rounded-2xl p-1 transition-shadow"
          class:ring-2={over === stage.id} class:ring-primary={over === stage.id}
          ondragover={(e) => { e.preventDefault(); over = stage.id; }}
          ondragleave={() => { if (over === stage.id) over = null; }}
          ondrop={(e) => { e.preventDefault(); drop(stage); }}>
          <h2 class="flex items-center justify-between px-2.5 pt-1.5 text-sm font-semibold">
            {stage.name}<span class="text-muted-foreground text-xs font-normal tabular-nums">{leads.length}</span>
          </h2>
          {#each leads as lead (lead.id)}
            {@const badge = badgeOf(lead)}
            <a href={lead.url} draggable="true" ondragstart={() => (dragging = lead)} ondragend={() => (dragging = over = null)}
              class="bg-card hover:border-primary/40 focus-visible:ring-ring flex flex-col gap-1.5 rounded-xl border p-3 text-sm outline-none focus-visible:ring-2"
              class:opacity-50={dragging?.id === lead.id}>
              <span class="flex items-start justify-between gap-2">
                <span class="min-w-0">
                  <span class="block truncate font-medium">{lead.display_name}</span>
                  {#if lead.company && lead.company !== lead.display_name}<span class="text-muted-foreground block truncate text-xs">{lead.company}</span>{/if}
                </span>
                {#if lead.owner}<PersonAvatar person={lead.owner} />{/if}
              </span>
              {#if lead.next_step}
                <span class="text-muted-foreground text-xs">{lead.next_step}{#if lead.next_step_on} · <span class:text-destructive={overdue(lead)} class="tabular-nums">{date(lead.next_step_on)}</span>{/if}</span>
              {/if}
              {#if badge || lead.value}
                <span class="flex items-center gap-2">
                  {#if badge}<StatusBadge status={badge.status} label={badge.label} />{/if}
                  {#if lead.value}<span class="text-muted-foreground ms-auto text-xs tabular-nums">{lead.value}</span>{/if}
                </span>
              {/if}
            </a>
          {:else}
            <p class="text-muted-foreground px-2.5 pb-2 text-xs">Drop a lead here to move it to {stage.name}.</p>
          {/each}
        </section>
      {/each}
    </div>
  {:else}
    <Card.Root class="py-0">
      <Table.Root>
        <Table.Header>
          <Table.Row>
            <Table.Head>Lead</Table.Head>
            <Table.Head class="hidden sm:table-cell">Stage</Table.Head>
            <Table.Head>Follow-up</Table.Head>
            <Table.Head class="hidden md:table-cell">Who</Table.Head>
            <Table.Head class="hidden text-right lg:table-cell">Value</Table.Head>
          </Table.Row>
        </Table.Header>
        <Table.Body>
          {#each data.leads as lead (lead.id)}
            {@const badge = badgeOf(lead)}
            <Table.Row>
              <Table.Cell class="max-w-56 whitespace-normal">
                <a href={lead.url} class="font-medium hover:underline">{lead.display_name}</a>
                <span class="text-muted-foreground block truncate text-xs">
                  {[lead.company !== lead.display_name ? lead.company : null, lead.source].filter(Boolean).join(" · ") || `Came in ${timeAgo(lead.created_at)}`}
                </span>
              </Table.Cell>
              <Table.Cell class="hidden sm:table-cell">{lead.stage_label}</Table.Cell>
              <Table.Cell class="max-w-64 whitespace-normal">
                {#if lead.state === "open"}
                  {#if lead.next_step}
                    <span class="block text-sm">{lead.next_step}</span>
                    {#if lead.next_step_on}<span class="text-xs tabular-nums" class:text-destructive={overdue(lead)} class:text-muted-foreground={!overdue(lead)}>{date(lead.next_step_on)}</span>{/if}
                  {:else}
                    <span class="text-muted-foreground text-sm">None yet</span>
                  {/if}
                {/if}
                {#if badge}<StatusBadge status={badge.status} label={badge.label} class="mt-1" />{/if}
              </Table.Cell>
              <Table.Cell class="hidden md:table-cell">
                {#if lead.owner}<span class="flex items-center gap-2"><PersonAvatar person={lead.owner} />{lead.owner.name}</span>{:else}<span class="text-muted-foreground">Nobody yet</span>{/if}
              </Table.Cell>
              <Table.Cell class="hidden text-right tabular-nums lg:table-cell">{lead.value || ""}</Table.Cell>
            </Table.Row>
          {/each}
        </Table.Body>
      </Table.Root>
    </Card.Root>
    <p class="text-muted-foreground text-xs">{plural(data.leads.length, "lead")}{data.leads.length === 500 ? ", the newest 500: narrow the list to see others" : ""}.</p>
  {/if}
{/if}

<Dialog.Root bind:open={adding}>
  <Dialog.Content class="sm:max-w-lg">
    <form onsubmit={create} class="flex flex-col gap-5">
      <Dialog.Header>
        <Dialog.Title>New lead</Dialog.Title>
        <Dialog.Description>Someone who might become a {session.term("client").toLowerCase()}: a name, email or company at least.</Dialog.Description>
      </Dialog.Header>
      <Field.Group class="grid gap-4 sm:grid-cols-2">
        <Field.Field data-invalid={!!errors.name}>
          <Field.Label for="lead-name">Name</Field.Label>
          <Input id="lead-name" bind:value={form.name} aria-invalid={!!errors.name} autocomplete="off" />
          {#if errors.name}<Field.Error>{errors.name[0]}</Field.Error>{/if}
        </Field.Field>
        <Field.Field>
          <Field.Label for="lead-company">Company</Field.Label>
          <Input id="lead-company" bind:value={form.company} autocomplete="off" />
        </Field.Field>
        <Field.Field data-invalid={!!errors.email}>
          <Field.Label for="lead-email">Email</Field.Label>
          <Input id="lead-email" type="email" bind:value={form.email} aria-invalid={!!errors.email} autocomplete="off" />
          {#if errors.email}<Field.Error>{errors.email[0]}</Field.Error>{/if}
        </Field.Field>
        <Field.Field>
          <Field.Label for="lead-phone">Phone</Field.Label>
          <Input id="lead-phone" type="tel" bind:value={form.phone} autocomplete="off" />
        </Field.Field>
        <Field.Field class="sm:col-span-2">
          <Field.Label for="lead-message">What they need</Field.Label>
          <Textarea id="lead-message" bind:value={form.message} rows={3} />
        </Field.Field>
        <Field.Field>
          <Field.Label for="lead-source">Where they came from</Field.Label>
          <Input id="lead-source" bind:value={form.source} placeholder="Referral, LinkedIn…" />
        </Field.Field>
        <Field.Field data-invalid={!!errors.value_cents}>
          <Field.Label for="lead-value">Value</Field.Label>
          <Input id="lead-value" bind:value={form.value} inputmode="decimal" placeholder="5,000" aria-invalid={!!errors.value_cents} />
          {#if errors.value_cents}<Field.Error>{errors.value_cents[0]}</Field.Error>{/if}
        </Field.Field>
        <Field.Field orientation="horizontal" class="sm:col-span-2">
          <Checkbox id="lead-mine" bind:checked={form.mine} />
          <Field.Label for="lead-mine" class="font-normal">I'll take it</Field.Label>
        </Field.Field>
      </Field.Group>
      <Dialog.Footer>
        <Dialog.Close>{#snippet child({ props })}<Button {...props} type="button" variant="outline">Cancel</Button>{/snippet}</Dialog.Close>
        <Button type="submit" disabled={busy}>Add lead</Button>
      </Dialog.Footer>
    </form>
  </Dialog.Content>
</Dialog.Root>
