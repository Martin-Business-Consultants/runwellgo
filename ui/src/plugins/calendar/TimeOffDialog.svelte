<script>
  // Add or change time off: who (you, or anyone if you may manage time
  // off), the days, half of one day, and a note only they and whoever
  // manages time off read. open it with a day ({date}) or a time off to
  // change ({timeOff, person}); saved() hears what was saved.
  import * as Dialog from "$lib/components/ui/dialog/index.js";
  import * as Field from "$lib/components/ui/field/index.js";
  import * as Select from "$lib/components/ui/select/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Switch } from "$lib/components/ui/switch/index.js";
  import { Textarea } from "$lib/components/ui/textarea/index.js";
  import DatePicker from "$lib/components/DatePicker.svelte";
  import { post, patch } from "$lib/api.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { cx } from "./cal.js";

  let { open = $bindable(false), start = null, options = null, saved = () => {} } = $props();

  let form = $state({ user_id: "", starts_on: "", ends_on: "", half_day: false, note: "" });
  let editing = $state(null), errors = $state({}), busy = $state(false);

  // A new start fills the form: a day to add on, or the time off to change.
  $effect(() => {
    if (!open || !start) return;
    errors = {};
    if (start.timeOff) {
      const t = start.timeOff;
      editing = t;
      form = { user_id: String(start.person?.id ?? ""), starts_on: t.starts_on, ends_on: t.ends_on, half_day: t.half_day, note: t.note || "" };
    } else {
      editing = null;
      form = { user_id: String(options?.me ?? ""), starts_on: start.date || "", ends_on: start.date || "", half_day: false, note: "" };
    }
  });

  const people = $derived(options?.can_manage_time_off ? options.people : (options?.people || []).filter((p) => p.id === options?.me));
  const who = $derived(people.find((p) => String(p.id) === form.user_id)?.name || "Choose someone");

  async function save(e) {
    e.preventDefault();
    busy = true;
    errors = {};
    const body = { starts_on: form.starts_on, ends_on: form.half_day ? form.starts_on : form.ends_on || form.starts_on, half_day: form.half_day, note: form.note };
    try {
      const r = editing
        ? await patch(cx(`/time-off/${editing.id}`), { time_off: body })
        : await post(cx("/time-off"), { time_off: { ...body, user_id: form.user_id } });
      toast(r.summary);
      open = false;
      saved(r.time_off);
    } catch (err) {
      errors = err.errors || {};
      if (!Object.keys(errors).length) toastError(err);
    }
    busy = false;
  }
</script>

<Dialog.Root bind:open>
  <Dialog.Content class="sm:max-w-md">
    <form onsubmit={save} class="flex flex-col gap-6">
      <Dialog.Header>
        <Dialog.Title>{editing ? "Change time off" : "Add time off"}</Dialog.Title>
        <Dialog.Description>It says who’s away; there’s nothing to approve. Work due while they’re out is flagged.</Dialog.Description>
      </Dialog.Header>
      <Field.Group>
        {#if !editing && people.length > 1}
          <Field.Field data-invalid={!!errors.user}>
            <Field.Label for="off-who">Who</Field.Label>
            <Select.Root type="single" bind:value={form.user_id}>
              <Select.Trigger id="off-who" class="w-full">{who}</Select.Trigger>
              <Select.Content>{#each people as p (p.id)}<Select.Item value={String(p.id)}>{p.name}</Select.Item>{/each}</Select.Content>
            </Select.Root>
            {#if errors.user}<Field.Error>Who {errors.user[0]}</Field.Error>{/if}
          </Field.Field>
        {/if}
        <div class="grid gap-4 sm:grid-cols-2">
          <Field.Field data-invalid={!!errors.starts_on}>
            <Field.Label for="off-start">{form.half_day ? "Day" : "From"}</Field.Label>
            <DatePicker id="off-start" bind:value={form.starts_on} clearable={false} invalid={!!errors.starts_on}
              onchange={(v) => { if (!form.ends_on || form.ends_on < v) form.ends_on = v; }} />
            {#if errors.starts_on}<Field.Error>From {errors.starts_on[0]}</Field.Error>{/if}
          </Field.Field>
          {#if !form.half_day}
            <Field.Field data-invalid={!!errors.ends_on}>
              <Field.Label for="off-end">To</Field.Label>
              <DatePicker id="off-end" bind:value={form.ends_on} clearable={false} invalid={!!errors.ends_on} />
              {#if errors.ends_on}<Field.Error>To {errors.ends_on[0]}</Field.Error>{/if}
            </Field.Field>
          {/if}
        </div>
        <Field.Field orientation="horizontal" data-invalid={!!errors.half_day}>
          <Switch id="off-half" bind:checked={form.half_day} />
          <Field.Label for="off-half">Half a day</Field.Label>
          {#if errors.half_day}<Field.Error>Half a day {errors.half_day[0]}</Field.Error>{/if}
        </Field.Field>
        <Field.Field data-invalid={!!errors.note}>
          <Field.Label for="off-note">Note</Field.Label>
          <Textarea id="off-note" rows={2} maxlength={200} bind:value={form.note} placeholder="Optional" />
          <Field.Description>Only they and whoever manages time off see it.</Field.Description>
          {#if errors.note}<Field.Error>Note {errors.note[0]}</Field.Error>{/if}
        </Field.Field>
      </Field.Group>
      <Dialog.Footer>
        <Dialog.Close>{#snippet child({ props })}<Button {...props} type="button" variant="outline">Cancel</Button>{/snippet}</Dialog.Close>
        <Button type="submit" disabled={busy || !form.starts_on}>{editing ? "Save" : "Add time off"}</Button>
      </Dialog.Footer>
    </form>
  </Dialog.Content>
</Dialog.Root>
