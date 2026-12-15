<script>
  // One template (/settings/agreements/templates/:id): its name, kind, the
  // title and words a document starts with, placeholders to click in, its
  // look and whether it asks for a signature. Documents already started
  // from it keep their own words.
  import * as Card from "$lib/components/ui/card/index.js";
  import * as Field from "$lib/components/ui/field/index.js";
  import * as Select from "$lib/components/ui/select/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Switch } from "$lib/components/ui/switch/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Copy from "@lucide/svelte/icons/copy";
  import SettingsLayout from "$lib/layout/SettingsLayout.svelte";
  import TiptapEditor from "$lib/components/TiptapEditor.svelte";
  import NotFound from "../../routes/NotFound.svelte";
  import { get, post, patch } from "$lib/api.js";
  import { go } from "$lib/router.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { focusInvalid } from "$lib/forms.js";
  import { ag } from "./agr.js";

  let { params } = $props();
  let data = $state(null), looks = $state([]), form = $state({}), saved = $state(""), errors = $state({}), busy = $state(false), missing = $state(false);
  let editor = $state();

  function take(r) {
    data = r;
    const t = r.template;
    form = { name: t.name, kind: t.kind, description: t.description || "", title: t.title, body: t.body || "", style_id: t.style_id ? String(t.style_id) : "", signature_required: t.signature_required };
    saved = JSON.stringify(form);
  }
  $effect(() => {
    get(ag(`/templates/${params.id}`)).then(take).catch((e) => { if (e.status === 404) missing = true; else toastError(e); });
  });
  get(ag("/styles")).then((r) => (looks = r.styles.filter((s) => !s.archived))).catch(() => {});

  const dirty = $derived(data && JSON.stringify(form) !== saved);

  async function save(e) {
    e?.preventDefault();
    busy = true; errors = {};
    try {
      const r = await patch(ag(`/templates/${params.id}`), { template: { ...form, style_id: form.style_id ? Number(form.style_id) : null } });
      take(r);
      toast(r.summary);
    } catch (err) { errors = err.errors || {}; if (!Object.keys(errors).length) toastError(err); else focusInvalid(); }
    busy = false;
  }

  async function copy() {
    try { const r = await post(ag(`/templates/${params.id}/copy`)); toast(r.summary); go(`/settings/agreements/templates/${r.template.id}`); } catch (e) { toastError(e); }
  }
</script>

{#if missing}
  <NotFound />
{:else}
  <SettingsLayout title={data ? data.template.name : "Template"} description="What a document starts with. Placeholders are filled in for the client and work it’s for.">
    {#snippet actions()}
      {#if data}<Button variant="outline" size="sm" onclick={copy}><Copy />Copy</Button>{/if}
    {/snippet}
    {#if !data}
      <Skeleton class="h-96" />
    {:else}
      <form onsubmit={save} class="flex flex-col gap-6">
        <Card.Root>
          <Card.Content>
            <Field.Group>
              <div class="grid gap-4 sm:grid-cols-2">
                <Field.Field data-invalid={!!errors.name}>
                  <Field.Label for="tpl-name">Name</Field.Label>
                  <Input id="tpl-name" bind:value={form.name} aria-invalid={!!errors.name} />
                  {#if errors.name}<Field.Error>Name {errors.name[0]}</Field.Error>{/if}
                </Field.Field>
                <Field.Field>
                  <Field.Label for="tpl-kind">Kind</Field.Label>
                  <Select.Root type="single" bind:value={form.kind}>
                    <Select.Trigger id="tpl-kind" class="w-full">{data.kinds.find((k) => k.value === form.kind)?.label}</Select.Trigger>
                    <Select.Content>{#each data.kinds as k (k.value)}<Select.Item value={k.value}>{k.label}</Select.Item>{/each}</Select.Content>
                  </Select.Root>
                </Field.Field>
              </div>
              <Field.Field data-invalid={!!errors.description}>
                <Field.Label for="tpl-description">What it’s for</Field.Label>
                <Input id="tpl-description" bind:value={form.description} placeholder="Shown when choosing a template" aria-invalid={!!errors.description} />
                {#if errors.description}<Field.Error>{errors.description[0]}</Field.Error>{/if}
              </Field.Field>
              <div class="grid gap-4 sm:grid-cols-2">
                <Field.Field>
                  <Field.Label for="tpl-look">Look</Field.Label>
                  <Select.Root type="single" bind:value={form.style_id}>
                    <Select.Trigger id="tpl-look" class="w-full">{looks.find((s) => String(s.id) === form.style_id)?.name || "The default look"}</Select.Trigger>
                    <Select.Content>
                      <Select.Item value="">The default look</Select.Item>
                      {#each looks as s (s.id)}<Select.Item value={String(s.id)}>{s.name}</Select.Item>{/each}
                    </Select.Content>
                  </Select.Root>
                </Field.Field>
                <Field.Field orientation="horizontal" class="sm:self-end sm:pb-2">
                  <Switch id="tpl-sign" bind:checked={form.signature_required} />
                  <Field.Label for="tpl-sign">Asks for a signature</Field.Label>
                </Field.Field>
              </div>
            </Field.Group>
          </Card.Content>
        </Card.Root>

        <Card.Root>
          <Card.Content class="flex flex-col gap-4">
            <Field.Field data-invalid={!!errors.title}>
              <Field.Label for="tpl-title">Title</Field.Label>
              <Input id="tpl-title" bind:value={form.title} class="font-semibold" aria-invalid={!!errors.title} />
              {#if errors.title}<Field.Error>Title {errors.title[0]}</Field.Error>{/if}
            </Field.Field>
            <div class="flex flex-wrap items-center gap-1.5">
              <span class="text-muted-foreground me-1 text-xs">Click to put in:</span>
              {#each data.placeholders as p (p.key)}
                <button type="button" class="merge-tag" title={p.meaning} onclick={() => editor?.insert(`{{${p.key}}}`)}>{`{{${p.key}}}`}</button>
              {/each}
            </div>
            <TiptapEditor bind:this={editor} bind:value={form.body} format="html" label="What it says" mergeTags minHeight="min-h-[28rem]" />
            <p class="text-muted-foreground text-xs">Leave [brackets] for what to fill in each time. The price isn’t written here: each document sets its own, shown under the words.</p>
          </Card.Content>
        </Card.Root>

        <div class="flex items-center justify-end gap-3">
          {#if dirty}<span class="text-muted-foreground text-xs">Unsaved changes</span>{/if}
          <Button type="submit" disabled={busy || !dirty}>Save</Button>
        </div>
      </form>
    {/if}
  </SettingsLayout>
{/if}
