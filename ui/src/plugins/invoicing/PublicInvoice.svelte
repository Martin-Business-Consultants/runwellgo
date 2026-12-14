<script>
  // The invoice a client opens from their email (/i/<token>), no sign-in:
  // the invoice itself, a Pay button (QuickBooks' pay page) while something
  // is due, and Print or save. No sidebar: a centered column, like the
  // approval page.
  import * as Card from "$lib/components/ui/card/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Printer from "@lucide/svelte/icons/printer";
  import CreditCard from "@lucide/svelte/icons/credit-card";
  import RunwellMark from "$lib/components/RunwellMark.svelte";
  import InvoiceDocument from "./InvoiceDocument.svelte";
  import { get } from "$lib/api.js";
  import { iv } from "./inv.js";

  let { params } = $props();
  let data = $state(null), failed = $state("");

  // svelte-ignore state_referenced_locally
  get(iv(`/public/${params.token}`), { quiet: true })
    .then((r) => {
      data = r;
      document.title = `${r.label} from ${r.from.name}`;
    })
    .catch((e) => (failed = e.status === 404 ? "This invoice link doesn’t work. Ask whoever sent it for a new one." : e.message));

  const inv = $derived(data && { ...data, from: data.from.name, from_email: data.from.email });
</script>

<main class="bg-muted flex min-h-svh flex-col items-center gap-6 p-4 sm:p-10 print:bg-white print:p-0">
  <div class="flex w-full max-w-3xl flex-col gap-6">
    {#if failed}
      <div class="flex items-center gap-2 self-center font-medium"><RunwellMark class="size-7" />Invoice</div>
      <Card.Root>
        <Card.Header><Card.Title><h1>Couldn’t open this invoice</h1></Card.Title></Card.Header>
        <Card.Content><p class="text-sm">{failed}</p></Card.Content>
      </Card.Root>
    {:else if !data}
      <Skeleton class="h-96" />
    {:else}
      <div class="flex flex-wrap items-center justify-end gap-2 print:hidden">
        {#if data.payment_link}
          <Button href={data.payment_link} target="_blank" rel="noopener"><CreditCard />Pay {data.balance}</Button>
        {/if}
        <Button variant="outline" onclick={() => window.print()}><Printer />Print or save as PDF</Button>
      </div>
      <InvoiceDocument {inv} />
      {#if data.status === "paid"}
        <p class="text-muted-foreground text-center text-sm print:hidden">Paid in full. Thank you!</p>
      {:else if !data.payment_link && data.status !== "void"}
        <p class="text-muted-foreground text-center text-sm print:hidden">To pay, reply to the email this came with{data.footer ? " or see the note above" : ""}.</p>
      {/if}
    {/if}
  </div>
</main>
