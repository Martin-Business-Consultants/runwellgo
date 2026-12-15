<script>
  // A client's or engagement's Proposals tab: its documents, and New, which
  // starts one for it from a template.
  import { Button } from "$lib/components/ui/button/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import FilePenLine from "@lucide/svelte/icons/file-pen-line";
  import Plus from "@lucide/svelte/icons/plus";
  import EmptyState from "$lib/components/EmptyState.svelte";
  import AgreementList from "./AgreementList.svelte";
  import NewAgreement from "./NewAgreement.svelte";
  import { get } from "$lib/api.js";
  import { session } from "$lib/session.svelte.js";
  import { toastError } from "$lib/toast.svelte.js";
  import { ag } from "./agr.js";

  let { record } = $props();
  let list = $state(null), creating = $state(false);
  // An engagement has a ref; a client doesn't.
  const work = $derived(record.ref || "");
  const clientId = $derived(work ? record.client?.id : record.id);

  $effect(() => {
    get(ag("/documents", work ? { work } : { client_id: record.id })).then((r) => (list = r.agreements)).catch(toastError);
  });
</script>

{#if !list}
  <Skeleton class="h-32" />
{:else}
  {#if list.length}
    <div class="mb-3 flex justify-end"><Button size="sm" variant="outline" onclick={() => (creating = true)}><Plus />New</Button></div>
    <AgreementList agreements={list} showClient={false} />
  {:else}
    <EmptyState variant="inline" icon={FilePenLine} title="No proposals or contracts yet."
      description={work ? `Start one from a template. Once signed, it approves this ${session.term("engagement").toLowerCase()} at its price.` : "Start one from a template, for them or one of their pieces of work."}>
      {#snippet actions()}<Button size="sm" onclick={() => (creating = true)}><Plus />New</Button>{/snippet}
    </EmptyState>
  {/if}
{/if}

<NewAgreement bind:open={creating} {clientId} workRef={work} />
