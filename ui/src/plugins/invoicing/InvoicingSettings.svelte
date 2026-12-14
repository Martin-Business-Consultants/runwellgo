<script>
  // Settings › Invoicing: the QuickBooks connection (the Intuit app's keys,
  // Connect, and the product or service every line goes on), then how
  // invoices are made: payment terms, the day services are drafted, where
  // replies go and a footer (bank details, a thank-you).
  import SettingsLayout from "$lib/layout/SettingsLayout.svelte";
  import * as Card from "$lib/components/ui/card/index.js";
  import * as Field from "$lib/components/ui/field/index.js";
  import * as Select from "$lib/components/ui/select/index.js";
  import * as Alert from "$lib/components/ui/alert/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Textarea } from "$lib/components/ui/textarea/index.js";
  import { Badge } from "$lib/components/ui/badge/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Check from "@lucide/svelte/icons/check";
  import TriangleAlert from "@lucide/svelte/icons/triangle-alert";
  import CopyButton from "$lib/components/CopyButton.svelte";
  import { get, patch, post, del } from "$lib/api.js";
  import { router } from "$lib/router.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { confirm } from "$lib/confirm.svelte.js";
  import { timeAgo } from "$lib/format.js";
  import { iv } from "./inv.js";

  let data = $state(null), keys = $state({}), inv = $state({}), errors = $state({}), busy = $state(false);
  let itemList = $state(null), item = $state("");
  // Back from Intuit's consent screen: what happened, once.
  const notice = router.query.get("notice"), alert = router.query.get("alert");

  function fill(d) {
    data = d;
    const q = d.quickbooks;
    keys = { environment: q.environment, client_id: q.client_id || "", client_secret: "" };
    inv = { ...d.invoices };
    item = q.item_id || "";
    if (q.state === "connected" && itemList == null) loadItems();
  }
  get(iv("/settings")).then(fill).catch(toastError);

  async function loadItems() {
    itemList = [];
    try { itemList = (await get(iv("/quickbooks/items"), { quiet: true })).items; } catch (e) { itemList = []; toastError(e); }
  }

  async function save(body) {
    busy = true;
    errors = {};
    try { const r = await patch(iv("/settings"), body); fill(r); toast(r.summary); }
    catch (e) { errors = e.errors || {}; if (!Object.keys(errors).length) toastError(e); }
    busy = false;
  }

  async function connect() {
    if (keys.client_id !== (data.quickbooks.client_id || "") || keys.client_secret) await save({ quickbooks: keys });
    try { window.location.href = (await post(iv("/quickbooks/connect"))).url; } catch (e) { toastError(e); }
  }

  async function disconnect() {
    if (!(await confirm({ title: "Disconnect QuickBooks?", message: "Invoices can’t be sent until it’s connected again. What’s already in QuickBooks stays there.", confirmLabel: "Disconnect", destructive: true }))) return;
    try { const r = await del(iv("/quickbooks")); fill(r); itemList = null; toast(r.summary); } catch (e) { toastError(e); }
  }

  const q = $derived(data?.quickbooks);
  const chosenItem = $derived(itemList?.find((i) => i.id === item));
  const stateLabel = { not_set_up: "Not set up", ready_to_connect: "Not connected", connected: "Connected", expired: "Needs reconnecting" };
</script>

