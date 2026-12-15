<script>
  // Settings › Leads: the stages a lead goes through (each with the
  // follow-up a lead arriving there gets), the email templates people start
  // from, the forms that send leads in (each its own address for a website
  // to post to), and who hears about what: new leads, the morning email,
  // when a lead goes cold.
  import * as Table from "$lib/components/ui/table/index.js";
  import * as Dialog from "$lib/components/ui/dialog/index.js";
  import * as Field from "$lib/components/ui/field/index.js";
  import * as Select from "$lib/components/ui/select/index.js";
  import * as DropdownMenu from "$lib/components/ui/dropdown-menu/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Textarea } from "$lib/components/ui/textarea/index.js";
  import { Checkbox } from "$lib/components/ui/checkbox/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Plus from "@lucide/svelte/icons/plus";
  import Ellipsis from "@lucide/svelte/icons/ellipsis";
  import ArrowUp from "@lucide/svelte/icons/arrow-up";
  import ArrowDown from "@lucide/svelte/icons/arrow-down";
  import Trash from "@lucide/svelte/icons/trash-2";
  import SettingsLayout from "$lib/layout/SettingsLayout.svelte";
  import Frame from "$lib/components/Frame.svelte";
  import CopyButton from "$lib/components/CopyButton.svelte";
  import { get, post, patch, del } from "$lib/api.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { confirm } from "$lib/confirm.svelte.js";
  import { focusInvalid } from "$lib/forms.js";
  import { plural, timeAgo } from "$lib/format.js";
  import { ld } from "./leads.js";

  let s = $state(null), busy = $state(false), errors = $state({});
  let stage = $state(null), template = $state(null), form = $state(null);
  let prefs = $state({ notify: [], digest_hour: "", cold_after_days: "" });

  function take(r) {
    s = r;
    prefs = { notify: [...r.notify_user_ids], digest_hour: r.digest_hour == null ? "" : String(r.digest_hour), cold_after_days: String(r.cold_after_days ?? "") };
  }
  get(ld("/settings")).then(take).catch(toastError);

  async function save(fn, done) {
    busy = true;
    errors = {};
    try {
      take(await fn());
      if (done) toast(done);
      return true;
    } catch (e) {
      errors = e.errors || {};
      if (!e.errors) toastError(e);
      else focusInvalid();
      return false;
    } finally { busy = false; }
  }

  const savePrefs = (e) => {
    e.preventDefault();
    save(() => patch(ld("/settings"), { settings: { notify_user_ids: prefs.notify, digest_hour: prefs.digest_hour === "" ? null : Number(prefs.digest_hour), cold_after_days: Number(prefs.cold_after_days) || 0 } }), "Saved.");
  };

  async function saveStage(e) {
    e.preventDefault();
    const body = { name: stage.name, follow_up: stage.follow_up, follow_up_days: Number(stage.follow_up_days) || 0 };
    if (await save(() => (stage.id ? patch(ld(`/stages/${stage.id}`), { stage: body }) : post(ld("/stages"), { stage: body })), stage.id ? "Saved." : "Added.")) stage = null;
  }
  const moveStage = (st, by) => save(() => patch(ld(`/stages/${st.id}`), { stage: { position: st.position + by } }));
  async function removeStage(st) {
    const others = s.stages.filter((x) => x.id !== st.id);
    const msg = st.open_leads ? `Its ${plural(st.open_leads, "open lead")} move to ${others[0].name}.` : "No open lead is at it.";
    if (await confirm({ title: `Delete ${st.name}?`, message: msg, destructive: true, confirmLabel: "Delete" })) save(() => del(ld(`/stages/${st.id}`)), "Deleted.");
  }

  async function saveTemplate(e) {
    e.preventDefault();
    const body = { name: template.name, subject: template.subject, body: template.body };
    if (await save(() => (template.id ? patch(ld(`/templates/${template.id}`), { template: body }) : post(ld("/templates"), { template: body })), template.id ? "Saved." : "Added.")) template = null;
  }
  async function removeTemplate(t) {
    if (await confirm({ title: `Delete ${t.name}?`, message: "Emails already sent from it stay in their leads' history.", destructive: true, confirmLabel: "Delete" })) save(() => del(ld(`/templates/${t.id}`)), "Deleted.");
  }

  async function saveForm(e) {
    e.preventDefault();
    if (await save(() => (form.id ? patch(ld(`/forms/${form.id}`), { form: { name: form.name } }) : post(ld("/forms"), { form: { name: form.name } })), form.id ? "Saved." : "Added. Paste its address into your website's form.")) form = null;
  }
  async function resetForm(f) {
    if (await confirm({ title: `New address for ${f.name}?`, message: "The old one stops working at once: update the website's form.", confirmLabel: "Make a new one" })) save(() => patch(ld(`/forms/${f.id}`), { form: { reset: true } }), "New address made.");
  }
  async function removeForm(f) {
    if (await confirm({ title: `Delete ${f.name}?`, message: "Its address stops working at once. Its leads stay.", destructive: true, confirmLabel: "Delete" })) save(() => del(ld(`/forms/${f.id}`)), "Deleted.");
  }

  const hours = Array.from({ length: 24 }, (_, h) => ({ value: String(h), label: new Date(2026, 0, 1, h).toLocaleTimeString(undefined, { hour: "numeric" }) }));
  const placeholders = "{{first_name}}, {{name}}, {{company}}, {{my_first_name}}, {{my_name}}, {{business}}";
