<script>
  // Ad services' months as a table: by service on the Ads page, by month on
  // a piece of work's Ads tab. A running month adds where it's heading. The
  // Fee header carries the total of the rows shown, on hover, for owners
  // (totals, from the server). Each row offers what its state allows:
  // draft it in Invoicing, read it again, skip it, or put it back.
  import * as Table from "$lib/components/ui/table/index.js";
  import * as Tooltip from "$lib/components/ui/tooltip/index.js";
  import * as Dialog from "$lib/components/ui/dialog/index.js";
  import * as Field from "$lib/components/ui/field/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import RefreshCw from "@lucide/svelte/icons/refresh-cw";
  import StatusBadge from "$lib/components/StatusBadge.svelte";
  import { post, del } from "$lib/api.js";
  import { session } from "$lib/session.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { timeAgo } from "$lib/format.js";
  import { ad, badgeStatus } from "./ads.svelte.js";

  let { statements, showWork = false, totals = null, onchange = () => {} } = $props();
  let busy = $state(null), skipping = $state(null), reason = $state("");

  const projecting = $derived(statements.some((s) => s.partial));
  const shortDay = (ymd) => new Date(ymd + "T00:00:00").toLocaleDateString(undefined, { month: "short", day: "numeric" });
  const shortMonth = (ym) => { const [y, m] = ym.split("-").map(Number); return new Date(y, m - 1, 1).toLocaleDateString(undefined, { month: "short", year: "numeric" }); };

  async function act(s, what) {
    busy = s.id;
    try {
      let r;
      if (what === "draft") r = await post(ad(`/statements/${s.id}/invoice`));
      else if (what === "restore") r = await del(ad(`/statements/${s.id}/skip`));
      else if (what === "refresh") r = await post(ad("/refresh"), { work_id: String(s.work_id), period: s.period_on });
      toast(r.summary);
      onchange(what === "refresh" ? 2500 : 600);
    } catch (e) { toastError(e); }
    busy = null;
  }

  async function skip(e) {
    e.preventDefault();
    const s = skipping;
    busy = s.id;
    try { toast((await post(ad(`/statements/${s.id}/skip`), { reason })).summary); skipping = null; onchange(600); }
    catch (err) { toastError(err); }
    busy = null;
  }
</script>

