<script>
  // One lead (/leads/:id), worked from one page. On the left: its next
  // follow-up (done, or a new one), Log what happened (a call, an email, a
  // meeting or a note, with where it stands after: its stage and the next
  // follow-up, in one save), what they asked for and what their form sent,
  // and its history. On the right: who they are, its stage, who has it and
  // what it's worth, and the ways it ends: won (it becomes a client), lost
  // (with why), or reopened. Email opens a template, filled in, to change
  // and send from your own name.
  import * as Card from "$lib/components/ui/card/index.js";
  import * as Field from "$lib/components/ui/field/index.js";
  import * as Select from "$lib/components/ui/select/index.js";
  import * as Dialog from "$lib/components/ui/dialog/index.js";
  import * as ToggleGroup from "$lib/components/ui/toggle-group/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Textarea } from "$lib/components/ui/textarea/index.js";
  import { Checkbox } from "$lib/components/ui/checkbox/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Mail from "@lucide/svelte/icons/mail";
  import Phone from "@lucide/svelte/icons/phone";
  import Globe from "@lucide/svelte/icons/globe";
  import Check from "@lucide/svelte/icons/check";
  import Trophy from "@lucide/svelte/icons/trophy";
  import X from "@lucide/svelte/icons/x";
  import RotateCcw from "@lucide/svelte/icons/rotate-ccw";
  import Trash from "@lucide/svelte/icons/trash-2";
  import Pencil from "@lucide/svelte/icons/pencil";
  import Hand from "@lucide/svelte/icons/hand";
  import Frame from "$lib/components/Frame.svelte";
  import DatePicker from "$lib/components/DatePicker.svelte";
  import StatusBadge from "$lib/components/StatusBadge.svelte";
  import PersonAvatar from "$lib/components/PersonAvatar.svelte";
  import NotFound from "../../routes/NotFound.svelte";
  import { get, post, patch, del } from "$lib/api.js";
  import { page } from "$lib/page.svelte.js";
  import { session } from "$lib/session.svelte.js";
  import { go } from "$lib/router.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { confirm } from "$lib/confirm.svelte.js";
  import { date, dateTime, timeAgo } from "$lib/format.js";
  import { focusInvalid } from "$lib/forms.js";
  import { ld, badgeOf, kinds, toCents, toAmount } from "./leads.js";

  let { params } = $props();
  // svelte-ignore state_referenced_locally
  const id = params.id;
  let lead = $state(null), missing = $state(false), busy = $state(false), errors = $state({});
  let log = $state({ kind: "call", body: "", stage_id: "", next_step: "", next_step_on: "" });
  let followUp = $state({ next_step: "", next_step_on: "" }), changingFollowUp = $state(false);
  let editing = $state(false), details = $state({});
  let emailing = $state(false), email = $state({ template_id: "", subject: "", body: "", done: false, to: "" });
  let winning = $state(false), win = $state({ client_name: "", work_title: "", work_label: "project" });
  let losing = $state(false), loss = $state({ reason: "", note: "" });

  function take(l) {
    lead = l;
    page.set(l.display_name, [{ label: "Leads", href: "/leads" }]);
    log = { kind: log.kind, body: "", stage_id: String(l.stage?.id || ""), next_step: "", next_step_on: "" };
    followUp = { next_step: l.next_step || "", next_step_on: l.next_step_on || "" };
  }

  function load() {
    return get(ld(`/leads/${id}`)).then((r) => take(r.lead)).catch((e) => { if (e.status === 404) missing = true; else toastError(e); });
  }
  load();

  // Every change answers the lead as it now is.
  async function act(fn, done) {
    busy = true;
    errors = {};
    try {
      const r = await fn();
      take(r.lead);
      if (done) toast(typeof done === "function" ? done(r) : done);
      return true;
    } catch (e) {
      errors = e.errors || {};
      if (!e.errors) toastError(e);
      else focusInvalid();
      return false;
    } finally { busy = false; }
  }

  const change = (fields, done) => act(() => patch(ld(`/leads/${id}`), { lead: fields }), done);

  async function saveLog(e) {
    e.preventDefault();
    const body = { kind: log.kind, body: log.body };
    if (log.stage_id && log.stage_id !== String(lead.stage?.id)) body.stage_id = Number(log.stage_id);
    if (log.next_step || log.next_step_on) Object.assign(body, { next_step: log.next_step, next_step_on: log.next_step_on || null });
    await act(() => post(ld(`/leads/${id}/activities`), { activity: body }), `Logged the ${log.kind}.`);
  }

  async function saveFollowUp(e) {
    e.preventDefault();
    if (await change({ next_step: followUp.next_step, next_step_on: followUp.next_step_on || null }, "Follow-up set.")) changingFollowUp = false;
  }

  function openEdit() {
    details = { name: lead.name || "", email: lead.email || "", phone: lead.phone || "", company: lead.company || "", website: lead.website || "",
      source: lead.source || "", message: lead.message || "", value: toAmount(lead.value_cents) };
    errors = {};
    editing = true;
  }

  async function saveDetails(e) {
    e.preventDefault();
    const { value, ...rest } = details;
    if (await change({ ...rest, value_cents: toCents(value) }, "Saved.")) editing = false;
  }

  async function openEmail(templateID = "") {
    try {
      const r = await get(ld(`/leads/${id}/email`, { template_id: templateID }));
      email = { template_id: r.template_id ? String(r.template_id) : "", subject: r.subject, body: r.body, done: email.done || !!lead.next_step, to: r.to, templates: r.templates };
      errors = {};
      emailing = true;
    } catch (e) { toastError(e); }
  }

  async function sendEmail(e) {
    e.preventDefault();
    const ok = await act(() => post(ld(`/leads/${id}/email`), { email: { subject: email.subject, body: email.body, template_id: email.template_id || null, done: email.done }, confirm: true }), (r) => r.summary);
    if (ok) emailing = false;
  }

  async function saveWin(e) {
    e.preventDefault();
    const ok = await act(() => post(ld(`/leads/${id}/win`), { win: { client_name: win.client_name, work_title: win.work_title, work_label: win.work_label } }), (r) => r.summary);
    if (ok) winning = false;
  }

  async function saveLoss(e) {
    e.preventDefault();
    const ok = await act(() => post(ld(`/leads/${id}/lose`), { reason: loss.reason, note: loss.note }), "Marked lost.");
    if (ok) losing = false;
  }

  async function remove() {
    if (!(await confirm({ title: `Delete ${lead.display_name}?`, message: "It's gone with its history. Mark it lost instead to keep it.", destructive: true, confirmLabel: "Delete" }))) return;
    try { await del(ld(`/leads/${id}`)); toast("Deleted."); go("/leads"); } catch (e) { toastError(e); }
  }

  async function removeEntry(a) {
    if (!(await confirm({ title: "Remove this entry?", message: a.body || a.summary, destructive: true, confirmLabel: "Remove" }))) return;
    try { take((await del(ld(`/leads/${id}/activities/${a.id}`))).lead); } catch (e) { toastError(e); }
  }

  const open = $derived(lead?.state === "open");
  const late = $derived(lead?.attention === "overdue");
  const badge = $derived(lead && badgeOf(lead));
  const stageName = (sid) => lead.stages.find((s) => String(s.id) === sid)?.name || "Pick a stage";
  const labelOf = { project: session.label?.("project") || "Project", work_order: session.label?.("work_order") || "Work order", service: session.label?.("service") || "Service" };

  // Keys: e to change its details, m to email it, l to log something.
  function keys(e) {
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || !lead) return;
    if (["INPUT", "TEXTAREA", "SELECT"].includes(e.target.tagName) || e.target.isContentEditable) return;
    if (e.key === "e") { e.preventDefault(); openEdit(); }
    else if (e.key === "m" && lead.email && lead.state !== "won") { e.preventDefault(); openEmail(); }
    else if (e.key === "l" && open) { e.preventDefault(); document.getElementById("log-body")?.focus(); }
  }
