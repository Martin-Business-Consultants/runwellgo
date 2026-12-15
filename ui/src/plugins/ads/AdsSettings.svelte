<script>
  // Settings › Ads: the default fee each PPC service comes to (unless its
  // own Ads tab says otherwise) and the day last month becomes final; then
  // LuminAds, where spend comes from: its address and an API token, typed
  // here only (an agent never sees or sets the token).
  import SettingsLayout from "$lib/layout/SettingsLayout.svelte";
  import * as Card from "$lib/components/ui/card/index.js";
  import * as Field from "$lib/components/ui/field/index.js";
  import * as Select from "$lib/components/ui/select/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Badge } from "$lib/components/ui/badge/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import { get, patch } from "$lib/api.js";
  import { toast, toastError, toasts } from "$lib/toast.svelte.js";
  import { ad, toCents, toAmount } from "./ads.svelte.js";

  let data = $state(null), fee = $state({}), conn = $state({ url: "", token: "" }), errors = $state({}), busy = $state(false);

  function fill(d) {
    data = d;
    fee = { rule: d.default_rule, minimum: toAmount(d.default_minimum_cents), percent: d.default_percent, day: d.run_on_day };
    conn = { url: d.luminads_url || "", token: "" };
  }
  get(ad("/settings")).then(fill).catch(toastError);

  async function saveFee(e) {
    e.preventDefault();
    const minimum = toCents(fee.minimum);
    if (minimum === null || minimum === "") { errors = { default_minimum_cents: ["isn’t an amount"] }; return; }
    busy = true;
    errors = {};
    try {
      const r = await patch(ad("/settings"), { setting: { default_rule: fee.rule, default_minimum_cents: minimum, default_percent: Number(fee.percent), run_on_day: Number(fee.day) } });
      fill(r); toast(r.summary);
    } catch (err) { errors = err.errors || {}; if (!Object.keys(errors).length) toastError(err); }
    busy = false;
  }

  async function saveConnection(e) {
    e.preventDefault();
    busy = true;
    errors = {};
    try {
      const r = await patch(ad("/connection"), { luminads: { luminads_url: conn.url, luminads_token: conn.token } });
      fill(r);
      if (r.luminads_error) toasts.show(r.summary, "danger"); else toast(r.summary);
    } catch (err) { errors = err.errors || {}; if (!Object.keys(errors).length) toastError(err); }
    busy = false;
  }

  const ruleText = (r) => data?.rules.find((x) => x.value === r)?.label;
</script>

<SettingsLayout title="Ads">
  {#if !data}
    <Skeleton class="h-96 w-full" />
  {:else}
    <Card.Root>
      <Card.Header>
        <Card.Title>Default fee</Card.Title>
        <Card.Description>The management fee each PPC service comes to, unless its own Ads tab says otherwise: now {data.terms}. Each month’s fee is drafted in Invoicing once it’s final.</Card.Description>
      </Card.Header>
      <Card.Content>
        <form class="flex flex-col gap-4" onsubmit={saveFee}>
          <div class="grid gap-4 sm:grid-cols-3">
            <Field.Field class="min-w-0">
              <Field.Label for="ads-default-rule">Rule</Field.Label>
              <Select.Root type="single" bind:value={fee.rule}>
                <Select.Trigger id="ads-default-rule" class="w-full"><span class="truncate">{ruleText(fee.rule)}</span></Select.Trigger>
                <Select.Content>{#each data.rules as r (r.value)}<Select.Item value={r.value}>{r.label}</Select.Item>{/each}</Select.Content>
              </Select.Root>
            </Field.Field>
            <Field.Field class="min-w-0" data-invalid={!!errors.default_minimum_cents}>
              <Field.Label for="ads-default-minimum">Minimum a month, or the flat fee</Field.Label>
              <Input id="ads-default-minimum" bind:value={fee.minimum} inputmode="decimal" class="text-right tabular-nums" aria-invalid={!!errors.default_minimum_cents} />
              {#if errors.default_minimum_cents}<Field.Error>Minimum {errors.default_minimum_cents[0]}</Field.Error>{/if}
            </Field.Field>
            <Field.Field class="min-w-0" data-invalid={!!errors.default_percent}>
              <Field.Label for="ads-default-percent">Share of ad spend (%)</Field.Label>
              <Input id="ads-default-percent" type="number" step="0.01" min="0" max="100" bind:value={fee.percent} class="text-right tabular-nums" aria-invalid={!!errors.default_percent} />
              {#if errors.default_percent}<Field.Error>Share {errors.default_percent[0]}</Field.Error>{/if}
            </Field.Field>
          </div>
          <Field.Field data-invalid={!!errors.run_on_day} class="min-w-0 sm:max-w-xs">
            <Field.Label for="ads-run-day">Last month is final on day</Field.Label>
            <Input id="ads-run-day" type="number" min="1" max="28" bind:value={fee.day} aria-invalid={!!errors.run_on_day} />
            <Field.Description>Ad platforms settle a month’s spend for a few days after it ends; until this day it’s still read every night.</Field.Description>
            {#if errors.run_on_day}<Field.Error>Day {errors.run_on_day[0]}</Field.Error>{/if}
          </Field.Field>
          <div><Button type="submit" disabled={busy}>Save</Button></div>
        </form>
      </Card.Content>
    </Card.Root>

    <Card.Root>
      <Card.Header>
        <Card.Title>LuminAds</Card.Title>
        <Card.Description>Where spend comes from, read every night. Give your LuminAds address (with its workspace, such as https://you.luminads.com) and an API token made there; it only reads.</Card.Description>
        <Card.Action><Badge variant={data.luminads_connected ? "default" : "outline"}>{data.luminads_connected ? "Connected" : "Not connected"}</Badge></Card.Action>
      </Card.Header>
      <Card.Content>
        <form class="flex flex-col gap-4" onsubmit={saveConnection}>
          <div class="grid gap-4 sm:grid-cols-2">
            <Field.Field class="min-w-0" data-invalid={!!errors.luminads_url}>
              <Field.Label for="ads-url">Address</Field.Label>
              <Input id="ads-url" type="url" bind:value={conn.url} autocomplete="off" placeholder="https://you.luminads.com" aria-invalid={!!errors.luminads_url} />
              {#if errors.luminads_url}<Field.Error>Address {errors.luminads_url[0]}</Field.Error>{/if}
            </Field.Field>
            <Field.Field class="min-w-0">
              <Field.Label for="ads-token">API token</Field.Label>
              <Input id="ads-token" type="password" bind:value={conn.token} autocomplete="off" placeholder={data.has_token ? "Saved; type to replace it" : ""} />
            </Field.Field>
          </div>
          {#if !data.private_network}
            <p class="text-muted-foreground text-xs">A LuminAds run on this server’s own network needs “Reach this server’s network” ticked for Ads in Settings › Plugins.</p>
          {/if}
          <div><Button type="submit" variant="outline" disabled={busy}>Save and test</Button></div>
        </form>
      </Card.Content>
    </Card.Root>
  {/if}
</SettingsLayout>
