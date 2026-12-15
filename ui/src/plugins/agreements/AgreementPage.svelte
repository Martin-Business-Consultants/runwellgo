<script>
  // One proposal or contract (/agreements/:id). A draft is written here: its
  // words (Write, or Preview in its look), title, kind, look, price and
  // whether it asks for a signature; then Send, to the contacts chosen. A
  // sent one shows as the client sees it, with who it went to and opened
  // it, Withdraw, Record a signature given another way, and Duplicate (the
  // way to change one that's been sent). The PDF is a click away throughout.
  import * as Card from "$lib/components/ui/card/index.js";
  import * as Field from "$lib/components/ui/field/index.js";
  import * as Select from "$lib/components/ui/select/index.js";
  import * as Tabs from "$lib/components/ui/tabs/index.js";
  import * as Dialog from "$lib/components/ui/dialog/index.js";
  import * as Alert from "$lib/components/ui/alert/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Textarea } from "$lib/components/ui/textarea/index.js";
  import { Switch } from "$lib/components/ui/switch/index.js";
  import { Checkbox } from "$lib/components/ui/checkbox/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Send from "@lucide/svelte/icons/send";
  import Copy from "@lucide/svelte/icons/copy";
  import FileDown from "@lucide/svelte/icons/file-down";
  import Undo from "@lucide/svelte/icons/undo-2";
  import PenLine from "@lucide/svelte/icons/pen-line";
  import Trash from "@lucide/svelte/icons/trash-2";
  import TriangleAlert from "@lucide/svelte/icons/triangle-alert";
  import TiptapEditor from "$lib/components/TiptapEditor.svelte";
  import StatusBadge from "$lib/components/StatusBadge.svelte";
  import NotFound from "../../routes/NotFound.svelte";
  import Paper from "./Paper.svelte";
  import { get, post, patch, del } from "$lib/api.js";
  import { page } from "$lib/page.svelte.js";
  import { session } from "$lib/session.svelte.js";
  import { go } from "$lib/router.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { confirm } from "$lib/confirm.svelte.js";
  import { dateTime, timeAgo, plural } from "$lib/format.js";
  import { focusInvalid } from "$lib/forms.js";
  import { ag, badgeStatus, cadences, toCents, toAmount } from "./agr.js";

  let { params } = $props();
  // svelte-ignore state_referenced_locally
  const id = params.id;
  let doc = $state(null), missing = $state(false), busy = $state(false), errors = $state({});
  let looks = $state([]), kinds = $state([]), view = $state("write");
  let form = $state({}), saved = $state("");
  let sending = $state(false), chosen = $state([]);
  let recording = $state(false), signature = $state({ name: "", contact_id: "", note: "" });

  const formOf = (d) => ({
    title: d.title, body: d.body || "", kind: d.kind, style_id: d.style_id ? String(d.style_id) : "",
    signature_required: d.signature_required, amount: toAmount(d.price?.amount_cents), cadence: d.price?.cadence || "",
    deposit_percent: d.price?.deposit_percent ? String(d.price.deposit_percent) : "",
  });

  function take(d) {
    doc = d;
    form = formOf(d);
    saved = JSON.stringify(form);
    page.set(d.title, [{ label: "Proposals and contracts", href: "/agreements" }]);
  }

  function load() {
    return get(ag(`/documents/${id}`)).then((r) => take(r.agreement)).catch((e) => { if (e.status === 404) missing = true; else toastError(e); });
  }
  load();
  get(ag("/styles")).then((r) => (looks = r.styles.filter((s) => !s.archived))).catch(() => {});
  get(ag("/templates")).then((r) => (kinds = r.kinds)).catch(() => {});

  const draft = $derived(doc?.state === "draft");
  const dirty = $derived(draft && JSON.stringify(form) !== saved);
  const look = $derived(looks.find((s) => String(s.id) === form.style_id));
  // The draft as it would read, for Preview.
  const previewDoc = $derived(doc && {
    ...doc, title: form.title, kind_label: kinds.find((k) => k.value === form.kind)?.label || doc.kind_label,
    signature_required: form.signature_required, style: look || doc.style,
    price: toCents(form.amount) == null ? null : { amount: (toCents(form.amount) / 100).toLocaleString(undefined, { style: "currency", currency: "USD" }), cadence: form.cadence || null,
      deposit_percent: Number(form.deposit_percent) || 0, deposit: ((toCents(form.amount) * (Number(form.deposit_percent) || 0)) / 10000).toLocaleString(undefined, { style: "currency", currency: "USD" }) },
  });

  async function save(quiet = false) {
    busy = true; errors = {};
    try {
      const cents = form.amount === "" ? null : toCents(form.amount);
      if (form.amount !== "" && cents == null) { errors = { amount_cents: ["isn’t an amount"] }; busy = false; focusInvalid(); return false; }
      const r = await patch(ag(`/documents/${id}`), { agreement: {
        title: form.title, body: form.body, kind: form.kind, style_id: form.style_id ? Number(form.style_id) : null,
        signature_required: form.signature_required, amount_cents: cents, cadence: form.cadence, deposit_percent: Number(form.deposit_percent) || 0,
      } });
      take(r.agreement);
      if (!quiet) toast("Saved.");
      busy = false;
      return true;
    } catch (err) {
      errors = err.errors || {};
      if (!Object.keys(errors).length) toastError(err); else focusInvalid();
      busy = false;
      return false;
    }
  }

  async function openSend() {
    if (dirty && !(await save(true))) return;
    chosen = (doc.possible_recipients || []).map((c) => c.id);
    sending = true;
  }

  async function send(e) {
    e.preventDefault();
    busy = true;
    try {
      const r = await post(ag(`/documents/${id}/send`), { contact_ids: chosen });
      sending = false;
      take(r.agreement);
      toast(r.summary);
    } catch (err) { toastError(err); }
    busy = false;
  }

  async function duplicate() {
    try { const r = await post(ag(`/documents/${id}/duplicate`)); toast(r.summary); go(r.agreement.path); } catch (e) { toastError(e); }
  }

  async function withdraw() {
    if (!(await confirm({ title: "Withdraw it?", message: "Its links stop working, and it can’t be signed. Duplicate it to send a changed one.", confirmLabel: "Withdraw", destructive: true }))) return;
    try { const r = await post(ag(`/documents/${id}/withdraw`)); take(r.agreement); toast(r.summary); } catch (e) { toastError(e); }
  }

  async function remove() {
    if (!(await confirm({ title: "Delete this draft?", message: "It’s gone for good. Nothing was sent.", confirmLabel: "Delete", destructive: true }))) return;
    try { await del(ag(`/documents/${id}`)); toast("Deleted the draft."); go("/agreements"); } catch (e) { toastError(e); }
  }

  async function record(e) {
    e.preventDefault();
    busy = true; errors = {};
    try {
      const r = await post(ag(`/documents/${id}/signature`), { signature: { ...signature, contact_id: signature.contact_id ? Number(signature.contact_id) : null } });
      recording = false;
      take(r.agreement);
      toast(r.summary);
    } catch (err) { errors = err.errors || {}; if (!Object.keys(errors).length) toastError(err); }
    busy = false;
  }

  function onkeydown(e) {
    if ((e.metaKey || e.ctrlKey) && e.key === "s" && draft) { e.preventDefault(); save(); }
  }