<Table.Root>
  <Table.Header>
    <Table.Row>
      <Table.Head>{showWork ? session.term("engagement") : "Month"}</Table.Head>
      <Table.Head class="text-right">Ad spend</Table.Head>
      <Table.Head class="text-right">
        {#if totals}
          <Tooltip.Root>
            <Tooltip.Trigger>
              {#snippet child({ props })}<button {...props} type="button" class="cursor-help underline decoration-dotted underline-offset-4">Fee</button>{/snippet}
            </Tooltip.Trigger>
            <Tooltip.Content>{totals}</Tooltip.Content>
          </Tooltip.Root>
        {:else}Fee{/if}
      </Table.Head>
      {#if projecting}<Table.Head class="hidden text-right md:table-cell">Heading for</Table.Head>{/if}
      <Table.Head class="hidden lg:table-cell">Why</Table.Head>
      <Table.Head>State</Table.Head>
      <Table.Head><span class="sr-only">Actions</span></Table.Head>
    </Table.Row>
  </Table.Header>
  <Table.Body>
    {#each statements as s (s.id)}
      <Table.Row>
        <Table.Cell class="max-w-64">
          {#if showWork}
            <a href={`/engagements/${s.work.ref}?tab=ads`} class="block truncate font-medium hover:underline">{s.work.title}</a>
            <span class="text-muted-foreground block truncate text-xs">{s.work.ref} · {s.client.name}</span>
          {:else}
            <span class="font-medium tabular-nums">{shortMonth(s.period)}</span>
          {/if}
        </Table.Cell>
        <Table.Cell class="text-right tabular-nums">
          {s.spend}
          {#if s.partial}<span class="text-muted-foreground block text-xs">to {shortDay(s.through_on)}</span>{/if}
        </Table.Cell>
        <Table.Cell class="text-right font-semibold tabular-nums">{s.fee}</Table.Cell>
        {#if projecting}
          <Table.Cell class="hidden text-right tabular-nums md:table-cell">
            {#if s.partial}
              <span title={`Spend ${s.heading_for_spend} at the pace of ${s.days_counted} of ${s.days_in_month} days`}>{s.heading_for_fee}</span>
            {:else}<span class="text-muted-foreground">{s.fee}</span>{/if}
          </Table.Cell>
        {/if}
        <Table.Cell class="hidden max-w-72 lg:table-cell">
          <span class="block text-sm">{s.basis_name}</span>
          <span class="text-muted-foreground block text-xs whitespace-normal">{s.why}</span>
        </Table.Cell>
        <Table.Cell class="max-w-56 whitespace-normal">
          <span title={s.state === "running" ? `Spend through ${shortDay(s.through_on)}, read ${timeAgo(s.refreshed_at)}` : undefined}>
            <StatusBadge status={badgeStatus(s)} label={s.state_label} />
          </span>
          {#if s.invoice && s.state !== "skipped"}<a href={s.invoice.path} class="text-primary block text-xs underline-offset-4 hover:underline">Draft invoice{s.invoice.drafted_at ? ` · ${new Date(s.invoice.drafted_at).toLocaleDateString(undefined, { month: "short", day: "numeric" })}` : ""}</a>{/if}
          {#if s.skip_reason}<span class="text-muted-foreground block text-xs">{s.skip_reason}</span>{/if}
          {#if s.error}<span class="text-destructive block text-xs">{s.error}</span>{/if}
        </Table.Cell>
        <Table.Cell>
          <div class="flex items-center justify-end gap-1">
            {#if s.invoiceable}<Button variant="outline" size="sm" disabled={busy === s.id} onclick={() => act(s, "draft")}>Draft invoice</Button>{/if}
            {#if s.refreshable}
              <Button variant="ghost" size="icon-sm" disabled={busy === s.id} onclick={() => act(s, "refresh")} title="Read it again from LuminAds">
                <RefreshCw /><span class="sr-only">Read {s.period_name} again</span>
              </Button>
            {/if}
            {#if s.skippable}<Button variant="ghost" size="sm" disabled={busy === s.id} onclick={() => { reason = ""; skipping = s; }} title="Don’t bill this month">Skip</Button>{/if}
            {#if s.restorable}<Button variant="ghost" size="sm" disabled={busy === s.id} onclick={() => act(s, "restore")}>Restore</Button>{/if}
          </div>
        </Table.Cell>
      </Table.Row>
    {/each}
  </Table.Body>
</Table.Root>

<Dialog.Root open={!!skipping} onOpenChange={(v) => { if (!v) skipping = null; }}>
  <Dialog.Content class="sm:max-w-md">
    {#if skipping}
      <form onsubmit={skip} class="flex flex-col gap-4">
        <Dialog.Header>
          <Dialog.Title>Don’t bill {skipping.period_name}?</Dialog.Title>
          <Dialog.Description>
            {#if skipping.state === "invoiced"}Its draft in Invoicing is discarded (unless it was already sent).
            {:else if skipping.state === "running"}It isn’t drafted in Invoicing when it becomes final.
            {:else}It isn’t drafted in Invoicing.{/if}
            Restore puts it back.
          </Dialog.Description>
        </Dialog.Header>
        <Field.Field>
          <Field.Label for="ads-skip-reason">Why (optional)</Field.Label>
          <Input id="ads-skip-reason" bind:value={reason} autocomplete="off" maxlength={255} />
        </Field.Field>
        <Dialog.Footer>
          <Dialog.Close>{#snippet child({ props })}<Button {...props} variant="outline">Not now</Button>{/snippet}</Dialog.Close>
          <Button type="submit" disabled={busy === skipping.id}>Skip it</Button>
        </Dialog.Footer>
      </form>
    {/if}
  </Dialog.Content>
</Dialog.Root>