</script>

<SettingsLayout title="Leads" description="How leads come in, the stages they go through, and the emails people start from.">
  {#if !s}
    <Skeleton class="h-64" />
  {:else}
    <Frame title="Stages" description="In order, first to last. A lead arriving at a stage gets its follow-up, when it has none." bare>
      {#snippet actions()}
        {#if s.can_change}<Button size="sm" variant="outline" onclick={() => { errors = {}; stage = { name: "", follow_up: "", follow_up_days: "0" }; }}><Plus />Add a stage</Button>{/if}
      {/snippet}
      <Table.Root>
        <Table.Header>
          <Table.Row>
            <Table.Head>Stage</Table.Head>
            <Table.Head>Follow-up on arriving</Table.Head>
            <Table.Head class="hidden text-right sm:table-cell">Open leads</Table.Head>
            <Table.Head class="w-0"><span class="sr-only">Actions</span></Table.Head>
          </Table.Row>
        </Table.Header>
        <Table.Body>
          {#each s.stages as st, i (st.id)}
            <Table.Row>
              <Table.Cell class="font-medium">{st.name}</Table.Cell>
              <Table.Cell class="max-w-72 whitespace-normal">
                {#if st.follow_up}{st.follow_up} <span class="text-muted-foreground text-xs">{st.follow_up_days ? `in ${plural(st.follow_up_days, "day")}` : "the same day"}</span>{:else}<span class="text-muted-foreground">None</span>{/if}
              </Table.Cell>
              <Table.Cell class="hidden text-right tabular-nums sm:table-cell"><a href={`/leads?stage=${st.id}`} class="hover:underline">{st.open_leads}</a></Table.Cell>
              <Table.Cell>
                {#if s.can_change}
                  <DropdownMenu.Root>
                    <DropdownMenu.Trigger>{#snippet child({ props })}<Button {...props} size="icon-sm" variant="ghost" aria-label={`${st.name}: more`}><Ellipsis /></Button>{/snippet}</DropdownMenu.Trigger>
                    <DropdownMenu.Content align="end">
                      <DropdownMenu.Item onclick={() => { errors = {}; stage = { ...st, follow_up: st.follow_up || "", follow_up_days: String(st.follow_up_days) }; }}>Change</DropdownMenu.Item>
                      <DropdownMenu.Item disabled={i === 0} onclick={() => moveStage(st, -1)}><ArrowUp />Move up</DropdownMenu.Item>
                      <DropdownMenu.Item disabled={i === s.stages.length - 1} onclick={() => moveStage(st, 1)}><ArrowDown />Move down</DropdownMenu.Item>
                      <DropdownMenu.Separator />
                      <DropdownMenu.Item variant="destructive" disabled={s.stages.length === 1} onclick={() => removeStage(st)}>Delete</DropdownMenu.Item>
                    </DropdownMenu.Content>
                  </DropdownMenu.Root>
                {/if}
              </Table.Cell>
            </Table.Row>
          {/each}
        </Table.Body>
      </Table.Root>
    </Frame>

    <Frame title="Email templates" description={`What an email to a lead starts from. ${placeholders} are filled in.`} bare>
      {#snippet actions()}
        {#if s.can_change}<Button size="sm" variant="outline" onclick={() => { errors = {}; template = { name: "", subject: "", body: "" }; }}><Plus />Add a template</Button>{/if}
      {/snippet}
      <Table.Root>
        <Table.Header>
          <Table.Row><Table.Head>Template</Table.Head><Table.Head>Subject</Table.Head><Table.Head class="w-0"><span class="sr-only">Actions</span></Table.Head></Table.Row>
        </Table.Header>
        <Table.Body>
          {#each s.templates as t (t.id)}
            <Table.Row>
              <Table.Cell class="font-medium">
                {#if s.can_change}<button type="button" class="hover:underline" onclick={() => { errors = {}; template = { ...t }; }}>{t.name}</button>{:else}{t.name}{/if}
              </Table.Cell>
              <Table.Cell class="text-muted-foreground max-w-72 truncate">{t.subject}</Table.Cell>
              <Table.Cell>
                {#if s.can_change}
                  <Button size="icon-sm" variant="ghost" aria-label={`Delete ${t.name}`} onclick={() => removeTemplate(t)}><Trash /></Button>
                {/if}
              </Table.Cell>
            </Table.Row>
          {:else}
            <Table.Row><Table.Cell colspan={3} class="text-muted-foreground">No templates: emails start blank.</Table.Cell></Table.Row>
          {/each}
        </Table.Body>
      </Table.Root>
    </Frame>

    <Frame title="Forms" description="Each form on your website posts to its own address (JSON or form fields; name, email, phone, company, website, message and source become the lead, the rest is kept with it). Check for bots on the website before posting." bare>
      {#snippet actions()}
        {#if s.can_change}<Button size="sm" variant="outline" onclick={() => { errors = {}; form = { name: "" }; }}><Plus />Add a form</Button>{/if}
      {/snippet}
      <Table.Root>
        <Table.Body>
          {#each s.forms as f (f.id)}
            <Table.Row>
              <Table.Cell class="whitespace-normal">
                <span class="font-medium">{f.name}</span>
                <span class="text-muted-foreground block text-xs">{plural(f.leads_count, "lead")}{f.last_used_at ? `, the last ${timeAgo(f.last_used_at)}` : ""}</span>
                {#if f.url}
                  <span class="mt-1 flex min-w-0 items-center gap-2">
                    <code class="bg-muted min-w-0 truncate rounded px-1.5 py-0.5 text-xs">POST {f.url}</code>
                    <CopyButton text={f.url} label="Copy the address" />
                  </span>
                {/if}
              </Table.Cell>
              <Table.Cell class="w-0">
                {#if s.can_change}
                  <DropdownMenu.Root>
                    <DropdownMenu.Trigger>{#snippet child({ props })}<Button {...props} size="icon-sm" variant="ghost" aria-label={`${f.name}: more`}><Ellipsis /></Button>{/snippet}</DropdownMenu.Trigger>
                    <DropdownMenu.Content align="end">
                      <DropdownMenu.Item onclick={() => { errors = {}; form = { ...f }; }}>Rename</DropdownMenu.Item>
                      <DropdownMenu.Item onclick={() => resetForm(f)}>Make a new address</DropdownMenu.Item>
                      <DropdownMenu.Separator />
                      <DropdownMenu.Item variant="destructive" onclick={() => removeForm(f)}>Delete</DropdownMenu.Item>
                    </DropdownMenu.Content>
                  </DropdownMenu.Root>
                {/if}
              </Table.Cell>
            </Table.Row>
          {:else}
            <Table.Row><Table.Cell colspan={2} class="text-muted-foreground whitespace-normal">No forms yet. Add one for each form on your website, then paste its address into the form's settings.</Table.Cell></Table.Row>
          {/each}
        </Table.Body>
      </Table.Root>
    </Frame>

    <Frame title="Who hears about what">
      <form onsubmit={savePrefs} class="flex flex-col gap-5">
        <fieldset class="flex flex-col gap-2.5">
          <legend class="mb-1 text-sm font-medium">Told when a lead comes in</legend>
          <p class="text-muted-foreground text-xs">Nobody picked: every owner and manager ({s.notified.map((p) => p.name).join(", ") || "nobody yet"}).</p>
          <div class="grid gap-2 sm:grid-cols-2">
            {#each s.people as p (p.id)}
              <label class="flex items-center gap-2.5 text-sm">
                <Checkbox checked={prefs.notify.includes(p.id)} disabled={!s.can_change}
                  onCheckedChange={(v) => (prefs.notify = v ? [...prefs.notify, p.id] : prefs.notify.filter((x) => x !== p.id))} />
                {p.name}
              </label>
            {/each}
          </div>
        </fieldset>
        <div class="grid gap-4 sm:grid-cols-2">
          <Field.Field>
            <Field.Label for="digest-hour">Morning email</Field.Label>
            <Select.Root type="single" bind:value={prefs.digest_hour} disabled={!s.can_change}>
              <Select.Trigger id="digest-hour" class="w-full">{prefs.digest_hour === "" ? "Off" : `At ${hours[Number(prefs.digest_hour)].label}`}</Select.Trigger>
              <Select.Content>
                <Select.Item value="">Off</Select.Item>
                {#each hours as h (h.value)}<Select.Item value={h.value}>At {h.label}</Select.Item>{/each}
              </Select.Content>
            </Select.Root>
            <Field.Description>Each person's follow-ups due that day or late, and leads going cold.</Field.Description>
          </Field.Field>
          <Field.Field data-invalid={!!errors.cold_after_days}>
            <Field.Label for="cold-days">Going cold after</Field.Label>
            <Input id="cold-days" type="number" min="0" max="365" bind:value={prefs.cold_after_days} disabled={!s.can_change} aria-invalid={!!errors.cold_after_days} />
            <Field.Description>Days with nobody in touch. 0 for never.</Field.Description>
            {#if errors.cold_after_days}<Field.Error>{errors.cold_after_days[0]}</Field.Error>{/if}
          </Field.Field>
        </div>
        {#if s.can_change}<div class="flex justify-end"><Button type="submit" disabled={busy}>Save</Button></div>{/if}
      </form>
    </Frame>
  {/if}
</SettingsLayout>

<Dialog.Root open={!!stage} onOpenChange={(v) => !v && (stage = null)}>
  <Dialog.Content class="sm:max-w-md">
    {#if stage}
      <form onsubmit={saveStage} class="flex flex-col gap-5">
        <Dialog.Header><Dialog.Title>{stage.id ? `Change ${stage.name}` : "Add a stage"}</Dialog.Title></Dialog.Header>
        <Field.Group>
          <Field.Field data-invalid={!!errors.name}>
            <Field.Label for="st-name">Name</Field.Label>
            <Input id="st-name" bind:value={stage.name} aria-invalid={!!errors.name} />
            {#if errors.name}<Field.Error>{errors.name[0]}</Field.Error>{/if}
          </Field.Field>
          <Field.Field>
            <Field.Label for="st-follow">Follow-up on arriving</Field.Label>
            <Input id="st-follow" bind:value={stage.follow_up} placeholder="Check the proposal reached them" />
          </Field.Field>
          <Field.Field data-invalid={!!errors.follow_up_days}>
            <Field.Label for="st-days">Due how many days on</Field.Label>
            <Input id="st-days" type="number" min="0" max="365" bind:value={stage.follow_up_days} />
            {#if errors.follow_up_days}<Field.Error>{errors.follow_up_days[0]}</Field.Error>{/if}
          </Field.Field>
        </Field.Group>
        <Dialog.Footer>
          <Button type="button" variant="outline" onclick={() => (stage = null)}>Cancel</Button>
          <Button type="submit" disabled={busy}>Save</Button>
        </Dialog.Footer>
      </form>
    {/if}
  </Dialog.Content>
</Dialog.Root>

<Dialog.Root open={!!template} onOpenChange={(v) => !v && (template = null)}>
  <Dialog.Content class="sm:max-w-xl">
    {#if template}
      <form onsubmit={saveTemplate} class="flex flex-col gap-5">
        <Dialog.Header>
          <Dialog.Title>{template.id ? `Change ${template.name}` : "Add a template"}</Dialog.Title>
          <Dialog.Description>{placeholders} are filled in. Leave … where someone should write.</Dialog.Description>
        </Dialog.Header>
        <Field.Group>
          <Field.Field data-invalid={!!errors.name}>
            <Field.Label for="tp-name">Name</Field.Label>
            <Input id="tp-name" bind:value={template.name} aria-invalid={!!errors.name} />
            {#if errors.name}<Field.Error>{errors.name[0]}</Field.Error>{/if}
          </Field.Field>
          <Field.Field data-invalid={!!errors.subject}>
            <Field.Label for="tp-subject">Subject</Field.Label>
            <Input id="tp-subject" bind:value={template.subject} aria-invalid={!!errors.subject} />
            {#if errors.subject}<Field.Error>{errors.subject[0]}</Field.Error>{/if}
          </Field.Field>
          <Field.Field>
            <Field.Label for="tp-body">Message</Field.Label>
            <Textarea id="tp-body" bind:value={template.body} rows={10} />
          </Field.Field>
        </Field.Group>
        <Dialog.Footer>
          <Button type="button" variant="outline" onclick={() => (template = null)}>Cancel</Button>
          <Button type="submit" disabled={busy}>Save</Button>
        </Dialog.Footer>
      </form>
    {/if}
  </Dialog.Content>
</Dialog.Root>

<Dialog.Root open={!!form} onOpenChange={(v) => !v && (form = null)}>
  <Dialog.Content class="sm:max-w-md">
    {#if form}
      <form onsubmit={saveForm} class="flex flex-col gap-5">
        <Dialog.Header><Dialog.Title>{form.id ? `Rename ${form.name}` : "Add a form"}</Dialog.Title></Dialog.Header>
        <Field.Field data-invalid={!!errors.name}>
          <Field.Label for="fm-name">Name</Field.Label>
          <Input id="fm-name" bind:value={form.name} placeholder="Contact form" aria-invalid={!!errors.name} />
          {#if errors.name}<Field.Error>{errors.name[0]}</Field.Error>{/if}
        </Field.Field>
        <Dialog.Footer>
          <Button type="button" variant="outline" onclick={() => (form = null)}>Cancel</Button>
          <Button type="submit" disabled={busy || !form.name.trim()}>Save</Button>
        </Dialog.Footer>
      </form>
    {/if}
  </Dialog.Content>
</Dialog.Root>
