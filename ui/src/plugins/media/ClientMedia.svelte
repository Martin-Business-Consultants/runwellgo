<script>
  // A client's Media tab: its library's folders at the top, how many files
  // each holds, and the way into the full library.
  import { Button } from "$lib/components/ui/button/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Folder from "@lucide/svelte/icons/folder";
  import FolderLock from "@lucide/svelte/icons/folder-lock";
  import Images from "@lucide/svelte/icons/images";
  import Frame from "$lib/components/Frame.svelte";
  import EmptyState from "$lib/components/EmptyState.svelte";
  import { get } from "$lib/api.js";
  import { session } from "$lib/session.svelte.js";
  import { toastError } from "$lib/toast.svelte.js";
  import { plural } from "$lib/format.js";
  import { md } from "./media.svelte.js";

  let { record } = $props();
  let data = $state(null);
  $effect(() => { get(md(`/libraries/${record.id}`)).then((r) => (data = r)).catch(toastError); });
</script>

{#if !data}
  <Skeleton class="h-40" />
{:else}
  <Frame title="Media" description={`${plural(data.total, "file")} in ${plural(data.folder_count, "folder")}, wherever they’re kept.`} flush>
    {#snippet actions()}<Button variant="outline" size="sm" href={`/media/clients/${record.id}`}>Open the library</Button>{/snippet}
    {#if data.folders.length}
      <ul class="divide-y">
        {#each data.folders as f (f.id)}
          <li>
            <a href={`/media/clients/${record.id}?folder=${f.id}`} class="hover:bg-muted/50 flex items-center gap-3 px-4 py-2.5">
              <span class="bg-muted text-muted-foreground flex size-9 shrink-0 items-center justify-center rounded-md">
                {#if f.kept_from_client}<FolderLock class="size-4" />{:else}<Folder class="size-4" />{/if}
              </span>
              <span class="min-w-0 flex-1">
                <span class="block truncate text-sm font-medium">{f.name}</span>
                <span class="text-muted-foreground block truncate text-xs">{f.kept_from_client ? `${f.summary} · kept from them` : f.summary}</span>
              </span>
            </a>
          </li>
        {/each}
      </ul>
    {:else}
      <EmptyState variant="inline" icon={Images} title="No folders yet." class="m-4"
        description={`Open the library to make some. Every file kept for this ${session.term("client").toLowerCase()} is in it already.`} />
    {/if}
  </Frame>
{/if}
