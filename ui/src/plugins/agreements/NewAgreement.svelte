<script>
  // Start a document: from a template (the usual way: copy one you like)
  // or blank, for a client and, when it's about one, a piece of its work.
  // Opened from the index (choose the client) or a record's tab (already
  // known). It makes a draft and opens it to write.
  import * as Dialog from "$lib/components/ui/dialog/index.js";
  import * as Field from "$lib/components/ui/field/index.js";
  import * as Select from "$lib/components/ui/select/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import Combobox from "$lib/components/Combobox.svelte";
  import { get, post } from "$lib/api.js";
  import { session } from "$lib/session.svelte.js";
  import { go } from "$lib/router.svelte.js";
  import { toastError } from "$lib/toast.svelte.js";
  import { focusInvalid } from "$lib/forms.js";
  import { ag } from "./agr.js";

  let { open = $bindable(false), clientId = null, workRef = "" } = $props();
  let templates = $state([]), clients = $state([]), works = $state([]), busy = $state(false), errors = $state({});
  let form = $state({ template_id: "", client_id: null, work: "" });

  $effect(() => {
    if (!open) return;
    errors = {};
    form = { template_id: form.template_id, client_id: clientId, work: workRef || "" };
    get(ag("/templates")).then((r) => {
      templates = r.templates;
      if (!form.template_id && templates.length) form.template_id = String((templates.find((t) => t.kind === "proposal") || templates[0]).id);
    }).catch(toastError);
    if (!clientId) get("/clients?status=all").then((r) => (clients = r.clients.map((c) => ({ value: c.id, label: c.name })))).catch(toastError);
    get("/engagements?state=open").then((r) => (works = r.engagements)).catch(toastError);
  });

  const clientWorks = $derived(works.filter((e) => String(e.client_id ?? e.client?.id) === String(form.client_id)));
  const template = $derived(templates.find((t) => String(t.id) === form.template_id));
  const work = $derived(clientWorks.find((e) => e.ref === form.work));

  async function create(e) {
    e.preventDefault();
    busy = true; errors = {};
    try {
      const body = { client_id: form.client_id, work: form.work || undefined };
      if (form.template_id && form.template_id !== "blank") body.template_id = Number(form.template_id);
      else body.title = "Untitled";
      const r = await post(ag("/documents"), { agreement: body });
      open = false;
      go(r.agreement.path);
    } catch (err) { errors = err.errors || {}; if (!Object.keys(errors).length) toastError(err); else focusInvalid(); }
    busy = false;
  }
</script>

<Dialog.Root bind:open>
  <Dialog.Content class="sm:max-w-md">
    <form onsubmit={create} class="flex flex-col gap-5">
      <Dialog.Header>
        <Dialog.Title>New proposal or contract</Dialog.Title>
        <Dialog.Description>Starts a draft from a template. Nothing reaches the {session.term("client").toLowerCase()} until you send it.</Dialog.Description>
      </Dialog.Header>
      <Field.Group>
        <Field.Field>
          <Field.Label for="agr-template">Template</Field.Label>
          <Select.Root type="single" bind:value={form.template_id}>
            <Select.Trigger id="agr-template" class="w-full">{template ? template.name : form.template_id === "blank" ? "Blank" : "Choose a template"}</Select.Trigger>
            <Select.Content>
              {#each templates as t (t.id)}<Select.Item value={String(t.id)}>{t.name} <span class="text-muted-foreground">· {t.kind_label}</span></Select.Item>{/each}
              <Select.Item value="blank">Blank</Select.Item>
            </Select.Content>
          </Select.Root>
          {#if template?.description}<Field.Description>{template.description}</Field.Description>{/if}
        </Field.Field>
        {#if !clientId}
          <Field.Field data-invalid={!!errors.client_id}>
            <Field.Label for="agr-client">{session.term("client")}</Field.Label>
            <Combobox id="agr-client" bind:value={form.client_id} options={clients} placeholder={`Choose a ${session.term("client").toLowerCase()}`} invalid={!!errors.client_id} onchange={() => (form.work = "")} />
            {#if errors.client_id}<Field.Error>{session.term("client")} {errors.client_id[0]}</Field.Error>{/if}
          </Field.Field>
        {/if}
        {#if !workRef}
          <Field.Field data-invalid={!!errors.work}>
            <Field.Label for="agr-work">For</Field.Label>
            <Select.Root type="single" bind:value={form.work}>
              <Select.Trigger id="agr-work" class="w-full" disabled={!form.client_id}>{work ? `${work.ref} · ${work.title}` : `The ${session.term("client").toLowerCase()} as a whole`}</Select.Trigger>
              <Select.Content>
                <Select.Item value="">The {session.term("client").toLowerCase()} as a whole</Select.Item>
                {#each clientWorks as e (e.ref)}<Select.Item value={e.ref}>{e.ref} · {e.title}</Select.Item>{/each}
              </Select.Content>
            </Select.Root>
            <Field.Description>Signed on a piece of work, it approves the work at the price it gives.</Field.Description>
            {#if errors.work}<Field.Error>{errors.work[0]}</Field.Error>{/if}
          </Field.Field>
        {/if}
      </Field.Group>
      <Dialog.Footer>
        <Dialog.Close>{#snippet child({ props })}<Button {...props} type="button" variant="outline">Cancel</Button>{/snippet}</Dialog.Close>
        <Button type="submit" disabled={busy}>Start the draft</Button>
      </Dialog.Footer>
    </form>
  </Dialog.Content>
</Dialog.Root>
