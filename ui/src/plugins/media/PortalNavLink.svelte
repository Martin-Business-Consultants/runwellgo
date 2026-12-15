<script>
  // "Documents" in the portal's nav (the portal_nav slot): the client's
  // library, while the plugin is on (its portal route says so).
  import { router } from "$lib/router.svelte.js";
  import { cn } from "$lib/utils.js";
  import { pget } from "../../routes/portal/portal.svelte.js";

  let status = $state(cached);
  pget("/x/media/portal/status", { quiet: true }).then((s) => (status = cached = s)).catch(() => (status = cached = null));
  const active = $derived(router.path === "/portal/library");
</script>

<script module>
  let cached = null;
</script>

{#if status?.available}
  <a href="/portal/library" aria-current={active ? "page" : undefined}
    class={cn("hover:bg-muted rounded-md px-2 py-1.5", active ? "bg-muted font-medium" : "text-muted-foreground")}>{status.label}</a>
{/if}
