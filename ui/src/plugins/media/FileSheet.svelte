<script>
  // A file's sheet, over the page (?file= on its address, so a link opens
  // it too): a preview (an image, a video or audio player; a PDF or anything
  // else as a card to open), its details saved in place (its name, which
  // renames the stored file, title, alt text for an image, caption and
  // credit), what it is and where it's kept, sharing, its folder, and
  // deleting it. changed() follows anything that changes the page behind.
  import * as Sheet from "$lib/components/ui/sheet/index.js";
  import * as InputGroup from "$lib/components/ui/input-group/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Textarea } from "$lib/components/ui/textarea/index.js";
  import { Switch } from "$lib/components/ui/switch/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import { Separator } from "$lib/components/ui/separator/index.js";
  import Download from "@lucide/svelte/icons/download";
  import ExternalLink from "@lucide/svelte/icons/external-link";
  import Lock from "@lucide/svelte/icons/lock";
  import Trash from "@lucide/svelte/icons/trash-2";
  import Field from "$lib/components/Field.svelte";
  import Select from "$lib/components/Select.svelte";
  import { get, patch, del } from "$lib/api.js";
  import { router, go, withQuery } from "$lib/router.svelte.js";
  import { session } from "$lib/session.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { confirm } from "$lib/confirm.svelte.js";
  import { date } from "$lib/format.js";
  import { md, fileURL, move } from "./media.svelte.js";

  let { changed = undefined } = $props();

  const id = $derived(router.query.get("file"));
  let file = $state(null), missing = $state(false);
  let form = $state({}), errors = $state({}), busy = $state(false), folder = $state("");

  function take(f) {
    file = f;
    form = { filename: f.basename, title: f.title || "", alt_text: f.alt_text || "", caption: f.caption || "", credit: f.credit || "" };
    folder = f.folder?.id ?? "";
  }
  $effect(() => {
    const want = id;
    file = null;
    missing = false;
    errors = {};
    if (!want) return;
    get(md(`/files/${want}`)).then((f) => { if (want === id) take(f); }).catch(() => { if (want === id) missing = true; });
  });

  const close = () => go(withQuery({ file: null }), undefined, { transition: false });

  async function save(e) {
    e.preventDefault();
    busy = true;
    errors = {};
    try {
      const r = await patch(md(`/files/${file.document_id}`), { asset: form });
      take(r);
      toast(r.summary);
      changed?.();
    } catch (err) { errors = err.errors || {}; if (!Object.keys(errors).length) toastError(err); }
    busy = false;
  }

  async function share(visible) {
    try {
      const r = await patch(`/documents/${file.document_id}`, { document: { client_visible: visible } });
      toast(r.summary);
      take(await get(md(`/files/${file.document_id}`)));
      changed?.();
    } catch (err) {
      toastError(err);
      file = { ...file };
    }
  }

  async function moveTo(e) {
    e.preventDefault();
    try {
      const r = await move(file.document_id, folder);
      take(r);
      toast(r.summary);
      changed?.();
    } catch (err) { toastError(err); }
  }

  async function remove() {
    const ok = await confirm({ title: `Delete ${file.filename}?`, destructive: true, confirmLabel: "Delete",
      message: `The file is removed for everyone, including the ${session.term("client").toLowerCase()}’s portal and the record it’s kept on.` });
    if (!ok) return;
    try {
      toast((await del(`/documents/${file.document_id}`)).summary);
      close();
      changed?.();
    } catch (err) { toastError(err); }
  }

  const options = $derived(file ? [{ value: "", label: "Top of the library" }, ...file.folder_options.map((o) => ({ value: o.id, label: o.path }))] : []);
  const client = () => session.term("client").toLowerCase();
</script>

