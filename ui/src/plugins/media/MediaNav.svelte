<script>
  // The sidebar on every Media page: All files, then each active library as
  // a drop-down, its folders nested inside as drop-downs of their own, each
  // with how many files it holds; the library and folder on screen start
  // open and marked. Each is a drop target for its own library's files: one
  // dragged onto it moves there. New folder adds one inside the folder on
  // screen (or the library's top).
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import ChevronRight from "@lucide/svelte/icons/chevron-right";
  import Folder from "@lucide/svelte/icons/folder";
  import FolderLock from "@lucide/svelte/icons/folder-lock";
  import House from "@lucide/svelte/icons/house";
  import LayoutGrid from "@lucide/svelte/icons/layout-grid";
  import Library from "@lucide/svelte/icons/library-big";
  import Plus from "@lucide/svelte/icons/plus";
  import { SvelteSet } from "svelte/reactivity";
  import { post } from "$lib/api.js";
  import { go } from "$lib/router.svelte.js";
  import { session } from "$lib/session.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { cn } from "$lib/utils.js";
  import { md, shelf, loadShelf, dragged, carriesFile, move } from "./media.svelte.js";

  // clientId and folderId: what's on screen; moved() follows a file dropped
  // onto a folder here.
  let { clientId = null, folderId = null, moved = undefined } = $props();

  // Open: the library on screen and the folders down to the one on screen.
  const open = new SvelteSet();
  $effect(() => {
    if (!shelf.libraries || !clientId) return;
    open.add(`c${clientId}`);
    const lib = shelf.libraries.find((l) => l.id === clientId);
    let f = lib?.folders.find((x) => x.id === folderId);
    for (let n = 0; f && n < 50; n++) {
      open.add(`f${f.id}`);
      f = lib.folders.find((x) => x.id === f.parent_id);
    }
  });
  const toggle = (k) => (open.has(k) ? open.delete(k) : open.add(k));
  const childrenOf = (lib, parentId) => lib.folders.filter((f) => (f.parent_id || null) === parentId);

  // A file dragged over one of its own library's places: highlight it, and
  // move the file there when it's dropped.
  let over = $state("");
  function dragover(e, k) {
    if (!carriesFile(e)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "move";
    over = k;
  }
  async function drop(e, lib, folder) {
    over = "";
    const d = dragged(e);
    if (!d) return;
    e.preventDefault();
    if (d.client !== lib.id) return toastError(new Error(`That file is in another library: it can only move within ${lib.name}’s.`));
    try { toast((await move(d.id, folder?.id)).summary); await loadShelf(); moved?.(); } catch (err) { toastError(err); }
  }

  let adding = $state(false), name = $state(""), error = $state(""), busy = $state(false);
  async function addFolder(e) {
    e.preventDefault();
    busy = true;
    error = "";
    try {
      const r = await post(md("/folders"), { client_id: clientId, folder: { name, parent_id: folderId } });
      toast(r.summary);
      adding = false;
      name = "";
      await loadShelf();
      go(`/media/clients/${clientId}`, { folder: r.folder.id });
    } catch (err) { error = err.errors?.name?.[0] ? `Name ${err.errors.name[0]}` : err.message; }
    busy = false;
  }
  const here = $derived(shelf.libraries?.find((l) => l.id === clientId));
  const inside = $derived(here?.folders.find((f) => f.id === folderId));
</script>

{#snippet count(n)}<span class="text-muted-foreground ms-auto ps-2 text-xs tabular-nums">{n}</span>{/snippet}

{#snippet tree(lib, parentId, depth)}
  <ul class="flex flex-col">
    {#each childrenOf(lib, parentId) as f (f.id)}
      {@const kids = childrenOf(lib, f.id).length > 0}
      {@const k = `f${f.id}`}
      <li>
        <div class="flex items-center" style="padding-inline-start: {depth * 12}px">
          {#if kids}
            <button type="button" class="hover:bg-muted text-muted-foreground flex size-6 shrink-0 items-center justify-center rounded-md" aria-expanded={open.has(k)}
              aria-label={`${open.has(k) ? "Close" : "Open"} ${f.name}`} onclick={() => toggle(k)}>
              <ChevronRight class={cn("size-3.5 transition-transform motion-reduce:transition-none", open.has(k) && "rotate-90")} />
            </button>
          {:else}<span class="size-6 shrink-0"></span>{/if}
          <a href={`/media/clients/${lib.id}?folder=${f.id}`} aria-current={f.id === folderId ? "page" : undefined}
            class={cn("hover:bg-muted flex min-w-0 flex-1 items-center gap-2 rounded-md px-2 py-1 text-sm", f.id === folderId ? "bg-muted font-medium" : "text-muted-foreground", over === k && "ring-primary bg-muted ring-2")}
            ondragover={(e) => dragover(e, k)} ondragleave={() => (over = "")} ondrop={(e) => drop(e, lib, f)}>
            {#if f.kept_from_client}<FolderLock class="size-4 shrink-0" aria-label="Kept from the client" />{:else}<Folder class="size-4 shrink-0" />{/if}
            <span class="truncate">{f.name}</span>{@render count(f.files)}
          </a>
        </div>
        {#if kids && open.has(k)}{@render tree(lib, f.id, depth + 1)}{/if}
      </li>
    {/each}
  </ul>
{/snippet}

<nav class="flex shrink-0 flex-col gap-1 lg:sticky lg:top-4 lg:max-h-[calc(100svh-6rem)] lg:w-60 lg:self-start lg:overflow-y-auto lg:pe-1 max-lg:max-h-72 max-lg:overflow-y-auto max-lg:rounded-xl max-lg:border max-lg:p-2" aria-label="Media">
  <a href="/media" aria-current={clientId ? undefined : "page"}
    class={cn("hover:bg-muted flex items-center gap-2 rounded-md px-2 py-1.5 text-sm", clientId ? "text-muted-foreground" : "bg-muted font-medium")}>
    <LayoutGrid class="size-4" />All files
  </a>
  <h2 class="text-muted-foreground px-2 pt-3 pb-1 text-xs font-semibold">Libraries</h2>
  {#if !shelf.libraries}
    <Skeleton class="h-6" /><Skeleton class="h-6" /><Skeleton class="h-6" />
  {:else if !shelf.libraries.length}
    <p class="text-muted-foreground px-2 text-sm">No active {session.term("client", 2).toLowerCase()} yet.</p>
  {:else}
    <ul class="flex flex-col">
      {#each shelf.libraries as lib (lib.id)}
        {@const k = `c${lib.id}`}
        <li>
          <div class="flex items-center">
            {#if lib.folders.length}
              <button type="button" class="hover:bg-muted text-muted-foreground flex size-6 shrink-0 items-center justify-center rounded-md" aria-expanded={open.has(k)}
                aria-label={`${open.has(k) ? "Close" : "Open"} ${lib.name}`} onclick={() => toggle(k)}>
                <ChevronRight class={cn("size-3.5 transition-transform motion-reduce:transition-none", open.has(k) && "rotate-90")} />
              </button>
            {:else}<span class="size-6 shrink-0"></span>{/if}
            <a href={`/media/clients/${lib.id}`} aria-current={lib.id === clientId && !folderId ? "page" : undefined}
              class={cn("hover:bg-muted flex min-w-0 flex-1 items-center gap-2 rounded-md px-2 py-1 text-sm", lib.id === clientId && !folderId ? "bg-muted font-medium" : lib.id === clientId ? "text-foreground" : "text-muted-foreground", over === k && "ring-primary bg-muted ring-2")}
              ondragover={(e) => dragover(e, k)} ondragleave={() => (over = "")} ondrop={(e) => drop(e, lib, null)}>
              {#if lib.internal}<House class="size-4 shrink-0" />{:else}<Library class="size-4 shrink-0" />{/if}
              <span class="truncate">{lib.name}</span>{@render count(lib.files)}
            </a>
          </div>
          {#if open.has(k) && lib.folders.length}<div class="ps-3">{@render tree(lib, null, 0)}</div>{/if}
          {#if lib.id === clientId}
            <div class="ps-6 pt-1">
              {#if adding}
                <form class="flex flex-col gap-1.5 px-2 py-1" onsubmit={addFolder}>
                  <Input bind:value={name} placeholder="Folder name" aria-label="Folder name" maxlength={80} autocomplete="off" required class="h-8"
                    aria-invalid={error ? true : undefined} onkeydown={(e) => { if (e.key === "Escape") { e.stopPropagation(); adding = false; } }} />
                  <p class={cn("text-xs", error ? "text-destructive" : "text-muted-foreground")}>{error || `Inside ${inside ? inside.name : "the top of the library"}.`}</p>
                  <div class="flex gap-2">
                    <Button type="submit" size="sm" disabled={busy}>Add folder</Button>
                    <Button type="button" size="sm" variant="ghost" onclick={() => (adding = false)}>Cancel</Button>
                  </div>
                </form>
              {:else}
                <button type="button" class="hover:bg-muted text-muted-foreground flex w-full items-center gap-2 rounded-md px-2 py-1 text-sm" onclick={() => (adding = true)}>
                  <Plus class="size-4" />New folder
                </button>
              {/if}
            </div>
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
</nav>
