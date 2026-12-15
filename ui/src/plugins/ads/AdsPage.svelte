<script>
  // Ads (/ads): every ad service's figure for a month, this month by
  // default so the cost is current, narrowed by month and state, with what
  // couldn't be read and why. Owners see the total of the fees listed, and
  // where they're heading, on the Fee header. Refresh reads the month again
  // from LuminAds.
  import * as Alert from "$lib/components/ui/alert/index.js";
  import * as Card from "$lib/components/ui/card/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import RefreshCw from "@lucide/svelte/icons/refresh-cw";
  import TriangleAlert from "@lucide/svelte/icons/triangle-alert";
  import Megaphone from "@lucide/svelte/icons/megaphone";
  import IndexToolbar from "$lib/components/IndexToolbar.svelte";
  import EmptyState from "$lib/components/EmptyState.svelte";
  import { get, post } from "$lib/api.js";
  import { page } from "$lib/page.svelte.js";
  import { session } from "$lib/session.svelte.js";
  import { router, onQuery } from "$lib/router.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { plural } from "$lib/format.js";
  import StatementsTable from "./StatementsTable.svelte";
  import { ad, STATES, monthName } from "./ads.svelte.js";

  page.set("Ads");
  let data = $state(null), busy = $state(false);
  const period = $derived(router.query.get("period") || "");
  const stateFilter = $derived(router.query.get("state") || "");

  async function load() {
    try { data = await get(ad("/statements", { period: router.query.get("period"), state: router.query.get("state") })); } catch (e) { toastError(e); }
  }
  onQuery(load);

  // Read again a moment after asking (LuminAds is read in the background).
  function later(ms = 600) { setTimeout(load, ms); }

  async function refresh() {
    busy = true;
    try { toast((await post(ad("/refresh"), { period: (data.period || data.months[0]) + "-01" })).summary); later(2500); }
    catch (e) { toastError(e); }
    busy = false;
  }

  const filters = $derived(data ? [
    { param: "period", current: period || data.months[0], title: "Month", options: [...data.months.map((m) => ({ value: m, label: monthName(m) })), { value: "all", label: "Every month" }] },
    { param: "state", current: stateFilter, title: "State", options: [{ value: "", label: "Any state" }, ...STATES.map(([value, label]) => ({ value, label }))] },
  ] : []);

  const totals = $derived(data?.total_fee != null
    ? `Total: ${data.total_fee} across ${plural(data.counted, data.period ? "service" : "monthly figure")}${data.skipped_left_out ? " (skipped left out)" : ""}, on ${data.total_spend} of ad spend${data.heading_for_fee ? `. Heading for ${data.heading_for_fee} at this pace` : ""}.`
    : null);
  const shownMonth = $derived(data ? monthName(data.period || data.months[0]).split(" ")[0] : "");
</script>

<IndexToolbar {filters}>
  {#if data && !data.luminads_blocker}
    <Button variant="outline" size="sm" onclick={refresh} disabled={busy}><RefreshCw />Refresh {shownMonth} now</Button>
  {/if}
</IndexToolbar>

{#if !data}
  <Skeleton class="h-48" />
{:else}
  {#if data.luminads_blocker}
    <Alert.Root>
      <TriangleAlert />
      <Alert.Title>Spend can’t be read yet</Alert.Title>
      <Alert.Description><p>{data.luminads_blocker}.{#if session.can("manage_settings")} <a href="/settings/ads" class="underline underline-offset-4">Open Settings › Ads</a>{/if}</p></Alert.Description>
    </Alert.Root>
  {/if}
  {#if data.not_read.length}
    <Alert.Root variant="destructive">
      <TriangleAlert />
      <Alert.Title>Couldn’t be read</Alert.Title>
      <Alert.Description>
        <ul class="flex flex-col gap-1">
          {#each data.not_read as t (t.work.id)}
            <li><a href={`/engagements/${t.work.ref}?tab=ads`} class="underline underline-offset-4">{t.work.title}</a>: {t.error}</li>
          {/each}
        </ul>
      </Alert.Description>
    </Alert.Root>
  {/if}

  <p class="text-muted-foreground text-sm">
    Each PPC service’s spend and fee is read from LuminAds every night; a month is final on day {data.run_on_day} of the next, and its fee is then drafted in
    <a href="/invoices?status=draft" class="text-primary underline-offset-4 hover:underline">Invoicing</a> for you to review and send. Default fee: {data.terms}.
  </p>

  {#if data.statements.length}
    <Card.Root class="py-0"><StatementsTable statements={data.statements} showWork {totals} onchange={later} /></Card.Root>
  {/if}
  {#if data.not_read_yet.length}
    <p class="text-muted-foreground text-sm">
      Not read yet for {monthName(data.period)}:
      {#each data.not_read_yet as w, i (w.id)}{i ? ", " : ""}<a href={`/engagements/${w.ref}?tab=ads`} class="text-foreground hover:underline">{w.title}</a>{/each}.
    </p>
  {/if}
  {#if !data.statements.length && !data.not_read_yet.length}
    <EmptyState icon={Megaphone} title={stateFilter || period ? "Nothing here." : "No ad services yet."}
      description={`Tag a ${session.term("engagement").toLowerCase()} as PPC on its Ads tab and link its LuminAds accounts; what it costs shows here.`} />
  {/if}
{/if}
