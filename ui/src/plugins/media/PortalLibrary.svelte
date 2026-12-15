<script>
  // The client's library in their portal: the files shared with them, in
  // the folders not kept from them, folder by folder (?folder=). An image
  // shows itself; a file's name downloads it.
  import * as Breadcrumb from "$lib/components/ui/breadcrumb/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Folder from "@lucide/svelte/icons/folder";
  import FileText from "@lucide/svelte/icons/file-text";
  import EmptyState from "$lib/components/EmptyState.svelte";
  import PortalLayout from "../../routes/portal/PortalLayout.svelte";
  import { portal, pget } from "../../routes/portal/portal.svelte.js";
  import { router, onQuery } from "$lib/router.svelte.js";
  import { date, plural } from "$lib/format.js";

  let data = $state(null), missing = $state(false);
  async function load() {
    if (!(await portal.require())) return;
    const folder = router.query.get("folder");
    try { data = await pget(`/x/media/portal/library${folder ? `?folder_id=${encodeURIComponent(folder)}` : ""}`, { quiet: true }); missing = false; }
    catch { missing = true; }
  }
  onQuery(load);
</script>

<PortalLayout title={data?.folder ? data.folder.name : "Documents"}>
  <p class="text-muted-foreground -mt-2 text-sm">Files we’ve shared with you, in their folders.</p>
  {#if missing}
    <EmptyState icon={FileText} title="There’s no library here."><a href="/portal">See your {portal.term("engagement", 2).toLowerCase()}</a></EmptyState>
  {:else if !data}
    <Skeleton class="h-24" /><Skeleton class="h-48" />
  {:else}
    {#if data.folder}
      <Breadcrumb.Root>
        <Breadcrumb.List>
          <Breadcrumb.Item><Breadcrumb.Link href="/portal/library">Documents</Breadcrumb.Link></Breadcrumb.Item>
          {#each data.breadcrumbs as c, i (c.id)}
            <Breadcrumb.Separator />
            <Breadcrumb.Item>
              {#if i < data.breadcrumbs.length - 1}<Breadcrumb.Link href={`/portal/library?folder=${c.id}`}>{c.name}</Breadcrumb.Link>
              {:else}<Breadcrumb.Page>{c.name}</Breadcrumb.Page>{/if}
            </Breadcrumb.Item>
          {/each}
        </Breadcrumb.List>
      </Breadcrumb.Root>
    {/if}
    {#if data.folders.length}
      <ul class="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4">
        {#each data.folders as f (f.id)}
          <li class="bg-card rounded-xl border">
            <a href={`/portal/library?folder=${f.id}`} class="hover:bg-muted/50 flex items-center gap-3 rounded-xl p-3">
              <span class="bg-muted text-muted-foreground flex size-10 shrink-0 items-center justify-center rounded-md"><Folder class="size-5" /></span>
              <span class="min-w-0">
                <span class="block truncate text-sm font-medium">{f.name}</span>
                <span class="text-muted-foreground block text-xs tabular-nums">{plural(f.files, "file")}</span>
              </span>
            </a>
          </li>
        {/each}
      </ul>
    {/if}
    {#if data.files.length}
      <ul class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
        {#each data.files as f (f.id)}
          <li class="bg-card flex flex-col overflow-hidden rounded-xl border">
            <a href={f.path} target="_blank" rel="noopener" class="block" aria-label={`Open ${f.title}`}>
              {#if f.image}
                <img src={f.path} alt={f.alt_text || ""} loading="lazy" class="aspect-[4/3] w-full object-cover" />
              {:else}
                <span class="bg-muted text-muted-foreground flex aspect-[4/3] w-full items-center justify-center text-xs font-semibold uppercase">{f.extension || "file"}</span>
              {/if}
            </a>
            <div class="flex flex-col gap-1 p-3">
              <a href={f.path} download={f.filename} class="text-primary truncate text-sm font-medium hover:underline" title={`Download ${f.filename}`}>{f.title}</a>
              {#if f.caption}<p class="text-sm whitespace-pre-line">{f.caption}</p>{/if}
              <p class="text-muted-foreground text-xs">{[f.size, date(f.created_at.slice(0, 10)), f.credit].filter(Boolean).join(" · ")}</p>
            </div>
          </li>
        {/each}
      </ul>
    {:else if !data.folders.length}
      <EmptyState icon={FileText} title={data.folder ? `Nothing shared in ${data.folder.name} yet.` : "Nothing shared with you yet."}
        description="Files we share with you show here." />
    {/if}
  {/if}
</PortalLayout>