<SettingsLayout title="Invoicing">
  {#if !data}
    <Skeleton class="h-96 w-full" />
  {:else}
    {#if notice}<Alert.Root><Check /><Alert.Title>{notice}</Alert.Title></Alert.Root>{/if}
    {#if alert}<Alert.Root variant="destructive"><TriangleAlert /><Alert.Title>{alert}</Alert.Title></Alert.Root>{/if}

    <Card.Root>
      <Card.Header>
        <Card.Title>QuickBooks</Card.Title>
        <Card.Description>
          {#if q.state === "connected"}Every invoice you send is posted to {q.company_name || "QuickBooks"}, which numbers it and gives it a pay link. Payments come back each hour{q.last_synced_at ? ` (last ${timeAgo(q.last_synced_at)})` : ""}.
          {:else}Invoices are posted to QuickBooks as they’re sent, so the books stay right and clients pay with QuickBooks Payments.{/if}
        </Card.Description>
        <Card.Action><Badge variant={q.state === "connected" ? "default" : q.state === "expired" ? "destructive" : "outline"}>{stateLabel[q.state]}</Badge></Card.Action>
      </Card.Header>
      <Card.Content class="flex flex-col gap-6">
        {#if q.last_error}<p class="text-destructive text-sm">{q.last_error}</p>{/if}

        {#if q.state === "connected"}
          <Field.Field>
            <Field.Label for="qb-item">Product or service for invoice lines</Field.Label>
            <div class="flex flex-wrap gap-2">
              <Select.Root type="single" bind:value={item}>
                <Select.Trigger id="qb-item" class="min-w-64">{chosenItem?.name || q.item_name || (itemList == null || itemList.length ? "Choose one" : "None found")}</Select.Trigger>
                <Select.Content>{#each itemList || [] as it (it.id)}<Select.Item value={it.id}>{it.name}</Select.Item>{/each}</Select.Content>
              </Select.Root>
              <Button variant="outline" disabled={busy || !item || item === q.item_id} onclick={() => save({ quickbooks: { item_id: item, item_name: chosenItem?.name || "" } })}>Save</Button>
            </div>
            <Field.Description>The income account it points to is where invoiced money lands. Make one like “Services” in QuickBooks if none fits.</Field.Description>
          </Field.Field>
          <div class="flex flex-wrap gap-2">
            <Button variant="outline" onclick={connect}>Reconnect</Button>
            <Button variant="ghost" class="text-destructive" onclick={disconnect}>Disconnect</Button>
          </div>
        {:else}
          <ol class="text-muted-foreground flex list-decimal flex-col gap-1 pl-5 text-sm">
            <li>At developer.intuit.com, make an app with the Accounting scope.</li>
            <li>Add this redirect URI to its keys (Production or Development, to match below):</li>
          </ol>
          <div class="flex flex-wrap items-center gap-2">
            <code class="bg-muted rounded-md px-2 py-1 text-xs break-all">{q.redirect_uri}</code>
            <CopyButton text={q.redirect_uri} />
          </div>
          <p class="text-muted-foreground text-sm">Then paste its client id and secret, and connect.</p>
          <div class="grid gap-4 sm:grid-cols-2">
            <Field.Field>
              <Field.Label for="qb-id">Client id</Field.Label>
              <Input id="qb-id" bind:value={keys.client_id} autocomplete="off" />
            </Field.Field>
            <Field.Field>
              <Field.Label for="qb-secret">Client secret</Field.Label>
              <Input id="qb-secret" type="password" bind:value={keys.client_secret} autocomplete="off" placeholder={q.has_secret ? "Saved; type to replace it" : ""} />
            </Field.Field>
            <Field.Field data-invalid={!!errors.environment}>
              <Field.Label for="qb-env">Company</Field.Label>
              <Select.Root type="single" bind:value={keys.environment}>
                <Select.Trigger id="qb-env" class="w-full">{keys.environment === "sandbox" ? "Sandbox (for trying it out)" : "Production (your real books)"}</Select.Trigger>
                <Select.Content>
                  <Select.Item value="production">Production (your real books)</Select.Item>
                  <Select.Item value="sandbox">Sandbox (for trying it out)</Select.Item>
                </Select.Content>
              </Select.Root>
            </Field.Field>
          </div>
          <div class="flex flex-wrap gap-2">
            <Button onclick={connect} disabled={busy || !keys.client_id || (!keys.client_secret && !q.has_secret)}>Connect QuickBooks</Button>
            <Button variant="outline" onclick={() => save({ quickbooks: keys })} disabled={busy}>Save keys</Button>
          </div>
        {/if}
      </Card.Content>
    </Card.Root>

    <Card.Root>
      <Card.Header>
        <Card.Title>Invoices</Card.Title>
        <Card.Description>A service’s invoice is drafted on its day each period; you review and send it.</Card.Description>
      </Card.Header>
      <Card.Content>
        <form class="flex flex-col gap-4" onsubmit={(e) => { e.preventDefault(); save({ invoices: { ...inv, terms_days: Number(inv.terms_days), invoice_day: Number(inv.invoice_day) } }); }}>
          <div class="grid gap-4 sm:grid-cols-2">
            <Field.Field data-invalid={!!errors.terms_days}>
              <Field.Label for="inv-terms">Due after (days)</Field.Label>
              <Input id="inv-terms" type="number" min="0" max="120" bind:value={inv.terms_days} aria-invalid={!!errors.terms_days} />
              {#if errors.terms_days}<Field.Error>Due after {errors.terms_days[0]}</Field.Error>{/if}
            </Field.Field>
            <Field.Field data-invalid={!!errors.invoice_day}>
              <Field.Label for="inv-day">Draft services on day</Field.Label>
              <Input id="inv-day" type="number" min="1" max="28" bind:value={inv.invoice_day} aria-invalid={!!errors.invoice_day} />
              <Field.Description>Of each month (or the month a quarter starts).</Field.Description>
              {#if errors.invoice_day}<Field.Error>Day {errors.invoice_day[0]}</Field.Error>{/if}
            </Field.Field>
          </div>
          <Field.Field data-invalid={!!errors.reply_to}>
            <Field.Label for="inv-reply">Replies go to</Field.Label>
            <Input id="inv-reply" type="email" bind:value={inv.reply_to} placeholder="billing@yourbusiness.com" aria-invalid={!!errors.reply_to} />
            <Field.Description>Left empty, replies go to the address mail comes from.</Field.Description>
            {#if errors.reply_to}<Field.Error>Address {errors.reply_to[0]}</Field.Error>{/if}
          </Field.Field>
          <Field.Field data-invalid={!!errors.footer}>
            <Field.Label for="inv-footer">Footer</Field.Label>
            <Textarea id="inv-footer" rows={3} bind:value={inv.footer} placeholder="Other ways to pay, your tax id, a thank-you" />
            {#if errors.footer}<Field.Error>Footer {errors.footer[0]}</Field.Error>{/if}
          </Field.Field>
          <div><Button type="submit" disabled={busy}>Save</Button></div>
        </form>
      </Card.Content>
    </Card.Root>
  {/if}
</SettingsLayout>
