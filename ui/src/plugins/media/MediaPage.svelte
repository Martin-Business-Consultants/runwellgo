<script>
  // Media: every file in every active library (/media), or one client's
  // library folder by folder (/media/clients/:id?folder=), beside the
  // sidebar of libraries and folders. A search (q) and a pill per kind of
  // file narrow the files; in a library a search looks through all of it.
  // Files show as a list or as tiles, each person's choice, remembered. A
  // file opens in its sheet (?file=); dragged onto a folder, it moves there.
  // In a library, files dropped on the box are added to the folder on
  // screen, internal.
  import * as Breadcrumb from "$lib/components/ui/breadcrumb/index.js";
  import * as Dialog from "$lib/components/ui/dialog/index.js";
  import { Badge } from "$lib/components/ui/badge/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Progress } from "$lib/components/ui/progress/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Folder from "@lucide/svelte/icons/folder";
  import FolderLock from "@lucide/svelte/icons/folder-lock";
  import Images from "@lucide/svelte/icons/images";
  import Lock from "@lucide/svelte/icons/lock";
  import LockOpen from "@lucide/svelte/icons/lock-open";
  import Pencil from "@lucide/svelte/icons/pencil";
  import Trash from "@lucide/svelte/icons/trash-2";
  import Upload from "@lucide/svelte/icons/upload";
  import IndexToolbar from "$lib/components/IndexToolbar.svelte";
  import EmptyState from "$lib/components/EmptyState.svelte";
  import Field from "$lib/components/Field.svelte";
  import Select from "$lib/components/Select.svelte";
  import { get, post, patch, del } from "$lib/api.js";
  import { page } from "$lib/page.svelte.js";
  import { session } from "$lib/session.svelte.js";
  import { router, onQuery, go, withQuery } from "$lib/router.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { confirm } from "$lib/confirm.svelte.js";
  import { plural } from "$lib/format.js";
  import { cn } from "$lib/utils.js";
  import MediaNav from "./MediaNav.svelte";
  import FileSheet from "./FileSheet.svelte";
  import { md, kinds, toPlugin, fromPlugin, shelf, loadShelf, dragFile, dragged, carriesFile, move, upload, fileURL } from "./media.svelte.js";

  let { params = {} } = $props();
  // svelte-ignore state_referenced_locally
  const clientId = params.id ? Number(params.id) : null;
  const folderId = $derived(Number(router.query.get("folder")) || null);
  const q = $derived(router.query.get("q") || "");
  const kind = $derived(router.query.get("kind") || "");

  let data = $state(null), failed = $state(false);
  const term = (k, n = 1) => session.term(k, n);
  page.set("Media");

  // What the page reads: the folder, search, kind and view (opening a
  // file's sheet changes none of them, so it reads nothing again).
  let lastKey = null;
  async function load(force = false) {
    const query = { folder_id: clientId ? folderId : null, q: q || null, kind: kind || null, view: toPlugin(router.query.get("view")) };
    const key = JSON.stringify(query);
    if (!force && key === lastKey) return;
    lastKey = key;
    try {
      const r = await get(md(clientId ? `/libraries/${clientId}` : "/libraries", query));
      data = r;
      failed = false;
      if (clientId) {
        const crumbs = [{ label: "Media", href: "/media" }];
        if (r.folder) crumbs.push({ label: r.client.display_name, href: `/media/clients/${clientId}` });
        page.set(r.folder ? r.folder.name : r.client.display_name, crumbs, `Client:${clientId}`);
      }
    } catch (e) { failed = true; toastError(e); }
  }
  onQuery(() => load());
  const refresh = () => { load(true); loadShelf(); };
  loadShelf();

  const view = $derived(router.query.get("view") || (data ? fromPlugin(data.view) : "table"));
  const list = $derived(view !== "cards");
  const tabs = $derived(data ? { param: "kind", current: kind, options: [
    { value: "", label: "All", count: data.kind_counts[""] },
    ...kinds.filter(([k]) => k === kind || data.kind_counts[k] > 0).map(([k, label]) => ({ value: k, label, count: data.kind_counts[k] })),
  ] } : null);
  const placeholder = $derived(clientId ? `Search ${data?.client.display_name || "this library"}’s files` : `Search every ${term("client").toLowerCase()}’s files`);

  // A file's sheet opens over the page at once (no view transition).
  function openFile(e, f) {
    if (e.metaKey || e.ctrlKey || e.shiftKey) return;
    e.preventDefault();
    go(withQuery({ file: f.document_id }), undefined, { transition: false });
  }

  // ---- dragging a file onto a folder tile -----------------------------------
  let over = $state(null);
  async function dropOn(e, folder) {
    over = null;
    const d = dragged(e);
    if (!d) return;
    e.preventDefault();
    if (d.client !== clientId) return;
    try { toast((await move(d.id, folder.id)).summary); refresh(); } catch (err) { toastError(err); }
  }

  // ---- uploads (a library) ---------------------------------------------------
  let uploads = $state([]), dragging = $state(false), input = $state();
  async function add(files) {
    files = [...(files || [])];
    if (!files.length) return;
    uploads = files.map((f) => ({ name: f.name, progress: 0, error: "" }));
    let ok = 0;
    await Promise.all(files.map(async (f, i) => {
      try { await upload(f, clientId, folderId, (p) => (uploads[i].progress = p)); ok++; uploads[i].progress = 100; }
      catch (e) { uploads[i].error = e.message; toastError(new Error(`${f.name}: ${e.message}`)); }
    }));
    if (ok) toast(`${plural(ok, "file")} added${data?.folder ? ` to ${data.folder.name}` : ""}.`);
    uploads = [];
    if (input) input.value = "";
    refresh();
  }
  function dropFiles(e) {
    dragging = false;
    if (!e.dataTransfer?.files?.length) return;
    e.preventDefault();
    add(e.dataTransfer.files);
  }

  // ---- the open folder ---------------------------------------------------------
  async function lock() {
    try { toast((await post(md(`/folders/${data.folder.id}/lock`))).summary); refresh(); } catch (e) { toastError(e); }
  }
  async function unlock() {
    const ok = await confirm({ title: `Open ${data.folder.name} to the ${term("client").toLowerCase()}?`, confirmLabel: "Open it to them",
      message: "Files shared before it was locked are shown in their portal again." });
    if (!ok) return;
    try { toast((await del(md(`/folders/${data.folder.id}/lock`))).summary); refresh(); } catch (e) { toastError(e); }
  }
  async function removeFolder() {
    if (!(await confirm({ title: `Delete ${data.folder.name}?`, message: "The folder is empty, so nothing else goes with it.", confirmLabel: "Delete", destructive: true }))) return;
    try {
      const r = await del(md(`/folders/${data.folder.id}`));
      toast(r.summary);
      await loadShelf();
      go(`/media/clients/${clientId}`, { folder: r.parent_id });
    } catch (e) { toastError(e); }
  }

  let editing = $state(false), editName = $state(""), editParent = $state(""), editErrors = $state({});
  function startEdit() {
    editName = data.folder.name;
    editParent = data.folder.parent_id ?? "";
    editErrors = {};
    editing = true;
  }
  async function saveEdit(e) {
    e.preventDefault();
    try {
      toast((await patch(md(`/folders/${data.folder.id}`), { folder: { name: editName, parent_id: editParent || null } })).summary);
      editing = false;
      refresh();
    } catch (err) { editErrors = err.errors || {}; if (!Object.keys(editErrors).length) toastError(err); }
  }
  const parents = $derived(data?.folder ? [{ value: "", label: "Top of the library" },
    ...data.folder_options.filter((o) => !data.folder.subtree_ids.includes(o.id)).map((o) => ({ value: o.id, label: o.path }))] : []);
