<script>
  // Settings › Proposals: the templates documents start from and the looks
  // they're drawn in. The way to make your own is to copy one you like and
  // change the copy; archiving keeps one off the list without touching what
  // started from it.
  import * as Table from "$lib/components/ui/table/index.js";
  import * as DropdownMenu from "$lib/components/ui/dropdown-menu/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Badge } from "$lib/components/ui/badge/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Plus from "@lucide/svelte/icons/plus";
  import Ellipsis from "@lucide/svelte/icons/ellipsis";
  import SettingsLayout from "$lib/layout/SettingsLayout.svelte";
  import Frame from "$lib/components/Frame.svelte";
  import QueryFilter from "$lib/components/QueryFilter.svelte";
  import LookDialog from "./LookDialog.svelte";
  import { get, post, del } from "$lib/api.js";
  import { router, onQuery, go } from "$lib/router.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { confirm } from "$lib/confirm.svelte.js";
  import { ag } from "./agr.js";

  let templates = $state(null), looks = $state(null), editing = $state(null), lookOpen = $state(false);
  const archived = $derived(router.query.get("archived") === "1");

  async function load() {
    try {
      const [t, s] = await Promise.all([get(ag("/templates", { archived: router.query.get("archived") === "1" ? "1" : "" })), get(ag("/styles"))]);
      templates = t;
      looks = s;
    } catch (e) { toastError(e); }
  }
  onQuery(load);

  async function act(promise, then = load) {
    try { const r = await promise; toast(r.summary); then(r); } catch (e) { toastError(e); }
  }
  const copyTemplate = (t) => act(post(ag(`/templates/${t.id}/copy`)), (r) => go(`/settings/agreements/templates/${r.template.id}`));
  const archiveTemplate = (t) => act(t.archived ? del(ag(`/templates/${t.id}/archive`)) : post(ag(`/templates/${t.id}/archive`)));
  async function deleteTemplate(t) {
    if (await confirm({ title: `Delete ${t.name}?`, message: "It’s gone for good. Only a template nothing started from can be deleted.", confirmLabel: "Delete", destructive: true })) act(del(ag(`/templates/${t.id}`)));
  }
  async function newTemplate() {
    act(post(ag("/templates"), { template: { name: "New template", kind: "proposal", title: "Proposal: {{work}}", body: "<p></p>" } }), (r) => go(`/settings/agreements/templates/${r.template.id}`));
  }

  const editLook = (s) => { editing = s; lookOpen = true; };
  const copyLook = (s) => act(post(ag(`/styles/${s.id}/copy`)), (r) => { load(); editLook(r.style); });
  const archiveLook = (s) => act(s.archived ? del(ag(`/styles/${s.id}/archive`)) : post(ag(`/styles/${s.id}/archive`)));
  async function deleteLook(s) {
    if (await confirm({ title: `Delete ${s.name}?`, message: "It’s gone for good. Only a look nothing uses can be deleted.", confirmLabel: "Delete", destructive: true })) act(del(ag(`/styles/${s.id}`)));
  }
</script>

