<script>
  // An engagement's Invoices tab: what it bills (what the client agreed, or
  // a price set here), what's been invoiced and paid, and its invoices. Fixed
  // work is invoiced in full or as a deposit (the rest is drafted when it
  // closes); a service's invoice is drafted each period, or now.
  import * as Card from "$lib/components/ui/card/index.js";
  import * as Field from "$lib/components/ui/field/index.js";
  import * as Select from "$lib/components/ui/select/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Receipt from "@lucide/svelte/icons/receipt";
  import EmptyState from "$lib/components/EmptyState.svelte";
  import { get, post, put } from "$lib/api.js";
  import { session } from "$lib/session.svelte.js";
  import { go } from "$lib/router.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { date } from "$lib/format.js";
  import InvoiceList from "./InvoiceList.svelte";
  import { iv, toCents, toAmount } from "./inv.js";

  let { record } = $props();
  let data = $state(null), editing = $state(false), busy = $state(false), errors = $state({});
  let price = $state({ amount: "", cadence: "monthly" }), deposit = $state("50");
  const cadences = [["weekly", "Every week"], ["monthly", "Every month"], ["quarterly", "Every 3 months"]];

  function load() {
    get(iv(`/engagements/${record.id}`)).then((r) => (data = r)).catch(toastError);
  }
  $effect(load);

  function edit() {
    price = { amount: toAmount(data.price_cents), cadence: data.cadence || "monthly" };
    errors = {};
    editing = true;
  }

  async function savePrice(e) {
    e.preventDefault();
    const cents = toCents(price.amount);
    if (cents == null || cents <= 0) { errors = { amount_cents: ["must be more than nothing"] }; return; }
    busy = true;
    try { data = await put(iv(`/engagements/${record.id}/price`), { price: { amount_cents: cents, cadence: data.recurring ? price.cadence : undefined } }); editing = false; toast("Saved the price."); }
    catch (err) { errors = err.errors || {}; if (!Object.keys(errors).length) toastError(err); }
    busy = false;
  }

  async function useAgreed() {
    busy = true;
    try { data = await put(iv(`/engagements/${record.id}/price`), { price: { clear: true } }); editing = false; toast("Back to what was agreed."); }
    catch (err) { toastError(err); }
    busy = false;
  }

  async function draft(body) {
    busy = true;
    try { const r = await post(iv(`/engagements/${record.id}/invoices`), { invoice: body }); toast(r.summary); go(r.invoice.path); }
    catch (err) { toastError(err); }
    busy = false;
  }
</script>

