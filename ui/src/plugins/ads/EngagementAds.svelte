<script>
  // A piece of work's Ads tab. Untagged: one button to tag it PPC. Tagged:
  // this month so far (spend, the fee and why, where it's heading), its
  // settings (LuminAds accounts, its own fee terms or the defaults, the first
  // month counted, paused or counting), then its months. Each final month's
  // fee is drafted in Invoicing.
  import * as Card from "$lib/components/ui/card/index.js";
  import * as Field from "$lib/components/ui/field/index.js";
  import * as Select from "$lib/components/ui/select/index.js";
  import * as Alert from "$lib/components/ui/alert/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Checkbox } from "$lib/components/ui/checkbox/index.js";
  import { Switch } from "$lib/components/ui/switch/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Tag from "@lucide/svelte/icons/tag";
  import RefreshCw from "@lucide/svelte/icons/refresh-cw";
  import TriangleAlert from "@lucide/svelte/icons/triangle-alert";
  import Frame from "$lib/components/Frame.svelte";
  import { get, patch, post, del } from "$lib/api.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { confirm } from "$lib/confirm.svelte.js";
  import { timeAgo } from "$lib/format.js";
  import StatementsTable from "./StatementsTable.svelte";
  import { ad, toCents, toAmount, loadTagged } from "./ads.svelte.js";

  let { record } = $props();
  let data = $state(null), choices = $state(null), busy = $state(false), errors = $state({});
  let form = $state({ accounts: [], rule: "", minimum: "", percent: "", starts: "", active: true });

  const path = $derived(ad(`/work/${encodeURIComponent(record.ref)}`));

  function fill(d) {
    data = d;
    errors = {};
    if (d.plan) {
      const p = d.plan;
      form = { accounts: p.luminads_accounts.map((a) => a.id), rule: p.rule || "", minimum: toAmount(p.minimum_cents), percent: p.percent ?? "", starts: p.starts_on.slice(0, 7), active: p.active };
      if (!choices) get(ad("/choices"), { quiet: true }).then((r) => (choices = r)).catch(() => (choices = { luminads_accounts: [], error: "LuminAds couldn’t be asked." }));
    }
  }
  function load() { get(path).then(fill).catch(toastError); }
  $effect(load);

  async function tag() {
    busy = true;
    try { const r = await patch(path, { plan: { kind: "ppc" } }); fill(r); toast(r.summary); loadTagged(true); }
    catch (e) { toastError(e); }
    busy = false;
  }

  async function save(e) {
    e.preventDefault();
    const minimum = toCents(form.minimum);
    if (minimum === null) { errors = { minimum_cents: ["isn’t an amount"] }; return; }
    busy = true;
    errors = {};
    try {
      const r = await patch(path, { plan: {
        luminads_account_ids: form.accounts, rule: form.rule, minimum_cents: minimum, percent: form.percent === "" ? "" : Number(form.percent),
        starts_on: form.starts ? form.starts + "-01" : "", active: form.active,
      } });
      fill(r); toast(r.summary); loadTagged(true);
      if (r.summary.includes("Reading")) setTimeout(load, 2500);
    } catch (err) { errors = err.errors || {}; if (!Object.keys(errors).length) toastError(err); }
    busy = false;
  }

  async function untag() {
    if (!(await confirm({ title: "Remove the PPC tag?", message: `${record.title} stops being an ad service, and its months here go too. Invoices already drafted stay in Invoicing.`, confirmLabel: "Remove it", destructive: true }))) return;
    try { toast((await del(path)).summary); loadTagged(true); load(); } catch (e) { toastError(e); }
  }

  async function refresh() {
    busy = true;
    try { toast((await post(ad("/refresh"), { work_id: String(record.id) })).summary); setTimeout(load, 2500); }
    catch (e) { toastError(e); }
    busy = false;
  }

  const accountOptions = $derived.by(() => {
    const seen = new Map();
    for (const a of choices?.luminads_accounts || []) seen.set(a.id, a.name);
    for (const a of data?.plan?.luminads_accounts || []) if (!seen.has(a.id)) seen.set(a.id, a.name);
    return [...seen].map(([id, name]) => ({ id, name }));
  });
  const ruleLabel = (r) => data.defaults && ({ greater_of: "The minimum or the share, whichever is greater", flat: "A flat fee (the minimum)", percent: "A share of spend only" })[r];
  const cur = $derived(data?.current);
  const month = new Date().toLocaleDateString(undefined, { month: "long" });
  const shortDay = (ymd) => new Date(ymd + "T00:00:00").toLocaleDateString(undefined, { month: "short", day: "numeric" });
  const blocker = $derived(data && (data.luminads_blocker || data.plan?.blocker));
