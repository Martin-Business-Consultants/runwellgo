<script>
  // Every invoice (/invoices): what's waiting to be sent, outstanding and
  // overdue at the top; then the list, drafts first, filtered by status.
  // Send all drafts sends each ready draft in turn (posted to QuickBooks and
  // emailed), saying how it went.
  import * as Card from "$lib/components/ui/card/index.js";
  import * as Table from "$lib/components/ui/table/index.js";
  import * as Alert from "$lib/components/ui/alert/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Send from "@lucide/svelte/icons/send";
  import RefreshCw from "@lucide/svelte/icons/refresh-cw";
  import TriangleAlert from "@lucide/svelte/icons/triangle-alert";
  import Receipt from "@lucide/svelte/icons/receipt";
  import IndexToolbar from "$lib/components/IndexToolbar.svelte";
  import EmptyState from "$lib/components/EmptyState.svelte";
  import StatusBadge from "$lib/components/StatusBadge.svelte";
  import { get, post } from "$lib/api.js";
  import { page } from "$lib/page.svelte.js";
  import { session } from "$lib/session.svelte.js";
  import { router, onQuery } from "$lib/router.svelte.js";
  import { toast, toastError, toasts } from "$lib/toast.svelte.js";
  import { confirm } from "$lib/confirm.svelte.js";
  import { money, date, plural } from "$lib/format.js";
  import { iv, badgeStatus } from "./inv.js";

  page.set("Invoices");
  let data = $state(null), sending = $state(null);
  const status = $derived(router.query.get("status") || "");

  async function load() {
    try { data = await get(iv("/invoices", { status: router.query.get("status") })); } catch (e) { toastError(e); }
  }
  onQuery(load);

  // The drafts that can go now (each answers why not, on its own page).
  async function sendAll() {
    const drafts = (await get(iv("/invoices", { status: "draft" }))).invoices;
    if (!drafts.length) return toast("No drafts to send.");
    const ok = await confirm({
      title: `Send ${plural(drafts.length, "invoice")}?`,
      message: `Each is posted to QuickBooks and emailed to its ${session.term("client").toLowerCase()}’s contact with a link to pay. ${money(drafts.reduce((s, d) => s + d.total_cents, 0))} in all.`,
      confirmLabel: "Send them",
    });
    if (!ok) return;
    let sent = 0;
    const failed = [];
    sending = { done: 0, of: drafts.length };
    for (const d of drafts) {
      try { await post(iv(`/invoices/${d.id}/send`), { confirm: true }, { quiet: true }); sent++; }
      catch (e) { failed.push(`${d.client.name}: ${e.message}`); }
      sending = { done: sending.done + 1, of: drafts.length };
    }
    sending = null;
    if (sent) toast(`Sent ${plural(sent, "invoice")}.`);
    if (failed.length) toasts.show(`${plural(failed.length, "invoice")} didn’t go. ${failed[0]}`, "danger");
    load();
  }

  async function syncNow() {
    try { toast((await post(iv("/sync"))).summary); setTimeout(load, 4000); } catch (e) { toastError(e); }
  }

  const filters = $derived(data ? [{ param: "status", current: status, title: "Status", options: [
    { value: "", label: "All" },
    { value: "draft", label: "Drafts", count: data.totals.draft_count },
    { value: "open", label: "Outstanding", count: data.totals.open_count },
    { value: "overdue", label: "Overdue", count: data.totals.overdue_count },
    { value: "paid", label: "Paid" },
  ] }] : []);
</script>

