<script>
  // The document a client opens from their email (/agreements/sign/<token>),
  // no sign-in: the document in its look, its PDF, and, when it asks for a
  // signature, a form to sign by typing your name or drawing it, ticking
  // I agree; or to say what you'd change instead. No sidebar: a centered
  // column, like the approval page.
  import * as Card from "$lib/components/ui/card/index.js";
  import * as Field from "$lib/components/ui/field/index.js";
  import * as Tabs from "$lib/components/ui/tabs/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Textarea } from "$lib/components/ui/textarea/index.js";
  import { Checkbox } from "$lib/components/ui/checkbox/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import FileDown from "@lucide/svelte/icons/file-down";
  import CircleCheck from "@lucide/svelte/icons/circle-check";
  import RunwellMark from "$lib/components/RunwellMark.svelte";
  import Paper from "./Paper.svelte";
  import SignaturePad from "./SignaturePad.svelte";
  import { get, post } from "$lib/api.js";
  import { ag } from "./agr.js";

  let { params } = $props();
  // svelte-ignore state_referenced_locally
  const token = params.token;
  let doc = $state(null), failed = $state(""), done = $state(null), busy = $state(false), errors = $state({});
  let form = $state({ name: "", kind: "typed", drawing: "", agree: false }), declining = $state(false), reason = $state("");

  get(ag(`/sign/${token}`), { quiet: true })
    .then((r) => {
      doc = r;
      form.name = r.contact?.name || "";
      document.title = `${r.title} · ${r.brand?.name || ""}`;
    })
    .catch((e) => (failed = e.status === 404 ? "This link has expired or has already been used. Ask whoever sent it for a new one." : e.message));

  async function sign(e) {
    e.preventDefault();
    busy = true; errors = {};
    try {
      done = await post(ag(`/sign/${token}`), { name: form.name, agree: form.agree, signature_kind: form.kind, drawing: form.kind === "drawn" ? form.drawing : undefined }, { quiet: true });
    } catch (err) { errors = err.errors || {}; if (!Object.keys(errors).length) errors = { base: [err.message] }; }
    busy = false;
  }

  async function decline(e) {
    e.preventDefault();
    busy = true; errors = {};
    try { done = await post(ag(`/sign/${token}/decline`), { reason }, { quiet: true }); }
    catch (err) { errors = err.errors || {}; if (!Object.keys(errors).length) errors = { base: [err.message] }; }
    busy = false;
  }
</script>

<main class="bg-muted flex min-h-svh flex-col items-center gap-6 p-4 sm:p-10 print:bg-white print:p-0">
  <div class="flex w-full max-w-3xl flex-col gap-6">
    {#if failed}
      <div class="flex items-center gap-2 self-center font-medium"><RunwellMark class="size-7" />Agreement</div>
      <Card.Root>
        <Card.Header><Card.Title><h1>Couldn’t open this</h1></Card.Title></Card.Header>
        <Card.Content><p class="text-sm">{failed}</p></Card.Content>
      </Card.Root>
    {:else if !doc}
      <Skeleton class="h-96" />
    {:else}
      <div class="flex flex-wrap items-center justify-between gap-2 print:hidden">
        <p class="text-muted-foreground text-sm">For {doc.contact.name} at {doc.client.name}</p>
        <Button variant="outline" href={`/api${ag(`/sign/${token}/pdf`)}`}><FileDown />Download PDF</Button>
      </div>
      <Paper {doc} />

      {#if done}
        <Card.Root class="print:hidden" role="status">
          <Card.Header>
            <Card.Title class="flex items-center gap-2"><CircleCheck class="text-primary size-5" />{done.state === "signed" ? "Signed" : "Sent back"}</Card.Title>
            <Card.Description>{done.summary}</Card.Description>
          </Card.Header>
        </Card.Root>
      {:else if doc.signature_required}
        <Card.Root class="print:hidden">
          {#if !declining}
            <form onsubmit={sign}>
              <Card.Header>
                <Card.Title><h2>Sign</h2></Card.Title>
                <Card.Description>Signing means you’ve read it and agree to it{doc.price ? `, at ${doc.price.text}` : ""}.</Card.Description>
              </Card.Header>
              <Card.Content class="mt-4">
                <Field.Group>
                  <Field.Field data-invalid={!!errors.name}>
                    <Field.Label for="sign-name">Your full name</Field.Label>
                    <Input id="sign-name" bind:value={form.name} autocomplete="name" aria-invalid={!!errors.name} />
                    {#if errors.name}<Field.Error>{errors.name[0]}</Field.Error>{/if}
                  </Field.Field>
                  <Tabs.Root bind:value={form.kind}>
                    <Tabs.List aria-label="How to sign">
                      <Tabs.Trigger value="typed">Type</Tabs.Trigger>
                      <Tabs.Trigger value="drawn">Draw</Tabs.Trigger>
                    </Tabs.List>
                    <Tabs.Content value="typed" class="pt-2">
                      <p class="min-h-14 rounded-lg border bg-white px-4 py-3 font-serif text-3xl text-[#1F2023] italic" aria-label="Your signature, as it will appear">{form.name || " "}</p>
                    </Tabs.Content>
                    <Tabs.Content value="drawn" class="pt-2">
                      <SignaturePad bind:value={form.drawing} />
                      {#if errors.drawing}<p class="text-destructive text-sm">{errors.drawing[0]}</p>{/if}
                    </Tabs.Content>
                  </Tabs.Root>
                  <Field.Field orientation="horizontal" data-invalid={!!errors.agree}>
                    <Checkbox id="sign-agree" bind:checked={form.agree} />
                    <Field.Label for="sign-agree" class="font-normal">I agree to “{doc.title}”, and that this is my signature.</Field.Label>
                  </Field.Field>
                  {#if errors.agree}<Field.Error>{errors.agree[0]}</Field.Error>{/if}
                  {#if errors.base}<p class="text-destructive text-sm">{errors.base[0]}</p>{/if}
                </Field.Group>
              </Card.Content>
              <Card.Footer class="mt-6 flex flex-wrap justify-between gap-2">
                <Button type="button" variant="ghost" onclick={() => { declining = true; errors = {}; }}>I’d like changes</Button>
                <Button type="submit" disabled={busy || !form.agree || (form.kind === "drawn" && !form.drawing)}>Sign</Button>
              </Card.Footer>
            </form>
          {:else}
            <form onsubmit={decline}>
              <Card.Header>
                <Card.Title><h2>What would you change?</h2></Card.Title>
                <Card.Description>We’ll get it and send you a new one. This one can’t be signed after.</Card.Description>
              </Card.Header>
              <Card.Content class="mt-4">
                <Field.Field data-invalid={!!errors.reason}>
                  <Field.Label for="decline-reason" class="sr-only">What you’d change</Field.Label>
                  <Textarea id="decline-reason" bind:value={reason} rows={4} aria-invalid={!!errors.reason} />
                  {#if errors.reason}<Field.Error>{errors.reason[0]}</Field.Error>{/if}
                  {#if errors.base}<p class="text-destructive text-sm">{errors.base[0]}</p>{/if}
                </Field.Field>
              </Card.Content>
              <Card.Footer class="mt-6 flex flex-wrap justify-between gap-2">
                <Button type="button" variant="ghost" onclick={() => (declining = false)}>Back to signing</Button>
                <Button type="submit" variant="destructive" disabled={busy || !reason.trim()}>Send it back</Button>
              </Card.Footer>
            </form>
          {/if}
        </Card.Root>
      {/if}
    {/if}
  </div>
</main>