</script>

<svelte:window {onkeydown} />

{#if missing}
  <NotFound />
{:else if !doc}
  <Skeleton class="h-96" />
{:else}
  <h1 class="mb-4 min-w-0 text-2xl font-semibold tracking-tight text-balance">{draft ? form.title || "Untitled" : doc.title}</h1>
  <div class="grid gap-6 lg:grid-cols-3">
    <div class="flex min-w-0 flex-col gap-4 lg:col-span-2">
      {#if doc.agree_error}
        <Alert.Root variant="destructive">
          <TriangleAlert />
          <Alert.Title>Signed, but the work wasn’t approved</Alert.Title>
          <Alert.Description>{doc.agree_error} Approve it from the {session.term("engagement").toLowerCase()}’s agreement instead.</Alert.Description>
        </Alert.Root>
      {/if}
      {#if draft}
        <Tabs.Root bind:value={view}>
          <Tabs.List>
            <Tabs.Trigger value="write">Write</Tabs.Trigger>
            <Tabs.Trigger value="preview">Preview</Tabs.Trigger>
          </Tabs.List>
          <Tabs.Content value="write" class="flex flex-col gap-4 pt-2">
            <Field.Field data-invalid={!!errors.title}>
              <Field.Label for="agr-title">Title</Field.Label>
              <Input id="agr-title" bind:value={form.title} class="text-base font-semibold" aria-invalid={!!errors.title} />
              {#if errors.title}<Field.Error>Title {errors.title[0]}</Field.Error>{/if}
            </Field.Field>
            <TiptapEditor bind:value={form.body} format="html" label="What it says" mergeTags minHeight="min-h-[28rem]" placeholder="Write it, or start from a template." />
          </Tabs.Content>
          <Tabs.Content value="preview" class="pt-2">
            <Paper doc={previewDoc} html={form.body} heading="h2" />
          </Tabs.Content>
        </Tabs.Root>
      {:else}
        <Paper {doc} heading="h2" />
      {/if}
    </div>

    <div class="flex flex-col gap-4">
      <Card.Root>
        <Card.Header>
          <Card.Title class="flex items-center gap-2">
            <StatusBadge status={badgeStatus(doc.state)} label={doc.state_label} />
            {#if dirty}<span class="text-muted-foreground text-xs font-normal">Unsaved changes</span>{/if}
          </Card.Title>
          <Card.Description>
            {doc.kind_label} for <a href={`/clients/${doc.client.id}`} class="hover:underline">{doc.client.name}</a>{#if doc.work} · <a href={`/engagements/${doc.work.ref}`} class="hover:underline">{doc.work.ref} {doc.work.title}</a>{/if}
          </Card.Description>
        </Card.Header>
        <Card.Content class="flex flex-col gap-3 text-sm">
          {#if doc.sent_at}
            <p>Sent {dateTime(doc.sent_at)}{#if doc.sent_by} by {doc.sent_by}{/if}.</p>
            <ul class="flex flex-col gap-1">
              {#each doc.sent_to as r (r.contact_id)}
                <li class="flex items-center justify-between gap-2"><span class="truncate">{r.name}</span><span class="text-muted-foreground text-xs">{r.opened ? `Opened ${timeAgo(r.opened_at)}` : "Not opened yet"}</span></li>
              {/each}
            </ul>
          {/if}
          {#if doc.signed_at}<p>Signed by {doc.signed_name}, {dateTime(doc.signed_at)}.</p>{/if}
          {#if doc.agreed_version}<p class="text-muted-foreground">The {session.term("engagement").toLowerCase()} is approved at {doc.price?.text}.</p>{/if}
          {#if doc.declined_at}<p>Declined {dateTime(doc.declined_at)}{#if doc.declined_by} by {doc.declined_by}{/if}: “{doc.declined_reason}”</p>{/if}
          {#if doc.withdrawn_at}<p>Withdrawn {dateTime(doc.withdrawn_at)}.</p>{/if}
          <div class="flex flex-wrap gap-2">
            {#if draft}
              <Button onclick={openSend} disabled={busy || !session.can("send_agreements")}><Send />Send…</Button>
              <Button variant="outline" onclick={() => save()} disabled={busy || !dirty}>Save</Button>
            {/if}
            {#if doc.state === "awaiting" && session.can("send_agreements")}
              <Button variant="outline" onclick={() => { signature = { name: "", contact_id: "", note: "" }; errors = {}; recording = true; }}><PenLine />Record a signature</Button>
            {/if}
            <Button variant="outline" href={`/api${ag(`/documents/${id}/pdf`)}`} target="_blank" rel="noopener"><FileDown />PDF</Button>
            <Button variant="outline" onclick={duplicate}><Copy />Duplicate</Button>
          </div>
        </Card.Content>
      </Card.Root>

      {#if draft}
        <Card.Root>
          <Card.Header><Card.Title>Details</Card.Title></Card.Header>
          <Card.Content>
            <Field.Group>
              <Field.Field>
                <Field.Label for="agr-kind">Kind</Field.Label>
                <Select.Root type="single" bind:value={form.kind}>
                  <Select.Trigger id="agr-kind" class="w-full">{kinds.find((k) => k.value === form.kind)?.label || doc.kind_label}</Select.Trigger>
                  <Select.Content>{#each kinds as k (k.value)}<Select.Item value={k.value}>{k.label}</Select.Item>{/each}</Select.Content>
                </Select.Root>
              </Field.Field>
              <Field.Field>
                <Field.Label for="agr-look">Look</Field.Label>
                <Select.Root type="single" bind:value={form.style_id}>
                  <Select.Trigger id="agr-look" class="w-full">{look?.name || "The default look"}</Select.Trigger>
                  <Select.Content>
                    <Select.Item value="">The default look</Select.Item>
                    {#each looks as s (s.id)}<Select.Item value={String(s.id)}>{s.name}</Select.Item>{/each}
                  </Select.Content>
                </Select.Root>
              </Field.Field>
              <Field.Field orientation="horizontal">
                <Switch id="agr-sign" bind:checked={form.signature_required} />
                <Field.Label for="agr-sign">Asks for a signature</Field.Label>
              </Field.Field>
            </Field.Group>
          </Card.Content>
        </Card.Root>

        <Card.Root>
          <Card.Header>
            <Card.Title>Price</Card.Title>
            <Card.Description>{doc.work ? `Shown as the investment. Once signed, ${doc.work.ref} is approved at it and invoicing bills it.` : "Shown as the investment."} Leave it blank for none.</Card.Description>
          </Card.Header>
          <Card.Content>
            <Field.Group>
              <div class="grid grid-cols-2 gap-3">
                <Field.Field data-invalid={!!errors.amount_cents}>
                  <Field.Label for="agr-amount">Amount</Field.Label>
                  <Input id="agr-amount" bind:value={form.amount} inputmode="decimal" placeholder="0.00" class="text-right tabular-nums" aria-invalid={!!errors.amount_cents} />
                </Field.Field>
                <Field.Field data-invalid={!!errors.cadence}>
                  <Field.Label for="agr-cadence">Billed</Field.Label>
                  <Select.Root type="single" bind:value={form.cadence}>
                    <Select.Trigger id="agr-cadence" class="w-full">{cadences.find(([v]) => v === form.cadence)?.[1]}</Select.Trigger>
                    <Select.Content>{#each cadences as [v, label] (v)}<Select.Item value={v}>{label}</Select.Item>{/each}</Select.Content>
                  </Select.Root>
                </Field.Field>
              </div>
              {#if errors.amount_cents}<Field.Error>Amount {errors.amount_cents[0]}</Field.Error>{/if}
              {#if errors.cadence}<Field.Error>{errors.cadence[0]}</Field.Error>{/if}
              {#if !form.cadence}
                <Field.Field data-invalid={!!errors.deposit_percent}>
                  <Field.Label for="agr-deposit">Deposit on signing (%)</Field.Label>
                  <Input id="agr-deposit" bind:value={form.deposit_percent} inputmode="numeric" placeholder="None" class="tabular-nums" aria-invalid={!!errors.deposit_percent} />
                  <Field.Description>Invoicing drafts it when they sign; 100 means all of it.</Field.Description>
                  {#if errors.deposit_percent}<Field.Error>Deposit {errors.deposit_percent[0]}</Field.Error>{/if}
                </Field.Field>
              {/if}
            </Field.Group>
          </Card.Content>
        </Card.Root>

        <Card.Root>
          <Card.Content>
            <Button variant="ghost" class="text-destructive w-full justify-start" onclick={remove}><Trash />Delete this draft</Button>
          </Card.Content>
        </Card.Root>
      {:else if doc.state === "awaiting" || doc.state === "sent"}
        <Card.Root>
          <Card.Content>
            <Button variant="ghost" class="text-destructive w-full justify-start" onclick={withdraw}><Undo />Withdraw it</Button>
          </Card.Content>
        </Card.Root>
      {/if}
    </div>
  </div>

  <Dialog.Root bind:open={sending}>
    <Dialog.Content class="sm:max-w-md">
      <form onsubmit={send} class="flex flex-col gap-5">
        <Dialog.Header>
          <Dialog.Title>Send “{doc.title}”</Dialog.Title>
          <Dialog.Description>Each gets an email with the PDF and their own link to read it{doc.signature_required ? " and sign" : ""}. Once sent, it can’t change.</Dialog.Description>
        </Dialog.Header>
        {#if doc.possible_recipients?.length}
          <fieldset class="flex flex-col gap-3">
            <legend class="mb-2 text-sm font-medium">Send to</legend>
            {#each doc.possible_recipients as c (c.id)}
              <label class="flex items-center gap-3 text-sm">
                <Checkbox checked={chosen.includes(c.id)} onCheckedChange={(v) => (chosen = v ? [...chosen, c.id] : chosen.filter((x) => x !== c.id))} />
                <span>{c.name} <span class="text-muted-foreground">· {c.email}</span></span>
              </label>
            {/each}
          </fieldset>
        {:else}
          <p class="text-sm">No one at {doc.client.name} can get it: {doc.signature_required ? "it needs a contact who can approve, with an email address" : "no contact has an email address"}. <a href={`/clients/${doc.client.id}`} class="underline underline-offset-4">Add one</a>.</p>
        {/if}
        {#if doc.price}<p class="text-muted-foreground text-sm">Investment: {doc.price.text}.</p>{/if}
        <Dialog.Footer>
          <Dialog.Close>{#snippet child({ props })}<Button {...props} type="button" variant="outline">Cancel</Button>{/snippet}</Dialog.Close>
          <Button type="submit" disabled={busy || !chosen.length}><Send />Send to {plural(chosen.length, "person", "people")}</Button>
        </Dialog.Footer>
      </form>
    </Dialog.Content>
  </Dialog.Root>

  <Dialog.Root bind:open={recording}>
    <Dialog.Content class="sm:max-w-md">
      <form onsubmit={record} class="flex flex-col gap-5">
        <Dialog.Header>
          <Dialog.Title>Record a signature</Dialog.Title>
          <Dialog.Description>For one signed another way: on paper, or by replying to the email.</Dialog.Description>
        </Dialog.Header>
        <Field.Group>
          <Field.Field data-invalid={!!errors.name}>
            <Field.Label for="sig-name">Who signed</Field.Label>
            <Input id="sig-name" bind:value={signature.name} aria-invalid={!!errors.name} />
            {#if errors.name}<Field.Error>{errors.name[0]}</Field.Error>{/if}
          </Field.Field>
          {#if doc.sent_to.length}
            <Field.Field>
              <Field.Label for="sig-contact">Their contact</Field.Label>
              <Select.Root type="single" bind:value={signature.contact_id}>
                <Select.Trigger id="sig-contact" class="w-full">{doc.sent_to.find((r) => String(r.contact_id) === signature.contact_id)?.name || "Not one of them"}</Select.Trigger>
                <Select.Content>
                  <Select.Item value="">Not one of them</Select.Item>
                  {#each doc.sent_to as r (r.contact_id)}<Select.Item value={String(r.contact_id)}>{r.name}</Select.Item>{/each}
                </Select.Content>
              </Select.Root>
            </Field.Field>
          {/if}
          <Field.Field data-invalid={!!errors.note}>
            <Field.Label for="sig-note">How it was signed</Field.Label>
            <Textarea id="sig-note" bind:value={signature.note} placeholder="Signed on paper at the kickoff, March 2." aria-invalid={!!errors.note} />
            {#if errors.note}<Field.Error>{errors.note[0]}</Field.Error>{/if}
          </Field.Field>
        </Field.Group>
        <Dialog.Footer>
          <Dialog.Close>{#snippet child({ props })}<Button {...props} type="button" variant="outline">Cancel</Button>{/snippet}</Dialog.Close>
          <Button type="submit" disabled={busy}>Record it</Button>
        </Dialog.Footer>
      </form>
    </Dialog.Content>
  </Dialog.Root>
{/if}