<IndexToolbar {filters}>
  <Button variant="ghost" size="sm" onclick={syncNow}><RefreshCw />Check for payments</Button>
  {#if data?.totals.draft_count}
    <Button size="sm" onclick={sendAll} disabled={!!sending || !!data.blocker}>
      <Send />{sending ? `Sending ${sending.done + 1} of ${sending.of}…` : `Send all drafts (${data.totals.draft_count})`}
    </Button>
  {/if}
</IndexToolbar>

{#if !data}
  <Skeleton class="h-48" />
{:else}
  {#if data.blocker}
    <Alert.Root>
      <TriangleAlert />
      <Alert.Title>Invoices can’t be sent yet</Alert.Title>
      <Alert.Description>
        <p>{data.blocker}.{#if session.can("manage_settings")} <a href="/settings/invoicing" class="underline underline-offset-4">Open Settings › Invoicing</a>{/if}</p>
      </Alert.Description>
    </Alert.Root>
  {/if}

  <div class="grid gap-3 sm:grid-cols-3">
    {#each [
      ["To send", data.totals.draft_cents, `${plural(data.totals.draft_count, "draft")}`, "draft"],
      ["Outstanding", data.totals.open_cents, `${plural(data.totals.open_count, "invoice")} sent, unpaid`, "open"],
      ["Overdue", data.totals.overdue_cents, `${plural(data.totals.overdue_count, "invoice")} past due`, "overdue"],
    ] as [label, cents, line, value] (value)}
      <a href={`/invoices?status=${value}`} class="bg-card hover:bg-muted/50 focus-visible:ring-ring flex flex-col gap-1 rounded-xl border p-4 outline-none focus-visible:ring-2">
        <span class="text-muted-foreground text-sm">{label}</span>
        <span class="text-2xl font-bold tabular-nums" class:text-destructive={value === "overdue" && cents > 0}>{money(cents)}</span>
        <span class="text-muted-foreground text-xs">{line}</span>
      </a>
    {/each}
  </div>

  {#if !data.invoices.length}
    <EmptyState icon={Receipt} title={status ? "No invoices here." : "No invoices yet."}
      description={`A service’s invoice is drafted at the start of each period; draft one for fixed-price work from its ${session.term("engagement").toLowerCase()}’s Invoices tab.`} />
  {:else}
    <Card.Root class="py-0">
      <Table.Root>
        <Table.Header>
          <Table.Row>
            <Table.Head>Invoice</Table.Head>
            <Table.Head>{session.term("client")}</Table.Head>
            <Table.Head class="hidden md:table-cell">For</Table.Head>
            <Table.Head class="text-right">Amount</Table.Head>
            <Table.Head class="hidden sm:table-cell">Due</Table.Head>
            <Table.Head>Status</Table.Head>
          </Table.Row>
        </Table.Header>
        <Table.Body>
          {#each data.invoices as inv (inv.id)}
            <Table.Row>
              <Table.Cell>
                <a href={inv.path} class="font-medium hover:underline">{inv.number ? `#${inv.number}` : "Draft"}</a>
                <span class="text-muted-foreground block text-xs">{inv.kind_label}</span>
              </Table.Cell>
              <Table.Cell class="max-w-48 truncate">{inv.client.name}</Table.Cell>
              <Table.Cell class="hidden max-w-64 truncate md:table-cell">
                {#if inv.engagement}<a href={`/engagements/${inv.engagement.ref}`} class="hover:underline">{inv.engagement.ref}</a> <span class="text-muted-foreground">{inv.engagement.title}</span>{/if}
              </Table.Cell>
              <Table.Cell class="text-right tabular-nums">
                {inv.total}
                {#if inv.status === "partly_paid"}<span class="text-muted-foreground block text-xs">{inv.balance} due</span>{/if}
              </Table.Cell>
              <Table.Cell class="hidden tabular-nums sm:table-cell" >
                <span class:text-destructive={inv.status === "overdue"}>{inv.due_on ? date(inv.due_on) : ""}</span>
              </Table.Cell>
              <Table.Cell>
                <StatusBadge status={badgeStatus(inv.status)} label={inv.status_label} />
                {#if inv.last_error}<span class="text-destructive block text-xs">Needs attention</span>{/if}
              </Table.Cell>
            </Table.Row>
          {/each}
        </Table.Body>
      </Table.Root>
    </Card.Root>
  {/if}
{/if}