<Sheet.Root open={!!id} onOpenChange={(o) => { if (!o) close(); }}>
  <Sheet.Content side="right" class="w-full gap-0 overflow-y-auto p-0 sm:max-w-lg">
    {#if missing}
      <Sheet.Header><Sheet.Title>That file isn’t here</Sheet.Title>
        <Sheet.Description>It may have been deleted, or moved to another {client()}.</Sheet.Description></Sheet.Header>
    {:else if !file}
      <Sheet.Header><Sheet.Title><Skeleton class="h-6 w-48" /></Sheet.Title><Sheet.Description class="sr-only">Loading the file</Sheet.Description></Sheet.Header>
      <div class="px-4"><Skeleton class="aspect-video" /></div>
    {:else}
      <Sheet.Header class="pe-12">
        <Sheet.Title class="break-words">{file.display_title}</Sheet.Title>
        <Sheet.Description>{file.size} · {file.content_type || "file"}</Sheet.Description>
      </Sheet.Header>

      <div class="flex flex-col gap-4 px-4 pb-6">
        <div class="bg-muted/60 flex items-center justify-center overflow-hidden rounded-xl border">
          {#if file.preview === "image"}
            <a href={fileURL(file, true)} target="_blank" rel="noopener" title="Open the file" class="block w-full">
              <img src={fileURL(file, true)} alt={file.alt_text || ""} class="max-h-72 w-full object-contain" />
            </a>
          {:else if file.preview === "video"}
            <!-- svelte-ignore a11y_media_has_caption -->
            <video src={fileURL(file, true)} controls preload="metadata" class="max-h-72 w-full"></video>
          {:else if file.preview === "audio"}
            <audio src={fileURL(file, true)} controls preload="metadata" class="w-full p-4"></audio>
          {:else}
            <a href={fileURL(file, true)} target="_blank" rel="noopener" class="flex w-full flex-col items-center gap-2 px-4 py-10 text-center">
              <span class="bg-background text-muted-foreground flex size-14 items-center justify-center rounded-lg border text-xs font-semibold uppercase">{file.extension.replace(".", "") || "file"}</span>
              <span class="text-muted-foreground text-sm">{file.preview === "pdf" ? "Open it to read it in a new tab." : "No preview for this kind of file: open or download it."}</span>
            </a>
          {/if}
        </div>
        <div class="flex flex-wrap gap-2">
          <Button variant="outline" size="sm" href={fileURL(file)} download={file.filename}><Download />Download</Button>
          <Button variant="ghost" size="sm" href={fileURL(file, true)} target="_blank" rel="noopener"><ExternalLink />Open</Button>
        </div>

        <form class="flex flex-col gap-3" onsubmit={save}>
          <Field label="File name" required error={errors.filename}>
            {#snippet children(fid)}
              <InputGroup.Root>
                <InputGroup.Input id={fid} bind:value={form.filename} required autocomplete="off" />
                {#if file.extension}<InputGroup.Addon align="inline-end">{file.extension}</InputGroup.Addon>{/if}
              </InputGroup.Root>
            {/snippet}
          </Field>
          <Field label="Title" help={`Shown instead of the file name, here and in the ${client()}’s portal.`} error={errors.title}>
            {#snippet children(fid)}<Input id={fid} bind:value={form.title} autocomplete="off" placeholder={file.basename} maxlength={200} />{/snippet}
          </Field>
          {#if file.preview === "image"}
            <Field label="Alt text" error={errors.alt_text}>
              {#snippet children(fid)}<Input id={fid} bind:value={form.alt_text} autocomplete="off" placeholder="What the image shows, for anyone who can’t see it" maxlength={500} />{/snippet}
            </Field>
          {/if}
          <Field label="Caption" error={errors.caption}>
            {#snippet children(fid)}<Textarea id={fid} bind:value={form.caption} rows={2} maxlength={2000} />{/snippet}
          </Field>
          <Field label="Credit" error={errors.credit}>
            {#snippet children(fid)}<Input id={fid} bind:value={form.credit} autocomplete="off" placeholder="Photo: …" maxlength={200} />{/snippet}
          </Field>
          <div><Button type="submit" size="sm" disabled={busy}>Save</Button></div>
        </form>

        <Separator />
        <dl class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-sm">
          <dt class="text-muted-foreground">Size</dt><dd class="tabular-nums">{file.size}</dd>
          {#if file.width}<dt class="text-muted-foreground">Dimensions</dt><dd class="tabular-nums">{file.width} × {file.height}</dd>{/if}
          <dt class="text-muted-foreground">Kept on</dt>
          <dd class="min-w-0 truncate"><a href={file.kept_on?.path} class="text-primary hover:underline">{file.origin || file.client.display_name}</a></dd>
          <dt class="text-muted-foreground">Added</dt>
          <dd>{[date(file.created_at.slice(0, 10)), (file.uploaded_by || file.uploaded_by_contact)?.name].filter(Boolean).join(" by ")}</dd>
          <dt class="text-muted-foreground">Folder</dt><dd>{file.folder ? file.folder.path : "Top of the library"}</dd>
        </dl>

        <Separator />
        <section class="flex flex-col gap-2" aria-labelledby="media-sheet-sharing">
          <h3 id="media-sheet-sharing" class="text-sm font-semibold">{session.term("client")} sees it</h3>
          {#if file.kept_from_client}
            <p class="text-muted-foreground flex items-start gap-2 text-sm"><Lock class="mt-0.5 size-4 shrink-0" />No: it’s in {file.folder.path}, which is kept from the {client()}.</p>
          {:else}
            <label class="flex items-center justify-between gap-3 text-sm">
              Shown in their portal
              <Switch checked={file.client_visible} onCheckedChange={share} />
            </label>
          {/if}
        </section>

        <Separator />
        <form class="flex flex-col gap-2" onsubmit={moveTo}>
          <h3 class="text-sm font-semibold"><label for="media-move">Move to</label></h3>
          <div class="flex gap-2">
            <Select id="media-move" bind:value={folder} {options} class="min-w-0 flex-1" />
            <Button type="submit" variant="outline" size="sm" class="h-9" disabled={String(folder ?? "") === String(file.folder?.id ?? "")}>Move</Button>
          </div>
        </form>

        {#if file.deletable}
          <Separator />
          <div><Button variant="ghost" size="sm" class="text-destructive" onclick={remove}><Trash />Delete the file</Button></div>
        {/if}
      </div>
    {/if}
  </Sheet.Content>
</Sheet.Root>
