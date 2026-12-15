<script>
  // Every proposal and contract (/agreements), newest first, narrowed by
  // state and kind. New starts one from a template; Templates and Looks are
  // where the standard ones are kept (copy one you like, change the copy).
  import { Button } from "$lib/components/ui/button/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import FilePenLine from "@lucide/svelte/icons/file-pen-line";
  import Plus from "@lucide/svelte/icons/plus";
  import IndexToolbar from "$lib/components/IndexToolbar.svelte";
  import EmptyState from "$lib/components/EmptyState.svelte";
  import AgreementList from "./AgreementList.svelte";
  import NewAgreement from "./NewAgreement.svelte";
  import { get } from "$lib/api.js";
  import { page } from "$lib/page.svelte.js";
  import { session } from "$lib/session.svelte.js";
  import { router, onQuery } from "$lib/router.svelte.js";
  import { toastError } from "$lib/toast.svelte.js";
  import { ag } from "./agr.js";

  page.set("Proposals and contracts");
  let data = $state(null), creating = $state(false);
  const state = $derived(router.query.get("state") || "");
  const kind = $derived(router.query.get("kind") || "");

  async function load() {
    try { data = await get(ag("/documents", { state: router.query.get("state"), kind: router.query.get("kind") })); } catch (e) { toastError(e); }
  }
  onQuery(load);

  const filters = $derived(data ? [
    { param: "state", current: state, title: "State", options: [{ value: "", label: "Any state" }, ...data.states.map((s) => ({ ...s, count: data.counts[s.value] || 0 }))] },
    { param: "kind", current: kind, title: "Kind", options: [{ value: "", label: "Any kind" }, ...data.kinds] },
  ] : []);
</script>

<IndexToolbar {filters}>
  {#if data?.can_manage_templates}<Button variant="ghost" size="sm" href="/settings/agreements">Templates and looks</Button>{/if}
  <Button size="sm" onclick={() => (creating = true)} data-nav-new><Plus />New</Button>
</IndexToolbar>

{#if !data}
  <Skeleton class="h-48" />
{:else if !data.agreements.length}
  <EmptyState icon={FilePenLine} title={state || kind ? "None here." : "No proposals or contracts yet."}
    description={`Start one from a template, here or on a ${session.term("client").toLowerCase()} or ${session.term("engagement").toLowerCase()}. An agent can write one from your call notes too.`}>
    {#snippet actions()}<Button onclick={() => (creating = true)}><Plus />New</Button>{/snippet}
  </EmptyState>
{:else}
  <AgreementList agreements={data.agreements} />
{/if}

<NewAgreement bind:open={creating} />
