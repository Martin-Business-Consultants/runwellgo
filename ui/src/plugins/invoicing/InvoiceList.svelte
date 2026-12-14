<script>
  // A record's invoices, newest first, in a frame: each one's number or
  // Draft, what it's for, its amount, due date and status.
  import * as Table from "$lib/components/ui/table/index.js";
  import Frame from "$lib/components/Frame.svelte";
  import StatusBadge from "$lib/components/StatusBadge.svelte";
  import { date } from "$lib/format.js";
  import { badgeStatus } from "./inv.js";

  let { invoices, title = "Invoices" } = $props();
</script>

<Frame {title} bare>
  <Table.Root>
    <Table.Header>
      <Table.Row>
        <Table.Head>Invoice</Table.Head>
        <Table.Head class="hidden sm:table-cell">For</Table.Head>
        <Table.Head class="text-right">Amount</Table.Head>
        <Table.Head class="hidden sm:table-cell">Due</Table.Head>
        <Table.Head>Status</Table.Head>
      </Table.Row>
    </Table.Header>
    <Table.Body>
      {#each invoices as inv (inv.id)}
        <Table.Row>
          <Table.Cell><a href={inv.path} class="font-medium hover:underline">{inv.number ? `#${inv.number}` : "Draft"}</a></Table.Cell>
          <Table.Cell class="text-muted-foreground hidden max-w-64 truncate sm:table-cell">{inv.lines[0]?.description || inv.kind_label}</Table.Cell>
          <Table.Cell class="text-right tabular-nums">{inv.total}</Table.Cell>
          <Table.Cell class="hidden tabular-nums sm:table-cell"><span class:text-destructive={inv.status === "overdue"}>{inv.due_on ? date(inv.due_on) : ""}</span></Table.Cell>
          <Table.Cell><StatusBadge status={badgeStatus(inv.status)} label={inv.status_label} /></Table.Cell>
        </Table.Row>
      {/each}
    </Table.Body>
  </Table.Root>
</Frame>