<SettingsLayout title="Proposals and contracts" description="The templates they start from and the looks they’re drawn in. Copy one you like and change the copy to make it yours.">
  {#if !templates || !looks}
    <Skeleton class="h-64" />
  {:else}
    <Frame title="Templates" description="Placeholders like {'{{client}}'} and {'{{work}}'} are filled in when a document starts from one.">
      {#snippet actions()}
        <QueryFilter param="archived" title="Show" options={[{ value: "", label: "In use" }, { value: "1", label: `Archived (${templates.archived_count})` }]} />
        <Button size="sm" variant="outline" onclick={newTemplate}><Plus />New</Button>
      {/snippet}
      {#if !templates.templates.length}
        <p class="text-muted-foreground p-4 text-sm">{archived ? "None archived." : "No templates. Make one with New."}</p>
      {:else}
        <Table.Root>
          <Table.Body>
            {#each templates.templates as t (t.id)}
              <Table.Row>
                <Table.Cell class="max-w-96">
                  <a href={`/settings/agreements/templates/${t.id}`} class="font-medium hover:underline">{t.name}</a>
                  <span class="text-muted-foreground block truncate text-xs">{t.kind_label}{#if t.description} · {t.description}{/if}</span>
                </Table.Cell>
                <Table.Cell class="text-muted-foreground hidden text-sm sm:table-cell">{t.style || "Default look"}</Table.Cell>
                <Table.Cell class="text-muted-foreground hidden text-sm tabular-nums md:table-cell">{t.used_by ? `Used ${t.used_by}×` : ""}</Table.Cell>
                <Table.Cell class="w-0 text-right">
                  <DropdownMenu.Root>
                    <DropdownMenu.Trigger>{#snippet child({ props })}<Button {...props} variant="ghost" size="icon" aria-label={`More for ${t.name}`}><Ellipsis /></Button>{/snippet}</DropdownMenu.Trigger>
                    <DropdownMenu.Content align="end">
                      <DropdownMenu.Item onSelect={() => go(`/settings/agreements/templates/${t.id}`)}>Edit</DropdownMenu.Item>
                      <DropdownMenu.Item onSelect={() => copyTemplate(t)}>Copy</DropdownMenu.Item>
                      <DropdownMenu.Item onSelect={() => archiveTemplate(t)}>{t.archived ? "Restore" : "Archive"}</DropdownMenu.Item>
                      {#if !t.used_by}<DropdownMenu.Item variant="destructive" onSelect={() => deleteTemplate(t)}>Delete</DropdownMenu.Item>{/if}
                    </DropdownMenu.Content>
                  </DropdownMenu.Root>
                </Table.Cell>
              </Table.Row>
            {/each}
          </Table.Body>
        </Table.Root>
      {/if}
    </Frame>

    <Frame title="Looks" description="How a document is drawn, on its page and in its PDF: layout, accent colour, font, the logo from Appearance and the lines above and below.">
      <Table.Root>
        <Table.Body>
          {#each looks.styles as s (s.id)}
            <Table.Row class={s.archived ? "opacity-60" : ""}>
              <Table.Cell>
                <button type="button" class="flex items-center gap-2 font-medium hover:underline" onclick={() => editLook(s)}>
                  <span class="size-3 rounded-full border" style={`background: ${s.accent_color}`} aria-hidden="true"></span>{s.name}
                </button>
                <span class="text-muted-foreground block text-xs">{s.layout_label} · {s.font_label}</span>
              </Table.Cell>
              <Table.Cell class="hidden sm:table-cell">
                {#if s.default}<Badge variant="secondary">Default</Badge>{:else if s.archived}<Badge variant="outline">Archived</Badge>{/if}
              </Table.Cell>
              <Table.Cell class="w-0 text-right">
                <DropdownMenu.Root>
                  <DropdownMenu.Trigger>{#snippet child({ props })}<Button {...props} variant="ghost" size="icon" aria-label={`More for ${s.name}`}><Ellipsis /></Button>{/snippet}</DropdownMenu.Trigger>
                  <DropdownMenu.Content align="end">
                    <DropdownMenu.Item onSelect={() => editLook(s)}>Edit</DropdownMenu.Item>
                    <DropdownMenu.Item onSelect={() => window.open(`/api${ag(`/styles/${s.id}/preview`)}`, "_blank")}>Sample PDF</DropdownMenu.Item>
                    <DropdownMenu.Item onSelect={() => copyLook(s)}>Copy</DropdownMenu.Item>
                    {#if !s.default}<DropdownMenu.Item onSelect={() => archiveLook(s)}>{s.archived ? "Restore" : "Archive"}</DropdownMenu.Item>{/if}
                    {#if !s.used_by && !s.default}<DropdownMenu.Item variant="destructive" onSelect={() => deleteLook(s)}>Delete</DropdownMenu.Item>{/if}
                  </DropdownMenu.Content>
                </DropdownMenu.Root>
              </Table.Cell>
            </Table.Row>
          {/each}
        </Table.Body>
      </Table.Root>
    </Frame>
  {/if}
</SettingsLayout>

<LookDialog bind:open={lookOpen} look={editing} options={looks} onsaved={load} />
