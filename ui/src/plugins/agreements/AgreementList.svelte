<script>
  // Documents as a table: title and kind, who it's for, the price, its
  // state, and when it last moved. The index and the record tabs share it.
  import * as Card from "$lib/components/ui/card/index.js";
  import * as Table from "$lib/components/ui/table/index.js";
  import StatusBadge from "$lib/components/StatusBadge.svelte";
  import { session } from "$lib/session.svelte.js";
  import { timeAgo } from "$lib/format.js";
  import { badgeStatus } from "./agr.js";

  let { agreements, showClient = true } = $props();
  const when = (a) => a.signed_at || a.declined_at || a.withdrawn_at || a.sent_at || a.updated_at;
</script>

<Card.Root class="py-0">
  <Table.Root>
    <Table.Header>
      <Table.Row>
        <Table.Head>Title</Table.Head>
        {#if showClient}<Table.Head class="hidden sm:table-cell">{session.term("client")}</Table.Head>{/if}
        <Table.Head class="hidden text-right md:table-cell">Price</Table.Head>
        <Table.Head>State</Table.Head>
        <Table.Head class="hidden lg:table-cell">Last change</Table.Head>
      </Table.Row>
    </Table.Header>
    <Table.Body>
      {#each agreements as a (a.id)}
        <Table.Row>
          <Table.Cell class="max-w-80 whitespace-normal">
            <a href={a.path} class="block font-medium hover:underline">{a.title}</a>
            <span class="text-muted-foreground block truncate text-xs">{a.kind_label}{#if a.work} · {a.work.ref}{/if}</span>
          </Table.Cell>
          {#if showClient}<Table.Cell class="hidden max-w-48 truncate sm:table-cell">{a.client?.name}</Table.Cell>{/if}
          <Table.Cell class="hidden text-right tabular-nums md:table-cell">
            {#if a.price}{a.price.amount}{#if a.price.cadence}<span class="text-muted-foreground"> / {({ weekly: "wk", monthly: "mo", quarterly: "qtr" })[a.price.cadence]}</span>{/if}{/if}
          </Table.Cell>
          <Table.Cell><StatusBadge status={badgeStatus(a.state)} label={a.state_label} /></Table.Cell>
          <Table.Cell class="text-muted-foreground hidden text-sm lg:table-cell">{timeAgo(when(a))}</Table.Cell>
        </Table.Row>
      {/each}
    </Table.Body>
  </Table.Root>
</Card.Root>