</script>

<svelte:window onkeydown={keys} />

{#if missing}
  <NotFound />
{:else if !lead}
  <Skeleton class="h-64" />
{:else}
  <div class="grid gap-6 lg:grid-cols-3">
    <div class="flex min-w-0 flex-col gap-6 lg:col-span-2">
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div class="min-w-0">
          <h1 class="text-2xl font-bold tracking-tight">{lead.display_name}</h1>
          <p class="text-muted-foreground text-sm">
            {[lead.company !== lead.display_name ? lead.company : null, lead.stage_label, lead.source ? `from ${lead.source}` : null].filter(Boolean).join(" · ")}
            · came in {timeAgo(lead.created_at)}{lead.submissions_count > 1 ? `, ${lead.submissions_count} forms` : ""}
          </p>
          {#if badge}<StatusBadge status={badge.status} label={badge.label} class="mt-2" />{/if}
        </div>
        <div class="flex flex-wrap gap-2">
          {#if lead.email && lead.state !== "won"}<Button variant="outline" size="sm" onclick={() => openEmail()}><Mail />Email</Button>{/if}
          {#if open && !lead.owner}<Button variant="outline" size="sm" disabled={busy} onclick={() => act(() => post(ld(`/leads/${id}/claim`)), "It's yours.")}><Hand />Take it</Button>{/if}
        </div>
      </div>

      {#if lead.state === "won" && lead.client}
        <Card.Root class="border-primary/30">
          <Card.Content class="flex flex-wrap items-center justify-between gap-3 text-start">
            <p class="text-sm">Won {dateTime(lead.closed_at)}: it's <a href={lead.client.url} class="text-primary font-medium underline-offset-4 hover:underline">{lead.client.name}</a> now.</p>
            <Button size="sm" variant="outline" href={lead.client.url}>Open the {session.term("client").toLowerCase()}</Button>
          </Card.Content>
        </Card.Root>
      {/if}

      {#if open}
        <Frame title="Next follow-up">
          {#snippet actions()}
            {#if lead.next_step && !changingFollowUp}
              <Button size="sm" variant="ghost" onclick={() => (changingFollowUp = true)}><Pencil />Change</Button>
            {/if}
          {/snippet}
          {#if lead.next_step && !changingFollowUp}
            <div class="flex flex-wrap items-center justify-between gap-3">
              <div>
                <p class="font-medium">{lead.next_step}</p>
                <p class="text-sm tabular-nums" class:text-destructive={late} class:text-muted-foreground={!late}>
                  {lead.next_step_on ? (late ? `Late: due ${date(lead.next_step_on)}` : `By ${date(lead.next_step_on)}`) : "No date"}
                </p>
              </div>
              <Button size="sm" disabled={busy} onclick={() => change({ done: true }, "Done.")}><Check />Done</Button>
            </div>
          {:else}
            <form onsubmit={saveFollowUp} class="flex flex-col gap-3 sm:flex-row sm:items-end">
              <Field.Field class="flex-1" data-invalid={!!errors.next_step}>
                <Field.Label for="fu-step">What to do next</Field.Label>
                <Input id="fu-step" bind:value={followUp.next_step} placeholder="Send the proposal" />
              </Field.Field>
              <Field.Field class="sm:w-44" data-invalid={!!errors.next_step_on}>
                <Field.Label for="fu-on">By</Field.Label>
                <DatePicker id="fu-on" bind:value={followUp.next_step_on} />
              </Field.Field>
              <div class="flex gap-2">
                {#if changingFollowUp}<Button type="button" variant="outline" onclick={() => (changingFollowUp = false)}>Cancel</Button>{/if}
                <Button type="submit" disabled={busy || !followUp.next_step}>Set</Button>
              </div>
            </form>
            {#if !lead.next_step}<p class="text-muted-foreground mt-2 text-xs">Nothing planned. A lead with a follow-up doesn't go cold.</p>{/if}
          {/if}
        </Frame>
      {/if}

      {#if lead.state !== "won"}
      <Frame title="Log what happened">
        <form onsubmit={saveLog} class="flex flex-col gap-4">
          <ToggleGroup.Root type="single" variant="outline" size="sm" value={log.kind} onValueChange={(v) => v && (log.kind = v)} aria-label="What it was" class="flex-wrap">
            {#each kinds as k (k.value)}<ToggleGroup.Item value={k.value}>{k.label}</ToggleGroup.Item>{/each}
          </ToggleGroup.Root>
          <Field.Field data-invalid={!!errors.body}>
            <Field.Label for="log-body" class="sr-only">What was said</Field.Label>
            <Textarea id="log-body" bind:value={log.body} rows={3} aria-invalid={!!errors.body}
              placeholder={log.kind === "note" ? "A note for the team" : "What was said, what they want, what was agreed"} />
            {#if errors.body}<Field.Error>{errors.body[0]}</Field.Error>{/if}
          </Field.Field>
          {#if open}
            <div class="grid gap-3 sm:grid-cols-[1fr_2fr_auto]">
              <Field.Field>
                <Field.Label for="log-stage">Stage</Field.Label>
                <Select.Root type="single" bind:value={log.stage_id}>
                  <Select.Trigger id="log-stage" class="w-full">{stageName(log.stage_id)}</Select.Trigger>
                  <Select.Content>{#each lead.stages as s (s.id)}<Select.Item value={String(s.id)}>{s.name}</Select.Item>{/each}</Select.Content>
                </Select.Root>
              </Field.Field>
              <Field.Field>
                <Field.Label for="log-next">Next follow-up</Field.Label>
                <Input id="log-next" bind:value={log.next_step} placeholder={lead.next_step ? `Keep: ${lead.next_step}` : "What's next"} />
              </Field.Field>
              <Field.Field data-invalid={!!errors.next_step_on}>
                <Field.Label for="log-on">By</Field.Label>
                <DatePicker id="log-on" bind:value={log.next_step_on} class="sm:w-40" />
              </Field.Field>
            </div>
          {/if}
          <div class="flex justify-end">
            <Button type="submit" disabled={busy || !log.body.trim()}>Log {kinds.find((k) => k.value === log.kind)?.label.toLowerCase()}</Button>
          </div>
        </form>
      </Frame>
      {/if}

      {#if lead.message || Object.keys(lead.details || {}).length}
        <Frame title="What they asked for">
          {#if lead.message}<p class="text-sm whitespace-pre-line">{lead.message}</p>{/if}
          {#if Object.keys(lead.details || {}).length}
            <dl class="mt-3 grid gap-x-4 gap-y-1.5 text-sm sm:grid-cols-[auto_1fr]">
              {#each Object.entries(lead.details) as [k, v] (k)}
                <dt class="text-muted-foreground">{k.replaceAll("_", " ")}</dt><dd class="min-w-0 break-words">{v}</dd>
              {/each}
            </dl>
          {/if}
          {#if lead.referrer_name || lead.referrer_email}
            <p class="text-muted-foreground mt-3 text-sm">Referred by {lead.referrer_name || lead.referrer_email}{lead.referrer_name && lead.referrer_email ? ` (${lead.referrer_email})` : ""}.</p>
          {/if}
        </Frame>
      {/if}

      <Frame title="History" flush>
        <ol class="divide-y">
          {#each lead.activities as a (a.id)}
            <li class="flex gap-3 px-4 py-3" data-nav-item>
              <PersonAvatar person={a.user || { name: a.author }} />
              <div class="min-w-0 flex-1">
                <p class="text-sm"><span class="font-medium">{a.author}</span> {a.summary} <span class="text-muted-foreground text-xs" title={dateTime(a.created_at)}>· {timeAgo(a.created_at)}</span></p>
                {#if a.body}<p class="text-muted-foreground mt-1 text-sm whitespace-pre-line">{a.body}</p>{/if}
              </div>
              {#if a.removable}
                <Button size="icon-sm" variant="ghost" aria-label="Remove this entry" onclick={() => removeEntry(a)}><Trash /></Button>
              {/if}
            </li>
          {/each}
        </ol>
      </Frame>
    </div>

    <div class="flex flex-col gap-6">
      <Card.Root>
        <Card.Header class="flex items-center justify-between">
          <Card.Title>Details</Card.Title>
          <Button size="sm" variant="ghost" onclick={openEdit}><Pencil />Edit</Button>
        </Card.Header>
        <Card.Content class="flex flex-col gap-4 text-sm">
          <div class="flex flex-col gap-1.5">
            {#if lead.name}<p class="font-medium">{lead.name}</p>{/if}
            {#if lead.company}<p>{lead.company}</p>{/if}
            {#if lead.email}<a href={`mailto:${lead.email}`} class="flex items-center gap-2 hover:underline"><Mail class="text-muted-foreground size-4" />{lead.email}</a>{/if}
            {#if lead.phone}<a href={`tel:${lead.phone}`} class="flex items-center gap-2 hover:underline"><Phone class="text-muted-foreground size-4" />{lead.phone}</a>{/if}
            {#if lead.website}<a href={/^https?:/.test(lead.website) ? lead.website : `https://${lead.website}`} target="_blank" rel="noreferrer" class="flex items-center gap-2 hover:underline"><Globe class="text-muted-foreground size-4" />{lead.website}</a>{/if}
          </div>
          {#if open}
            <Field.Field>
              <Field.Label for="side-stage">Stage</Field.Label>
              <Select.Root type="single" value={String(lead.stage?.id || "")} onValueChange={(v) => change({ stage_id: Number(v) }, `Moved to ${stageName(v)}.`)}>
                <Select.Trigger id="side-stage" class="w-full">{lead.stage?.name || "Pick a stage"}</Select.Trigger>
                <Select.Content>{#each lead.stages as s (s.id)}<Select.Item value={String(s.id)}>{s.name}</Select.Item>{/each}</Select.Content>
              </Select.Root>
            </Field.Field>
            <Field.Field>
              <Field.Label for="side-owner">Who has it</Field.Label>
              <Select.Root type="single" value={String(lead.owner?.id || "")} onValueChange={(v) => change({ owner_id: v || null }, v ? "Given to " + (lead.people.find((p) => String(p.id) === v)?.name || "them") + "." : "Nobody has it now.")}>
                <Select.Trigger id="side-owner" class="w-full">{lead.owner?.name || "Nobody yet"}</Select.Trigger>
                <Select.Content>
                  <Select.Item value="">Nobody yet</Select.Item>
                  {#each lead.people as p (p.id)}<Select.Item value={String(p.id)}>{p.name}</Select.Item>{/each}
                </Select.Content>
              </Select.Root>
            </Field.Field>
          {:else if lead.owner}
            <p><span class="text-muted-foreground">Who had it:</span> {lead.owner.name}</p>
          {/if}
          <p><span class="text-muted-foreground">Value:</span> <span class="tabular-nums">{lead.value || "Not set"}</span></p>
        </Card.Content>
      </Card.Root>

      <Card.Root>
        <Card.Header><Card.Title>{open ? "Close it out" : "Closed"}</Card.Title></Card.Header>
        <Card.Content class="flex flex-col gap-2">
          {#if open}
            {#if lead.can.win}
              <Button disabled={busy} onclick={() => { win = { client_name: lead.company || lead.display_name, work_title: "", work_label: "project" }; errors = {}; winning = true; }}><Trophy />Won: make them a {session.term("client").toLowerCase()}</Button>
            {/if}
            <Button variant="outline" disabled={busy} onclick={() => { loss = { reason: "", note: "" }; losing = true; }}><X />Lost</Button>
          {:else if lead.state === "lost"}
            <p class="text-muted-foreground text-sm">Lost {dateTime(lead.closed_at)}: {lead.lost_reason_label?.toLowerCase() || "no reason given"}.</p>
            <Button variant="outline" disabled={busy} onclick={() => act(() => post(ld(`/leads/${id}/reopen`)), "Reopened.")}><RotateCcw />Reopen</Button>
          {:else}
            <p class="text-muted-foreground text-sm">Won {dateTime(lead.closed_at)}.</p>
          {/if}
          {#if lead.can.delete}
            <Button variant="ghost" class="text-destructive" onclick={remove}><Trash />Delete</Button>
          {/if}
        </Card.Content>
      </Card.Root>
    </div>
  </div>

  <Dialog.Root bind:open={editing}>
    <Dialog.Content class="sm:max-w-lg">
      <form onsubmit={saveDetails} class="flex flex-col gap-5">
        <Dialog.Header><Dialog.Title>Change {lead.display_name}</Dialog.Title></Dialog.Header>
        <Field.Group class="grid gap-4 sm:grid-cols-2">
          {#each [["name", "Name", "text"], ["company", "Company", "text"], ["email", "Email", "email"], ["phone", "Phone", "tel"], ["website", "Website", "text"], ["source", "Where they came from", "text"]] as [k, label, type] (k)}
            <Field.Field data-invalid={!!errors[k]}>
              <Field.Label for={`ed-${k}`}>{label}</Field.Label>
              <Input id={`ed-${k}`} {type} bind:value={details[k]} aria-invalid={!!errors[k]} autocomplete="off" />
              {#if errors[k]}<Field.Error>{errors[k][0]}</Field.Error>{/if}
            </Field.Field>
          {/each}
          <Field.Field data-invalid={!!errors.value_cents}>
            <Field.Label for="ed-value">Value</Field.Label>
            <Input id="ed-value" bind:value={details.value} inputmode="decimal" placeholder="5,000" aria-invalid={!!errors.value_cents} />
            {#if errors.value_cents}<Field.Error>{errors.value_cents[0]}</Field.Error>{/if}
          </Field.Field>
          <Field.Field class="sm:col-span-2">
            <Field.Label for="ed-message">What they need</Field.Label>
            <Textarea id="ed-message" bind:value={details.message} rows={4} />
          </Field.Field>
        </Field.Group>
        <Dialog.Footer>
          <Dialog.Close>{#snippet child({ props })}<Button {...props} type="button" variant="outline">Cancel</Button>{/snippet}</Dialog.Close>
          <Button type="submit" disabled={busy}>Save</Button>
        </Dialog.Footer>
      </form>
    </Dialog.Content>
  </Dialog.Root>

  <Dialog.Root bind:open={emailing}>
    <Dialog.Content class="sm:max-w-xl">
      <form onsubmit={sendEmail} class="flex flex-col gap-5">
        <Dialog.Header>
          <Dialog.Title>Email {lead.display_name}</Dialog.Title>
          <Dialog.Description>To {email.to}, from your name. Replies come to you, and a copy lands in your inbox.</Dialog.Description>
        </Dialog.Header>
        <Field.Group>
          {#if email.templates?.length}
            <Field.Field>
              <Field.Label for="em-template">Start from</Field.Label>
              <Select.Root type="single" value={email.template_id} onValueChange={(v) => openEmail(v)}>
                <Select.Trigger id="em-template" class="w-full">{email.templates.find((t) => String(t.id) === email.template_id)?.name || "A template"}</Select.Trigger>
                <Select.Content>{#each email.templates as t (t.id)}<Select.Item value={String(t.id)}>{t.name}</Select.Item>{/each}</Select.Content>
              </Select.Root>
            </Field.Field>
          {/if}
          <Field.Field data-invalid={!!errors.subject}>
            <Field.Label for="em-subject">Subject</Field.Label>
            <Input id="em-subject" bind:value={email.subject} aria-invalid={!!errors.subject} />
            {#if errors.subject}<Field.Error>{errors.subject[0]}</Field.Error>{/if}
          </Field.Field>
          <Field.Field data-invalid={!!errors.body}>
            <Field.Label for="em-body">Message</Field.Label>
            <Textarea id="em-body" bind:value={email.body} rows={10} aria-invalid={!!errors.body} />
            {#if errors.body}<Field.Error>{errors.body[0]}</Field.Error>{:else}<Field.Description>Fill in the … before sending.</Field.Description>{/if}
          </Field.Field>
          {#if lead.next_step}
            <Field.Field orientation="horizontal">
              <Checkbox id="em-done" bind:checked={email.done} />
              <Field.Label for="em-done" class="font-normal">This does the follow-up: {lead.next_step}</Field.Label>
            </Field.Field>
          {/if}
        </Field.Group>
        <Dialog.Footer>
          <Dialog.Close>{#snippet child({ props })}<Button {...props} type="button" variant="outline">Cancel</Button>{/snippet}</Dialog.Close>
          <Button type="submit" disabled={busy || !email.subject || !email.body}><Mail />Send</Button>
        </Dialog.Footer>
      </form>
    </Dialog.Content>
  </Dialog.Root>

  <Dialog.Root bind:open={winning}>
    <Dialog.Content class="sm:max-w-md">
      <form onsubmit={saveWin} class="flex flex-col gap-5">
        <Dialog.Header>
          <Dialog.Title>Won: make them a {session.term("client").toLowerCase()}</Dialog.Title>
          <Dialog.Description>
            Makes the {session.term("client").toLowerCase()}{lead.name || lead.email ? `, ${lead.name || lead.email} as their contact,` : ""} and a note with the story so far. Then write their proposal on it.
          </Dialog.Description>
        </Dialog.Header>
        <Field.Group>
          <Field.Field data-invalid={!!errors.name}>
            <Field.Label for="win-name">{session.term("client")} name</Field.Label>
            <Input id="win-name" bind:value={win.client_name} aria-invalid={!!errors.name} />
            {#if errors.name}<Field.Error>{errors.name[0] === "has already been taken" ? `There's a ${session.term("client").toLowerCase()} called that already: name this one differently.` : errors.name[0]}</Field.Error>{/if}
          </Field.Field>
          <Field.Field>
            <Field.Label for="win-work">First piece of work <span class="text-muted-foreground font-normal">(optional)</span></Field.Label>
            <Input id="win-work" bind:value={win.work_title} placeholder="Website rebuild" />
          </Field.Field>
          {#if win.work_title}
            <Field.Field>
              <Field.Label for="win-label">It's a</Field.Label>
              <Select.Root type="single" bind:value={win.work_label}>
                <Select.Trigger id="win-label" class="w-full">{labelOf[win.work_label]}</Select.Trigger>
                <Select.Content>{#each Object.entries(labelOf) as [v, l] (v)}<Select.Item value={v}>{l}</Select.Item>{/each}</Select.Content>
              </Select.Root>
            </Field.Field>
          {/if}
        </Field.Group>
        <Dialog.Footer>
          <Dialog.Close>{#snippet child({ props })}<Button {...props} type="button" variant="outline">Cancel</Button>{/snippet}</Dialog.Close>
          <Button type="submit" disabled={busy || !win.client_name.trim()}><Trophy />Mark won</Button>
        </Dialog.Footer>
      </form>
    </Dialog.Content>
  </Dialog.Root>

  <Dialog.Root bind:open={losing}>
    <Dialog.Content class="sm:max-w-md">
      <form onsubmit={saveLoss} class="flex flex-col gap-5">
        <Dialog.Header>
          <Dialog.Title>Mark {lead.display_name} lost</Dialog.Title>
          <Dialog.Description>It stays here, and opens again if they write in.</Dialog.Description>
        </Dialog.Header>
        <Field.Group>
          <Field.Field>
            <Field.Label for="loss-reason">Why</Field.Label>
            <Select.Root type="single" bind:value={loss.reason}>
              <Select.Trigger id="loss-reason" class="w-full">{lead.lost_reasons.find((r) => r.value === loss.reason)?.label || "Pick a reason"}</Select.Trigger>
              <Select.Content>{#each lead.lost_reasons as r (r.value)}<Select.Item value={r.value}>{r.label}</Select.Item>{/each}</Select.Content>
            </Select.Root>
          </Field.Field>
          <Field.Field>
            <Field.Label for="loss-note">More <span class="text-muted-foreground font-normal">(optional)</span></Field.Label>
            <Textarea id="loss-note" bind:value={loss.note} rows={3} />
          </Field.Field>
        </Field.Group>
        <Dialog.Footer>
          <Dialog.Close>{#snippet child({ props })}<Button {...props} type="button" variant="outline">Cancel</Button>{/snippet}</Dialog.Close>
          <Button type="submit" variant="destructive" disabled={busy || !loss.reason}>Mark lost</Button>
        </Dialog.Footer>
      </form>
    </Dialog.Content>
  </Dialog.Root>
{/if}