</script>

{#snippet fileBadges(f)}
  {#if f.kept_from_client}
    <Badge variant="outline" class="bg-background" title="In a folder kept from the {term('client').toLowerCase()}"><Lock />Kept</Badge>
  {:else if f.client_visible}
    <Badge variant="secondary" title="The {term('client').toLowerCase()} sees it in their portal">Shared</Badge>
  {/if}
  {#if f.no_alt}<Badge variant="outline" class="bg-background" title="No alt text yet: open it to add some">No alt</Badge>{/if}
{/snippet}

{#snippet thumb(f, klass)}
  {#if f.preview === "image"}
    <img src={fileURL(f, true)} alt={f.alt_text || ""} loading="lazy" draggable="false" class={cn("object-cover", klass)} />
  {:else}
    <span class={cn("bg-muted text-muted-foreground flex items-center justify-center text-[10px] font-semibold uppercase", klass)}>{f.extension || "file"}</span>
  {/if}
{/snippet}

{#snippet files(rows)}
  {#if list}
    <ul class="bg-card divide-y rounded-xl border">
      {#each rows as f (f.document_id)}
        <li class="flex items-center gap-3 px-3 py-2" draggable="true" ondragstart={(e) => dragFile(e, f, f.client.id)}>
          <a href={withQuery({ file: f.document_id })} onclick={(e) => openFile(e, f)} data-nav-open class="flex min-w-0 flex-1 items-center gap-3 rounded-md" draggable="false" aria-label={`Open ${f.display_title}`}>
            {@render thumb(f, "size-10 shrink-0 rounded-md")}
            <span class="min-w-0 flex-1">
              <span class="block truncate text-sm font-medium" title={f.filename}>{f.display_title}</span>
              <span class="text-muted-foreground block truncate text-xs">{[f.size, f.place, f.origin].filter(Boolean).join(" · ")}</span>
            </span>
          </a>
          <span class="flex shrink-0 flex-wrap justify-end gap-1">{@render fileBadges(f)}</span>
        </li>
      {/each}
    </ul>
  {:else}
    <ul class="grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-4">
      {#each rows as f (f.document_id)}
        <li class="bg-card relative flex flex-col overflow-hidden rounded-xl border" draggable="true" ondragstart={(e) => dragFile(e, f, f.client.id)}>
          <a href={withQuery({ file: f.document_id })} onclick={(e) => openFile(e, f)} data-nav-open class="flex flex-col" draggable="false" aria-label={`Open ${f.display_title}`}>
            {@render thumb(f, "aspect-[4/3] w-full text-xs")}
            <span class="flex flex-col gap-0.5 p-2.5">
              <span class="truncate text-sm font-medium" title={f.filename}>{f.display_title}</span>
              <span class="text-muted-foreground truncate text-xs">{[f.size, f.place, f.origin].filter(Boolean).join(" · ")}</span>
            </span>
          </a>
          <span class="absolute end-2 top-2 flex gap-1">{@render fileBadges(f)}</span>
        </li>
      {/each}
    </ul>
  {/if}
{/snippet}

<div class="flex flex-col gap-6 lg:flex-row lg:gap-8">
  <MediaNav {clientId} {folderId} moved={() => load(true)} />

  <div class="flex min-w-0 flex-1 flex-col gap-4">
    {#if clientId && data}
      <div class="flex flex-wrap items-center gap-x-4 gap-y-2">
        <Breadcrumb.Root>
          <Breadcrumb.List>
            <Breadcrumb.Item>
              {#if data.folder}<Breadcrumb.Link href={`/media/clients/${clientId}`}>{data.client.display_name}</Breadcrumb.Link>
              {:else}<Breadcrumb.Page class="text-lg font-semibold">{data.client.display_name}</Breadcrumb.Page>{/if}
            </Breadcrumb.Item>
            {#each data.breadcrumbs as c, i (c.id)}
              <Breadcrumb.Separator />
              <Breadcrumb.Item>
                {#if i < data.breadcrumbs.length - 1}<Breadcrumb.Link href={`/media/clients/${clientId}?folder=${c.id}`}>{c.name}</Breadcrumb.Link>
                {:else}<Breadcrumb.Page class="text-lg font-semibold">{c.name}</Breadcrumb.Page>{/if}
              </Breadcrumb.Item>
            {/each}
          </Breadcrumb.List>
        </Breadcrumb.Root>
        {#if data.folder}
          <div class="ms-auto flex flex-wrap items-center gap-2">
            {#if data.folder.kept_from_client}
              <Badge variant="outline"><Lock />Kept from {data.client.display_name}</Badge>
              <Button variant="outline" size="sm" onclick={unlock} title="Files shared before it was locked are shared again"><LockOpen />Open to the {term("client").toLowerCase()}</Button>
            {:else if data.folder.locked}
              <Badge variant="outline"><Lock />Kept from {data.client.display_name} by a folder above</Badge>
            {:else}
              <Button variant="outline" size="sm" onclick={lock} title="Nothing in it reaches the {term('client').toLowerCase()}’s portal"><Lock />Keep from the {term("client").toLowerCase()}</Button>
            {/if}
            <Button variant="ghost" size="sm" onclick={startEdit}><Pencil />Rename or move</Button>
            {#if data.folder.empty}<Button variant="ghost" size="sm" class="text-destructive" onclick={removeFolder}><Trash />Delete</Button>{/if}
          </div>
        {/if}
      </div>
    {/if}

    <IndexToolbar {tabs} view={data ? view : undefined} views={["table", "cards"]} search={placeholder} />

    {#if clientId && data}
      <label
        class={cn("hover:bg-muted/50 flex w-full cursor-pointer flex-col items-center gap-1 rounded-xl border border-dashed px-4 py-5 text-center text-sm transition-colors", dragging && "border-primary bg-muted/50")}
        ondragover={(e) => { if (e.dataTransfer?.types?.includes("Files") && !carriesFile(e)) { e.preventDefault(); dragging = true; } }}
        ondragleave={() => (dragging = false)} ondrop={dropFiles}>
        <Upload class="text-muted-foreground size-5" />
        <span class="font-medium">Drop files here, or click to choose</span>
        <span class="text-muted-foreground text-xs">They go {data.folder ? `in ${data.folder.name}` : "at the top of the library"}, on {data.client.display_name}, internal: only your team sees them.</span>
        <input bind:this={input} type="file" multiple class="sr-only" onchange={(e) => add(e.currentTarget.files)} />
      </label>
      {#if uploads.length}
        <ul class="flex flex-col gap-2">
          {#each uploads as u, i (i)}
            <li class="flex flex-col gap-1 text-sm">
              <span class="flex justify-between gap-2"><span class="truncate">{u.name}</span><span class="text-muted-foreground tabular-nums">{u.error ? "Failed" : `${u.progress}%`}</span></span>
              <Progress value={u.progress} max={100} />
            </li>
          {/each}
        </ul>
      {/if}
    {/if}

    {#if failed && !data}
      <EmptyState icon={Images} title="This library couldn’t be read." description="It may belong to a deleted record. Go back to every file and try again.">
        {#snippet actions()}<Button variant="outline" size="sm" href="/media">All files</Button>{/snippet}
      </EmptyState>
    {:else if !data}
      <Skeleton class="h-10" /><Skeleton class="h-64" />
    {:else if clientId}
      {#if q}
        <p class="text-muted-foreground text-sm">Searching all of {data.client.display_name}’s library. <a href={withQuery({ q: null })} class="text-primary hover:underline">Clear</a></p>
      {/if}
      {#if data.folders.length && !kind}
        <ul class={list ? "bg-card divide-y rounded-xl border" : "grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-4"}>
          {#each data.folders as f (f.id)}
            <li class={cn(!list && "bg-card rounded-xl border", over === f.id && "ring-primary ring-2")}
              ondragover={(e) => { if (carriesFile(e)) { e.preventDefault(); over = f.id; } }} ondragleave={() => (over = null)} ondrop={(e) => dropOn(e, f)}>
              <a href={`/media/clients/${clientId}?folder=${f.id}`} class={cn("flex min-w-0 items-center gap-3", list ? "px-3 py-2" : "p-3")}>
                <span class="bg-muted text-muted-foreground flex size-10 shrink-0 items-center justify-center rounded-md">
                  {#if f.kept_from_client}<FolderLock class="size-5" />{:else}<Folder class="size-5" />{/if}
                </span>
                <span class="min-w-0 flex-1">
                  <span class="block truncate text-sm font-medium">{f.name}</span>
                  <span class="text-muted-foreground block truncate text-xs">{[f.summary, f.kept_from_client && `kept from the ${term("client").toLowerCase()}`, q && f.path].filter(Boolean).join(" · ")}</span>
                </span>
              </a>
            </li>
          {/each}
        </ul>
      {/if}
      {#if data.files.length}
        {@render files(data.files)}
      {:else if q || kind}
        <EmptyState icon={Images} title="No files match." description="Try another search or kind.">
          {#snippet actions()}<Button variant="outline" size="sm" href={`/media/clients/${clientId}${folderId ? `?folder=${folderId}` : ""}`}>Show everything</Button>{/snippet}
        </EmptyState>
      {:else if !data.folders.length}
        <EmptyState icon={Images} title={data.folder ? `Nothing in ${data.folder.name} yet.` : "No files yet."}
          description={data.folder ? "Drop files above to add them here." : `Drop some above, or add them on a ${term("engagement").toLowerCase()} or ${term("work").toLowerCase()}: every file kept for ${data.client.display_name} shows here.`} />
      {/if}
    {:else}
      <section class="flex flex-col gap-3" aria-labelledby="media-files">
        <h2 id="media-files" class="text-base font-semibold">{q || kind ? `${plural(data.total, "file")} found` : "All files"}</h2>
        {#if data.files.length}
          {@render files(data.files)}
          {#if data.total > data.limit}
            <p class="text-muted-foreground text-sm">The newest {data.limit} of {data.total}: search, pick a kind or open a library to see the rest.</p>
          {/if}
        {:else if q || kind}
          <EmptyState icon={Images} title="No files match." description="Try another search or kind.">
            {#snippet actions()}<Button variant="outline" size="sm" href="/media">Show everything</Button>{/snippet}
          </EmptyState>
        {:else if !data.active_clients}
          <EmptyState icon={Images} title={`No active ${term("client", 2).toLowerCase()} yet.`} description={`Each ${term("client").toLowerCase()}’s files gather here, in a library of their own.`} />
        {:else}
          <EmptyState icon={Images} title="No files yet."
            description={`Open a library to add some, or add them on a ${term("engagement").toLowerCase()} or ${term("work").toLowerCase()}: every file kept for a ${term("client").toLowerCase()} shows here.`} />
        {/if}
      </section>
    {/if}
  </div>
</div>

<FileSheet changed={refresh} />

<Dialog.Root bind:open={editing}>
  <Dialog.Content class="sm:max-w-md">
    <Dialog.Header>
      <Dialog.Title>Rename or move {data?.folder?.name}</Dialog.Title>
      <Dialog.Description>Everything in it goes with it.</Dialog.Description>
    </Dialog.Header>
    <form class="flex flex-col gap-4" onsubmit={saveEdit}>
      <Field label="Name" required error={editErrors.name}>
        {#snippet children(fid)}<Input id={fid} bind:value={editName} required maxlength={80} autocomplete="off" />{/snippet}
      </Field>
      <Field label="Inside" error={editErrors.parent_id}>
        {#snippet children(fid)}<Select id={fid} bind:value={editParent} options={parents} />{/snippet}
      </Field>
      <Dialog.Footer>
        <Button type="button" variant="ghost" onclick={() => (editing = false)}>Cancel</Button>
        <Button type="submit">Save</Button>
      </Dialog.Footer>
    </form>
  </Dialog.Content>
</Dialog.Root>
