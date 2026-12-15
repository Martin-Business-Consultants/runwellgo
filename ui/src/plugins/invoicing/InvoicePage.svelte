<script>
  // One invoice (/invoices/:id). A draft is reviewed here: who it goes to,
  // when it's due, its lines and a note, then Send (posted to QuickBooks and
  // emailed) or Discard. A sent one shows as the client sees it, with when
  // it went, whether they opened it and paid, its pay link, and Email again.
  import * as Card from "$lib/components/ui/card/index.js";
  import * as Field from "$lib/components/ui/field/index.js";
  import * as Select from "$lib/components/ui/select/index.js";
  import * as Alert from "$lib/components/ui/alert/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Textarea } from "$lib/components/ui/textarea/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Plus from "@lucide/svelte/icons/plus";
  import X from "@lucide/svelte/icons/x";
  import Send from "@lucide/svelte/icons/send";
  import Mail from "@lucide/svelte/icons/mail";
  import ExternalLink from "@lucide/svelte/icons/external-link";
  import TriangleAlert from "@lucide/svelte/icons/triangle-alert";
  import DatePicker from "$lib/components/DatePicker.svelte";
  import CopyButton from "$lib/components/CopyButton.svelte";
  import StatusBadge from "$lib/components/StatusBadge.svelte";
  import NotFound from "../../routes/NotFound.svelte";
  import InvoiceDocument from "./InvoiceDocument.svelte";
  import { get, post, patch, del } from "$lib/api.js";
  import { page } from "$lib/page.svelte.js";
  import { session } from "$lib/session.svelte.js";
  import { go } from "$lib/router.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { confirm } from "$lib/confirm.svelte.js";
  import { money, date, dateTime, timeAgo } from "$lib/format.js";
  import { focusInvalid } from "$lib/forms.js";
  import { iv, badgeStatus, toCents, toAmount } from "./inv.js";

  let { params } = $props();
  // svelte-ignore state_referenced_locally
  const id = params.id;
  let inv = $state(null), missing = $state(false), busy = $state(false), errors = $state({});
  let form = $state({ contact_id: "", due_on: "", memo: "", lines: [] });

  function take(i) {
    inv = i;
    form = {
      contact_id: String(i.contact_id ?? i.send_to?.id ?? ""),
      due_on: i.due_on || "",
      memo: i.memo || "",
      lines: i.lines.map((l) => ({ description: l.description, amount: toAmount(l.amount_cents) })),
    };
    page.set(i.status === "draft" ? `Draft for ${i.client.name}` : i.label, [{ label: "Invoices", href: "/invoices" }]);
  }

  function load() {
    return get(iv(`/invoices/${id}`)).then((r) => take(r.invoice)).catch((e) => { if (e.status === 404) missing = true; else toastError(e); });
  }
  load();

  const total = $derived(form.lines.reduce((s, l) => s + (toCents(l.amount) ?? 0), 0));
  const contactName = $derived(inv?.contacts.find((c) => String(c.id) === form.contact_id));
  const dirty = $derived(inv && inv.status === "draft" && JSON.stringify(form) !== JSON.stringify({
    contact_id: String(inv.contact_id ?? inv.send_to?.id ?? ""), due_on: inv.due_on || "", memo: inv.memo || "",
    lines: inv.lines.map((l) => ({ description: l.description, amount: toAmount(l.amount_cents) })),
  }));

  async function save(e) {
    e?.preventDefault();
    errors = {};
    const lines = form.lines.filter((l) => l.description.trim() || l.amount !== "");
    if (lines.some((l) => toCents(l.amount) == null)) { errors = { lines: ["need an amount like 1200 or 1,200.50"] }; focusInvalid(); return false; }
    busy = true;
    try {
      const r = await patch(iv(`/invoices/${id}`), { invoice: {
        contact_id: form.contact_id ? Number(form.contact_id) : null, due_on: form.due_on, memo: form.memo,
        lines: lines.map((l) => ({ description: l.description.trim(), amount_cents: toCents(l.amount) })),
      } });
      take(r.invoice);
      if (e) toast(r.summary);
      return true;
    } catch (err) {
      errors = err.errors || {};
      if (!Object.keys(errors).length) toastError(err); else focusInvalid();
      return false;
    } finally { busy = false; }
  }

  async function send() {
    if (dirty && !(await save())) return;
    const to = inv.send_to;
    if (!(await confirm({ title: `Send ${money(inv.total_cents)} to ${inv.client.name}?`,
      message: `It’s posted to QuickBooks, which numbers it, and emailed to ${to ? `${to.name} (${to.email})` : "their contact"} with a link to pay by ${date(inv.due_on)}.`,
      confirmLabel: "Send invoice" }))) return;
    busy = true;
    try { const r = await post(iv(`/invoices/${id}/send`), { confirm: true }); take(r.invoice); toast(r.summary); }
    catch (err) { toastError(err); load(); }
    busy = false;
  }

  async function resend() {
    if (!(await confirm({ title: `Email ${inv.label} again?`, message: `It goes to ${inv.sent_to}, as a reminder with the link to pay.`, confirmLabel: "Email it" }))) return;
    try { toast((await post(iv(`/invoices/${id}/email`), { confirm: true })).summary); load(); } catch (err) { toastError(err); }
  }

  async function discard() {
    const service = inv.kind === "recurring";
    if (!(await confirm({ title: "Discard this draft?", message: inv.kind === "ads" ? "Nothing is sent, and Ads marks the month not billed (restore it there to draft it again)." : service ? "Nothing is sent, and this period isn’t drafted again." : "Nothing is sent. You can draft it again from its tab.", confirmLabel: "Discard", destructive: true }))) return;
    try { toast((await del(iv(`/invoices/${id}`))).summary); go("/invoices"); } catch (err) { toastError(err); }
  }

  const doc = $derived(inv && {
    ...inv, from: session.brand, bill_to: inv.client.name, paid: money(inv.total_cents - inv.balance_cents),
  });