</script>

{#if !data}
  <Skeleton class="h-40" />
{:else if !data.plan}
  <Card.Root>
    <Card.Header>
      <Card.Title>Not an ad service</Card.Title>
      <Card.Description>Tag {record.title} as PPC to keep what it costs current: its ad spend from LuminAds and the management fee it comes to ({data.defaults.terms} by default), drafted in Invoicing each month once it’s final.</Card.Description>
    </Card.Header>
    <Card.Content><div><Button onclick={tag} disabled={busy}><Tag />Tag as PPC</Button></div></Card.Content>
  </Card.Root>
{:else}
  <div class="flex flex-col gap-4">
    <Card.Root>
      <Card.Header>
        <Card.Title>{month} so far</Card.Title>
        {#if data.plan.luminads_accounts.length}<Card.Description>Spend on {data.plan.luminads_accounts.map((a) => a.name).join(", ")}.</Card.Description>{/if}
        {#if data.plan.active && !blocker}
          <Card.Action><Button variant="outline" size="sm" onclick={refresh} disabled={busy}><RefreshCw />Refresh now</Button></Card.Action>
        {/if}
      </Card.Header>
      <Card.Content class="flex flex-col gap-4">
        {#if blocker}
          <Alert.Root><TriangleAlert /><Alert.Title>Still needed: {blocker}.</Alert.Title></Alert.Root>
        {/if}
        {#if data.plan.last_error}
          <Alert.Root variant="destructive"><TriangleAlert /><Alert.Title>Couldn’t be read</Alert.Title><Alert.Description>{data.plan.last_error}</Alert.Description></Alert.Root>
        {/if}
        {#if cur}
          <dl class="grid gap-4 text-sm sm:grid-cols-3">
            <div><dt class="text-muted-foreground">Ad spend</dt><dd class="text-lg font-semibold tabular-nums">{cur.spend}</dd><dd class="text-muted-foreground text-xs">through {shortDay(cur.through_on)}</dd></div>
            <div><dt class="text-muted-foreground">Fee</dt><dd class="text-lg font-semibold tabular-nums">{cur.fee}</dd><dd class="text-muted-foreground text-xs">{cur.why}</dd></div>
            {#if cur.partial}
              <div><dt class="text-muted-foreground">Heading for</dt><dd class="text-lg font-semibold tabular-nums">{cur.heading_for_fee}</dd><dd class="text-muted-foreground text-xs">on {cur.heading_for_spend} of spend at this pace</dd></div>
            {/if}
          </dl>
          <p class="text-muted-foreground text-xs">Read from LuminAds {timeAgo(cur.refreshed_at)}; again every night.</p>
        {:else if !data.plan.active}
          <p class="text-muted-foreground text-sm">Paused: its cost isn’t read.</p>
        {:else if !blocker}
          <p class="text-muted-foreground text-sm">Not read yet. It’s read every night, or now.</p>
        {/if}
      </Card.Content>
    </Card.Root>

    <Card.Root>
      <Card.Header>
        <Card.Title>Settings</Card.Title>
        <Card.Description>Its fee is {data.plan.terms}{data.plan.own_terms ? " (its own terms)" : ""}.</Card.Description>
      </Card.Header>
      <Card.Content>
        <form onsubmit={save} class="flex flex-col gap-5">
          <fieldset class="flex flex-col gap-2">
            <legend class="mb-1 text-sm font-medium">LuminAds accounts</legend>
            {#if !choices}
              <Skeleton class="h-6 w-48" />
            {:else if accountOptions.length}
              {#each accountOptions as a (a.id)}
                <label class="flex items-center gap-3 text-sm">
                  <Checkbox checked={form.accounts.includes(a.id)} onCheckedChange={(v) => (form.accounts = v ? [...form.accounts, a.id] : form.accounts.filter((x) => x !== a.id))} />
                  <span>{a.name}</span>
                </label>
              {/each}
            {/if}
            <p class="text-muted-foreground text-xs">{choices?.error || "Their spend, added together, is this service’s."}</p>
          </fieldset>
          <div class="grid gap-4 sm:grid-cols-3">
            <Field.Field class="min-w-0" data-invalid={!!errors.rule}>
              <Field.Label for="ads-rule">Fee</Field.Label>
              <Select.Root type="single" bind:value={form.rule}>
                <Select.Trigger id="ads-rule" class="w-full"><span class="truncate">{form.rule ? ruleLabel(form.rule) : "The default"}</span></Select.Trigger>
                <Select.Content>
                  <Select.Item value="">The default</Select.Item>
                  {#each ["greater_of", "flat", "percent"] as r (r)}<Select.Item value={r}>{ruleLabel(r)}</Select.Item>{/each}
                </Select.Content>
              </Select.Root>
            </Field.Field>
            <Field.Field class="min-w-0" data-invalid={!!errors.minimum_cents}>
              <Field.Label for="ads-minimum">Minimum, or the flat fee</Field.Label>
              <Input id="ads-minimum" bind:value={form.minimum} inputmode="decimal" class="text-right tabular-nums" placeholder={data.defaults.minimum} aria-invalid={!!errors.minimum_cents} />
              {#if errors.minimum_cents}<Field.Error>Minimum {errors.minimum_cents[0]}</Field.Error>{/if}
            </Field.Field>
            <Field.Field class="min-w-0" data-invalid={!!errors.percent}>
              <Field.Label for="ads-percent">Share of spend (%)</Field.Label>
              <Input id="ads-percent" type="number" step="0.01" min="0" max="100" bind:value={form.percent} class="text-right tabular-nums" placeholder={`${data.defaults.percent}`} aria-invalid={!!errors.percent} />
              {#if errors.percent}<Field.Error>Share {errors.percent[0]}</Field.Error>{/if}
            </Field.Field>
          </div>
          <p class="text-muted-foreground -mt-3 text-xs">Left blank, the default applies: {data.defaults.terms}.</p>
          <div class="grid gap-4 sm:grid-cols-3">
            <Field.Field class="min-w-0" data-invalid={!!errors.starts_on}>
              <Field.Label for="ads-starts">First month counted</Field.Label>
              <Input id="ads-starts" type="month" bind:value={form.starts} aria-invalid={!!errors.starts_on} />
              {#if errors.starts_on}<Field.Error>First month {errors.starts_on[0]}</Field.Error>{/if}
            </Field.Field>
            <Field.Field orientation="horizontal" class="sm:col-span-2 sm:self-end">
              <Switch id="ads-active" bind:checked={form.active} />
              <Field.Content>
                <Field.Label for="ads-active">Counting</Field.Label>
                <Field.Description>Off pauses it: its cost stops being read, and its months are kept.</Field.Description>
              </Field.Content>
            </Field.Field>
          </div>
          <div class="flex flex-wrap gap-2">
            <Button type="submit" disabled={busy}>Save</Button>
            <Button variant="ghost" class="text-destructive ml-auto" onclick={untag}>Remove the PPC tag</Button>
          </div>
        </form>
      </Card.Content>
    </Card.Root>

    {#if data.statements.length}
      <Frame title="Months" description={`A month is final on day ${data.defaults.run_on_day} of the next, once ad platforms have settled its spend; its fee is then drafted in Invoicing.`} bare>
        <StatementsTable statements={data.statements} onchange={(ms) => setTimeout(load, ms)} />
      </Frame>
    {/if}
  </div>
{/if}
