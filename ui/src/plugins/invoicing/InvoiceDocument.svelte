<script>
  // An invoice as the client sees it: who it's from and to, its number and
  // dates, its lines and total, what's been paid and what's due, and the
  // note and footer. The staff view of a sent invoice and the client's own
  // page (/i/:token) both draw it; it prints as a page of its own.
  import StatusBadge from "$lib/components/StatusBadge.svelte";
  import { date } from "$lib/format.js";
  import { badgeStatus } from "./inv.js";

  // inv: {label, status, status_label, from, bill_to, sent_to, issued_on,
  // due_on, lines: [{description, amount}], total, paid, balance, memo, footer}
  let { inv, headingLevel = 1 } = $props();
  const paidSome = $derived(inv.paid && inv.paid !== "$0.00");
</script>

<article class="bg-card text-card-foreground rounded-xl border p-6 sm:p-10 print:border-0 print:p-0" aria-label={inv.label}>
  <header class="flex flex-wrap items-start justify-between gap-4">
    <div class="flex flex-col gap-1">
      <p class="text-base font-bold">{inv.from}</p>
      {#if inv.from_email}<p class="text-muted-foreground text-sm">{inv.from_email}</p>{/if}
    </div>
    <div class="flex flex-col items-end gap-1 text-right">
      <svelte:element this={`h${headingLevel}`} class="text-2xl font-bold tracking-tight">{inv.label}</svelte:element>
      <StatusBadge status={badgeStatus(inv.status)} label={inv.status_label} />
    </div>
  </header>

  <dl class="mt-8 grid grid-cols-2 gap-x-6 gap-y-4 text-sm sm:grid-cols-4">
    <div class="col-span-2 flex flex-col gap-0.5">
      <dt class="text-muted-foreground">Bill to</dt>
      <dd class="font-medium">{inv.bill_to}</dd>
      {#if inv.sent_to}<dd class="text-muted-foreground">{inv.sent_to}</dd>{/if}
    </div>
    {#if inv.issued_on}
      <div class="flex flex-col gap-0.5"><dt class="text-muted-foreground">Issued</dt><dd class="tabular-nums">{date(inv.issued_on)}</dd></div>
    {/if}
    {#if inv.due_on}
      <div class="flex flex-col gap-0.5"><dt class="text-muted-foreground">Due</dt><dd class="tabular-nums" class:text-destructive={inv.status === "overdue"}>{date(inv.due_on)}</dd></div>
    {/if}
  </dl>

  <table class="mt-8 w-full text-sm">
    <thead>
      <tr class="text-muted-foreground border-b text-left">
        <th scope="col" class="py-2 font-medium">Description</th>
        <th scope="col" class="py-2 text-right font-medium">Amount</th>
      </tr>
    </thead>
    <tbody>
      {#each inv.lines as l, i (i)}
        <tr class="border-b">
          <td class="py-3 pr-4 align-top">{l.description}</td>
          <td class="py-3 text-right align-top tabular-nums whitespace-nowrap">{l.amount}</td>
        </tr>
      {/each}
    </tbody>
    <tfoot>
      <tr>
        <th scope="row" class="pt-4 text-left font-semibold">Total</th>
        <td class="pt-4 text-right font-semibold tabular-nums">{inv.total}</td>
      </tr>
      {#if paidSome}
        <tr>
          <th scope="row" class="text-muted-foreground pt-1 text-left font-normal">Paid</th>
          <td class="text-muted-foreground pt-1 text-right tabular-nums">−{inv.paid}</td>
        </tr>
      {/if}
      {#if inv.status !== "draft" && inv.status !== "void"}
        <tr>
          <th scope="row" class="pt-3 text-left text-base font-bold">{inv.status === "paid" ? "Balance" : "Amount due"}</th>
          <td class="pt-3 text-right text-base font-bold tabular-nums">{inv.balance}</td>
        </tr>
      {/if}
    </tfoot>
  </table>

  {#if inv.memo}<p class="mt-8 text-sm whitespace-pre-line">{inv.memo}</p>{/if}
  {#if inv.footer}<p class="text-muted-foreground mt-6 border-t pt-4 text-xs whitespace-pre-line">{inv.footer}</p>{/if}
</article>