{#if !data}
  <Skeleton class="h-40" />
{:else}
  <div class="flex flex-col gap-4">
    <Card.Root>
      <Card.Header>
        <Card.Title>What it bills</Card.Title>
        <Card.Description>
          {#if data.billed_by === "ads"}Billed by its ad fee: each month’s is drafted here once it’s final in <a href={`/engagements/${data.ref}?tab=ads`} class="underline underline-offset-4">Ads</a>, in place of a flat amount.
          {:else if data.price_set}Set here by {data.set_by}{#if data.agreed_cents}; the client agreed {data.agreed}{data.recurring ? ` ${data.cadence_label}` : ""}{/if}.
          {:else if data.agreed_cents}What the client agreed.
          {:else}Nothing’s agreed with a price yet: set what to bill.{/if}
        </Card.Description>
        {#if !editing && !data.billed_by}<Card.Action><Button variant="outline" size="sm" onclick={edit}>Change</Button></Card.Action>{/if}
      </Card.Header>
      <Card.Content class="flex flex-col gap-4">
        {#if editing}
          <form onsubmit={savePrice} class="flex flex-wrap items-end gap-3">
            <Field.Field class="w-40" data-invalid={!!errors.amount_cents}>
              <Field.Label for="inv-price">{data.recurring ? "Amount each time" : "Total"}</Field.Label>
              <Input id="inv-price" bind:value={price.amount} inputmode="decimal" class="text-right tabular-nums" aria-invalid={!!errors.amount_cents} />
            </Field.Field>
            {#if data.recurring}
              <Field.Field class="w-44">
                <Field.Label for="inv-cadence">How often</Field.Label>
                <Select.Root type="single" bind:value={price.cadence}>
                  <Select.Trigger id="inv-cadence" class="w-full">{cadences.find((c) => c[0] === price.cadence)?.[1]}</Select.Trigger>
                  <Select.Content>{#each cadences as [v, l] (v)}<Select.Item value={v}>{l}</Select.Item>{/each}</Select.Content>
                </Select.Root>
              </Field.Field>
            {/if}
            <Button type="submit" disabled={busy}>Save</Button>
            <Button variant="ghost" onclick={() => (editing = false)}>Cancel</Button>
            {#if data.price_set}<Button variant="ghost" onclick={useAgreed} disabled={busy}>Use what was agreed</Button>{/if}
            {#if errors.amount_cents}<p class="text-destructive w-full text-sm">Amount {errors.amount_cents[0]}</p>{/if}
          </form>
        {:else}
          <dl class="grid grid-cols-2 gap-4 text-sm sm:grid-cols-4">
            {#if !data.billed_by}<div><dt class="text-muted-foreground">{data.recurring ? "Each time" : "Price"}</dt><dd class="text-lg font-semibold tabular-nums">{data.price}</dd>{#if data.recurring}<dd class="text-muted-foreground text-xs">{data.cadence_label}</dd>{/if}</div>{/if}
            <div><dt class="text-muted-foreground">Invoiced</dt><dd class="text-lg font-semibold tabular-nums">{data.invoiced}</dd></div>
            <div><dt class="text-muted-foreground">Paid</dt><dd class="text-lg font-semibold tabular-nums">{data.paid}</dd></div>
            {#if data.billed_by}
              <div><dt class="text-muted-foreground">Drafted</dt><dd class="text-lg font-semibold">Monthly, from Ads</dd></div>
            {:else if data.recurring}
              <div><dt class="text-muted-foreground">Next draft</dt><dd class="text-lg font-semibold tabular-nums">{date(data.next_draft_on)}</dd></div>
            {:else}
              <div><dt class="text-muted-foreground">Left to invoice</dt><dd class="text-lg font-semibold tabular-nums">{data.remaining}</dd></div>
            {/if}
          </dl>
        {/if}

        {#if !editing && data.price_cents > 0 && !data.billed_by}
          <div class="flex flex-wrap items-end gap-3 border-t pt-4">
            {#if data.recurring}
              <p class="text-muted-foreground flex-1 text-sm">Each period’s invoice is drafted on its first day, for you to review and send.</p>
              <Button variant="outline" size="sm" onclick={() => draft({})} disabled={busy}>Draft this period’s now</Button>
            {:else if data.remaining_cents > 0}
              <Button size="sm" onclick={() => draft({ portion: "full" })} disabled={busy}>{data.invoiced_cents ? `Invoice the balance (${data.remaining})` : `Invoice in full (${data.remaining})`}</Button>
              {#if !data.invoiced_cents}
                <div class="flex items-end gap-2">
                  <Field.Field class="w-24">
                    <Field.Label for="inv-deposit">Deposit %</Field.Label>
                    <Input id="inv-deposit" bind:value={deposit} inputmode="numeric" class="text-right tabular-nums" />
                  </Field.Field>
                  <Button variant="outline" size="sm" onclick={() => draft({ portion: "deposit", percent: Number(deposit) })} disabled={busy}>Invoice a deposit</Button>
                </div>
                <p class="text-muted-foreground w-full text-xs">After a deposit, the rest is drafted when this {session.term("engagement").toLowerCase()} is closed as completed.</p>
              {/if}
            {:else}
              <p class="text-muted-foreground text-sm">Everything agreed has been invoiced.</p>
            {/if}
          </div>
        {/if}
      </Card.Content>
    </Card.Root>

    {#if data.invoices.length}
      <InvoiceList invoices={data.invoices} title="Invoices" />
    {:else}
      <EmptyState variant="inline" icon={Receipt} title="No invoices yet."
        description={data.billed_by ? "Each month’s ad fee is drafted here once Ads has it final." : data.recurring ? "This service’s invoice is drafted at the start of each period." : "Invoice it in full or as a deposit above; drafts wait for you to send them."} />
    {/if}
  </div>
{/if}
