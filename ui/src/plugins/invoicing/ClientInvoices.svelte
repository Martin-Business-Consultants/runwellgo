<script>
  // A client's Invoices tab: what they owe and what's overdue, who invoices
  // go to, the QuickBooks customer they're posted to, and every invoice.
  import * as Card from "$lib/components/ui/card/index.js";
  import * as Field from "$lib/components/ui/field/index.js";
  import * as Select from "$lib/components/ui/select/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Receipt from "@lucide/svelte/icons/receipt";
  import EmptyState from "$lib/components/EmptyState.svelte";
  import { get, patch } from "$lib/api.js";
  import { session } from "$lib/session.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import InvoiceList from "./InvoiceList.svelte";
  import { iv } from "./inv.js";

  let { record } = $props();
  let data = $state(null), busy = $state(false), errors = $state({});
  let contact = $state(""), qbo = $state("");

  function take(r) {
    data = r;
    contact = r.contact_id ? String(r.contact_id) : "";
    qbo = r.qbo_id || "";
  }
  $effect(() => { get(iv(`/clients/${record.id}`)).then(take).catch(toastError); });

  async function save(billing) {
    busy = true;
    errors = {};
    try { const r = await patch(iv(`/clients/${record.id}`), { billing }); take(r); toast("Saved."); }
    catch (e) { errors = e.errors || {}; if (!Object.keys(errors).length) toastError(e); }
    busy = false;
  }
  const chosen = $derived(data?.contacts.find((c) => String(c.id) === contact));
</script>

{#if !data}
  <Skeleton class="h-40" />
{:else}
  <div class="flex flex-col gap-4">
    <div class="grid gap-3 sm:grid-cols-2">
      <div class="bg-card flex flex-col gap-1 rounded-xl border p-4">
        <span class="text-muted-foreground text-sm">Outstanding</span>
        <span class="text-2xl font-bold tabular-nums">{data.open}</span>
      </div>
      <div class="bg-card flex flex-col gap-1 rounded-xl border p-4">
        <span class="text-muted-foreground text-sm">Overdue</span>
        <span class="text-2xl font-bold tabular-nums" class:text-destructive={data.overdue_cents > 0}>{data.overdue}</span>
      </div>
    </div>

    <Card.Root>
      <Card.Header>
        <Card.Title>Billing</Card.Title>
        <Card.Description>Who their invoices are emailed to, and the QuickBooks customer they’re posted to.</Card.Description>
      </Card.Header>
      <Card.Content class="grid gap-4 sm:grid-cols-2">
        <Field.Field data-invalid={!!errors.contact_id}>
          <Field.Label for="bill-contact">Send invoices to</Field.Label>
          <Select.Root type="single" value={contact} onValueChange={(v) => { contact = v; save({ contact_id: v ? Number(v) : 0 }); }}>
            <Select.Trigger id="bill-contact" class="w-full" disabled={busy}>{chosen ? `${chosen.name} · ${chosen.email}` : data.send_to ? `${data.send_to.name} (who approves)` : "No contact with an email"}</Select.Trigger>
            <Select.Content>
              <Select.Item value="">Whoever approves their work</Select.Item>
              {#each data.contacts as c (c.id)}<Select.Item value={String(c.id)}>{c.name} · {c.email}</Select.Item>{/each}
            </Select.Content>
          </Select.Root>
          {#if errors.contact_id}<Field.Error>Contact {errors.contact_id[0]}</Field.Error>{/if}
        </Field.Field>
        <Field.Field data-invalid={!!errors.qbo_id}>
          <Field.Label for="bill-qbo">QuickBooks customer id</Field.Label>
          <div class="flex gap-2">
            <Input id="bill-qbo" bind:value={qbo} placeholder="Found or made on first send" aria-invalid={!!errors.qbo_id} />
            <Button variant="outline" disabled={busy || qbo === (data.qbo_id || "")} onclick={() => save({ qbo_id: qbo })}>Save</Button>
          </div>
          <Field.Description>{data.qbo_name ? `Posted to ${data.qbo_name}.` : `On first send, the customer named exactly like this ${session.term("client").toLowerCase()} is used, or one is made.`}</Field.Description>
          {#if errors.qbo_id}<Field.Error>Customer {errors.qbo_id[0]}</Field.Error>{/if}
        </Field.Field>
      </Card.Content>
    </Card.Root>

    {#if data.invoices.length}
      <InvoiceList invoices={data.invoices} />
    {:else}
      <EmptyState variant="inline" icon={Receipt} title="No invoices yet."
        description={`Invoices are drafted from what this ${session.term("client").toLowerCase()} agreed: each service’s period, and fixed-price work from its tab.`} />
    {/if}
  </div>
{/if}