</script>

{#if missing}
  <NotFound title="Couldn’t find that invoice" back={{ href: "/invoices", label: "Every invoice" }} />
{:else if !inv}
  <Skeleton class="h-96 w-full" />
{:else}
  <div class="grid gap-4 lg:grid-cols-3">
    <div class="flex min-w-0 flex-col gap-4 lg:col-span-2">
      {#if inv.last_error}
        <Alert.Root variant="destructive">
          <TriangleAlert />
          <Alert.Title>The last try didn’t finish</Alert.Title>
          <Alert.Description><p>{inv.last_error}</p></Alert.Description>
        </Alert.Root>
      {/if}

      {#if inv.status === "draft"}
        <Card.Root>
          <Card.Header>
            <Card.Title><h2>Review</h2></Card.Title>
            <Card.Description>Check who it goes to, when it’s due and what it says. Nothing reaches the {session.term("client").toLowerCase()} until you send it.</Card.Description>
          </Card.Header>
          <Card.Content>
            <form onsubmit={save} class="flex flex-col gap-6">
              <div class="grid gap-4 sm:grid-cols-2">
                <Field.Field data-invalid={!!errors.contact_id}>
                  <Field.Label for="inv-contact">Send to</Field.Label>
                  <Select.Root type="single" bind:value={form.contact_id}>
                    <Select.Trigger id="inv-contact" class="w-full">{contactName ? `${contactName.name} · ${contactName.email}` : "Choose a contact"}</Select.Trigger>
                    <Select.Content>
                      {#each inv.contacts as c (c.id)}<Select.Item value={String(c.id)}>{c.name} · {c.email}</Select.Item>{/each}
                    </Select.Content>
                  </Select.Root>
                  {#if !inv.contacts.length}<Field.Description>No contact of theirs has an email address. <a href={`/clients/${inv.client.id}`} class="underline underline-offset-4">Add one</a>.</Field.Description>{/if}
                  {#if errors.contact_id}<Field.Error>Contact {errors.contact_id[0]}</Field.Error>{/if}
                </Field.Field>
                <Field.Field data-invalid={!!errors.due_on}>
                  <Field.Label for="inv-due">Due</Field.Label>
                  <DatePicker id="inv-due" bind:value={form.due_on} clearable={false} invalid={!!errors.due_on} />
                  {#if errors.due_on}<Field.Error>Due date {errors.due_on[0]}</Field.Error>{/if}
                </Field.Field>
              </div>

              <fieldset class="flex flex-col gap-2" data-invalid={!!errors.lines || undefined}>
                <legend class="mb-2 text-sm font-medium">Lines</legend>
                {#each form.lines as l, i (i)}
                  <div class="flex items-start gap-2">
                    <Input bind:value={l.description} placeholder="What it’s for" aria-label={`Line ${i + 1}: what it’s for`} class="flex-1" aria-invalid={!!errors.lines} />
                    <Input bind:value={l.amount} inputmode="decimal" placeholder="0.00" aria-label={`Line ${i + 1}: amount`} class="w-32 text-right tabular-nums" aria-invalid={!!errors.lines} />
                    <Button variant="ghost" size="icon" aria-label={`Remove line ${i + 1}`} disabled={form.lines.length === 1} onclick={() => form.lines.splice(i, 1)}><X /></Button>
                  </div>
                {/each}
                {#if errors.lines}<p class="text-destructive text-sm">Lines {errors.lines[0]}</p>{/if}
                <div class="flex items-center justify-between gap-2">
                  <Button variant="ghost" size="sm" onclick={() => form.lines.push({ description: "", amount: "" })}><Plus />Add a line</Button>
                  <p class="text-sm font-semibold tabular-nums">Total {money(total)}</p>
                </div>
              </fieldset>

              <Field.Field>
                <Field.Label for="inv-memo">Note on the invoice</Field.Label>
                <Textarea id="inv-memo" bind:value={form.memo} rows={2} placeholder="Optional: a thank-you, a reference, how else to pay" />
              </Field.Field>

              <div class="flex flex-wrap gap-2">
                <Button type="submit" variant="outline" disabled={busy || !dirty}>Save draft</Button>
              </div>
            </form>
          </Card.Content>
        </Card.Root>
      {:else}
        <InvoiceDocument inv={doc} headingLevel={2} />
      {/if}
    </div>

    <div class="flex flex-col gap-4">
      <Card.Root>
        <Card.Header><Card.Title>Details</Card.Title></Card.Header>
        <Card.Content>
          <dl class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-sm">
            <dt class="text-muted-foreground">Status</dt><dd><StatusBadge status={badgeStatus(inv.status)} label={inv.status_label} /></dd>
            <dt class="text-muted-foreground">{session.term("client")}</dt><dd><a href={`/clients/${inv.client.id}?tab=invoicing`} class="hover:underline">{inv.client.name}</a></dd>
            {#if inv.engagement}
              <dt class="text-muted-foreground">For</dt><dd><a href={`/engagements/${inv.engagement.ref}?tab=invoicing`} class="hover:underline">{inv.engagement.ref} {inv.engagement.title}</a></dd>
            {/if}
            <dt class="text-muted-foreground">Kind</dt><dd>{inv.kind_label}</dd>
            {#if inv.status !== "draft"}
              <dt class="text-muted-foreground">Amount</dt><dd class="tabular-nums">{inv.total}{inv.balance_cents > 0 && inv.balance_cents < inv.total_cents ? `, ${inv.balance} due` : ""}</dd>
              <dt class="text-muted-foreground">Sent</dt><dd>{inv.sent_at ? dateTime(inv.sent_at) : ""}{inv.sent_by ? ` by ${inv.sent_by}` : ""}</dd>
              <dt class="text-muted-foreground">To</dt><dd class="break-all">{inv.sent_to}</dd>
              <dt class="text-muted-foreground">Opened</dt><dd>{inv.viewed_at ? timeAgo(inv.viewed_at) : "Not yet"}</dd>
              {#if inv.paid_at}<dt class="text-muted-foreground">Paid</dt><dd>{dateTime(inv.paid_at)}</dd>{/if}
            {:else}
              <dt class="text-muted-foreground">Drafted by</dt><dd>{inv.created_by || "Runwell"}</dd>
            {/if}
          </dl>
        </Card.Content>
      </Card.Root>

      {#if inv.status === "draft"}
        <Card.Root>
          <Card.Header><Card.Title>Send</Card.Title></Card.Header>
          <Card.Content class="flex flex-col gap-3 text-sm">
            {#if inv.blocker}
              <p class="text-muted-foreground">{inv.blocker}</p>
            {:else}
              <p>Posts it to QuickBooks and emails it to {inv.send_to?.name} with a link to pay.</p>
            {/if}
            <div class="flex flex-wrap gap-2">
              <Button onclick={send} disabled={busy || !!inv.blocker}><Send />Send invoice</Button>
              <Button variant="ghost" class="text-destructive" onclick={discard} disabled={busy}>Discard</Button>
            </div>
          </Card.Content>
        </Card.Root>
      {:else if inv.status !== "void"}
        <Card.Root>
          <Card.Header><Card.Title>The client’s copy</Card.Title></Card.Header>
          <Card.Content class="flex flex-col gap-3 text-sm">
            <p class="text-muted-foreground">The page their email links to, where they can pay, print or save it.</p>
            <div class="flex flex-wrap gap-2">
              <Button href={inv.url} target="_blank" rel="noopener" variant="outline" size="sm"><ExternalLink />Open it</Button>
              <CopyButton text={inv.url} label="Copy link" />
              {#if inv.status !== "paid"}<Button variant="outline" size="sm" onclick={resend}><Mail />Email again</Button>{/if}
            </div>
            {#if !inv.payment_link && inv.status !== "paid"}
              <p class="text-muted-foreground text-xs">QuickBooks gave no pay link, so there’s no Pay button. Switch on QuickBooks Payments in QuickBooks; the next sync picks it up.</p>
            {/if}
          </Card.Content>
        </Card.Root>
      {/if}
    </div>
  </div>
{/if}
