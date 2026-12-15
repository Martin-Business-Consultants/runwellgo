<script>
  // Edit a look: its name, layout, accent, font, where the logo sits, the
  // line under the logo and the one in every page's foot, custom CSS for
  // the page, and whether it's the default. A sample of it sits beside.
  import * as Dialog from "$lib/components/ui/dialog/index.js";
  import * as Field from "$lib/components/ui/field/index.js";
  import * as Select from "$lib/components/ui/select/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Textarea } from "$lib/components/ui/textarea/index.js";
  import { Switch } from "$lib/components/ui/switch/index.js";
  import FileDown from "@lucide/svelte/icons/file-down";
  import Paper from "./Paper.svelte";
  import { patch } from "$lib/api.js";
  import { session } from "$lib/session.svelte.js";
  import { appearance } from "$lib/appearance.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { focusInvalid } from "$lib/forms.js";
  import { ag } from "./agr.js";

  let { open = $bindable(false), look = null, options = null, onsaved = () => {} } = $props();
  let form = $state({}), errors = $state({}), busy = $state(false);

  $effect(() => {
    if (open && look) {
      form = { name: look.name, layout: look.layout, accent_color: look.accent_color, font: look.font, logo_position: look.logo_position,
        header_text: look.header_text || "", footer_text: look.footer_text || "", custom_css: look.custom_css || "", default: look.default };
      errors = {};
    }
  });

  const label = (list, v) => list?.find((o) => o.value === v)?.label;
  const sample = $derived(look && {
    title: "Proposal: Website refresh", kind_label: "Proposal", for: "Example client · Website refresh", date: "March 2, 2026", signature_required: true,
    client: { name: "Example client" }, brand: { name: session.brand, logo_url: appearance.logoUrl },
    price: { amount: "$4,800.00", deposit_percent: 50, deposit: "$2,400.00" },
    style: { ...look, ...form, stylesheet: "", css_class: "" },
    html: "<h2>What you’re after</h2><p>A site that’s <strong>quicker to update</strong>, ready before the spring launch.</p><ul><li><p>Review what’s there.</p></li><li><p>Design and build the new pages.</p></li></ul>",
  });

  async function save(e) {
    e.preventDefault();
    busy = true; errors = {};
    try {
      const r = await patch(ag(`/styles/${look.id}`), { style: form });
      toast(r.summary);
      open = false;
      onsaved();
    } catch (err) { errors = err.errors || {}; if (!Object.keys(errors).length) toastError(err); else focusInvalid(); }
    busy = false;
  }
</script>

<Dialog.Root bind:open>
  <Dialog.Content class="max-h-[92svh] overflow-y-auto sm:max-w-5xl">
    {#if look && form.layout}
      <form onsubmit={save} class="flex flex-col gap-5">
        <Dialog.Header>
          <Dialog.Title>{look.name}</Dialog.Title>
          <Dialog.Description>Used on its page and in its PDF. The logo is the one in Settings › Appearance.</Dialog.Description>
        </Dialog.Header>
        <div class="grid gap-6 lg:grid-cols-[20rem_1fr]">
          <Field.Group>
            <Field.Field data-invalid={!!errors.name}>
              <Field.Label for="look-name">Name</Field.Label>
              <Input id="look-name" bind:value={form.name} aria-invalid={!!errors.name} />
              {#if errors.name}<Field.Error>Name {errors.name[0]}</Field.Error>{/if}
            </Field.Field>
            <div class="grid grid-cols-2 gap-3">
              <Field.Field>
                <Field.Label for="look-layout">Layout</Field.Label>
                <Select.Root type="single" bind:value={form.layout}>
                  <Select.Trigger id="look-layout" class="w-full">{label(options?.layouts, form.layout)}</Select.Trigger>
                  <Select.Content>{#each options?.layouts || [] as o (o.value)}<Select.Item value={o.value}>{o.label}</Select.Item>{/each}</Select.Content>
                </Select.Root>
              </Field.Field>
              <Field.Field>
                <Field.Label for="look-font">Font</Field.Label>
                <Select.Root type="single" bind:value={form.font}>
                  <Select.Trigger id="look-font" class="w-full">{label(options?.fonts, form.font)}</Select.Trigger>
                  <Select.Content>{#each options?.fonts || [] as o (o.value)}<Select.Item value={o.value}>{o.label}</Select.Item>{/each}</Select.Content>
                </Select.Root>
              </Field.Field>
              <Field.Field data-invalid={!!errors.accent_color}>
                <Field.Label for="look-accent">Accent</Field.Label>
                <div class="flex items-center gap-2">
                  <input type="color" bind:value={form.accent_color} class="h-9 w-10 shrink-0 cursor-pointer rounded-md border bg-transparent p-1" aria-label="Pick the accent colour" />
                  <Input id="look-accent" bind:value={form.accent_color} class="font-mono" aria-invalid={!!errors.accent_color} />
                </div>
              </Field.Field>
              <Field.Field>
                <Field.Label for="look-logo">Logo</Field.Label>
                <Select.Root type="single" bind:value={form.logo_position}>
                  <Select.Trigger id="look-logo" class="w-full">{label(options?.logo_positions, form.logo_position)}</Select.Trigger>
                  <Select.Content>{#each options?.logo_positions || [] as o (o.value)}<Select.Item value={o.value}>{o.label}</Select.Item>{/each}</Select.Content>
                </Select.Root>
              </Field.Field>
            </div>
            {#if errors.accent_color}<Field.Error>Accent {errors.accent_color[0]}</Field.Error>{/if}
            <Field.Field>
              <Field.Label for="look-header">Under the logo</Field.Label>
              <Textarea id="look-header" bind:value={form.header_text} rows={2} placeholder="Your address, phone, website" />
            </Field.Field>
            <Field.Field>
              <Field.Label for="look-footer">At the foot of each page</Field.Label>
              <Input id="look-footer" bind:value={form.footer_text} placeholder="The title, unless you write something" />
            </Field.Field>
            <Field.Field data-invalid={!!errors.custom_css}>
              <Field.Label for="look-css">Custom CSS</Field.Label>
              <Textarea id="look-css" bind:value={form.custom_css} rows={4} class="font-mono text-xs" placeholder="h2 {'{'} letter-spacing: 0.02em; {'}'}" aria-invalid={!!errors.custom_css} />
              <Field.Description>Fine-tunes the page only (not the PDF), inside this look.</Field.Description>
              {#if errors.custom_css}<Field.Error>Custom CSS {errors.custom_css[0]}</Field.Error>{/if}
            </Field.Field>
            <Field.Field orientation="horizontal">
              <Switch id="look-default" bind:checked={form.default} disabled={look.default} />
              <Field.Label for="look-default">The default look</Field.Label>
            </Field.Field>
          </Field.Group>
          <div class="bg-muted/72 hidden rounded-2xl p-3 lg:block">
            <div class="origin-top scale-[0.8]"><Paper doc={sample} heading="h2" /></div>
          </div>
        </div>
        <Dialog.Footer class="sm:justify-between">
          <Button variant="ghost" href={`/api${ag(`/styles/${look.id}/preview`)}`} target="_blank" rel="noopener"><FileDown />Sample PDF</Button>
          <div class="flex gap-2">
            <Dialog.Close>{#snippet child({ props })}<Button {...props} type="button" variant="outline">Cancel</Button>{/snippet}</Dialog.Close>
            <Button type="submit" disabled={busy}>Save</Button>
          </div>
        </Dialog.Footer>
      </form>
    {/if}
  </Dialog.Content>
</Dialog.Root>
