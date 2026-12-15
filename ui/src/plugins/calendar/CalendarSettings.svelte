<script>
  // Settings › Calendar: how much open work due on one day is too much for
  // one person, the Monday "your week" email, and the holidays: a public
  // holiday calendar to follow (read nightly) and days off added by hand.
  import SettingsLayout from "$lib/layout/SettingsLayout.svelte";
  import * as Field from "$lib/components/ui/field/index.js";
  import * as Table from "$lib/components/ui/table/index.js";
  import * as Alert from "$lib/components/ui/alert/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Switch } from "$lib/components/ui/switch/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import Trash from "@lucide/svelte/icons/trash-2";
  import TriangleAlert from "@lucide/svelte/icons/triangle-alert";
  import Frame from "$lib/components/Frame.svelte";
  import EmptyState from "$lib/components/EmptyState.svelte";
  import DatePicker from "$lib/components/DatePicker.svelte";
  import { get, patch, post, del } from "$lib/api.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { confirm } from "$lib/confirm.svelte.js";
  import { date as longDate, timeAgo } from "$lib/format.js";
  import { cx } from "./cal.js";

  let data = $state(null), form = $state({}), errors = $state({}), busy = $state(false);
  let holiday = $state({ date: "", name: "" }), holidayErrors = $state({});

  function fill(d) {
    data = d;
    form = { workload_limit: String(d.workload_limit), look_ahead: d.look_ahead, holidays_url: d.holidays_url || "" };
  }
  const load = () => get(cx("/settings")).then(fill).catch(toastError);
  load();

  async function save(e) {
    e.preventDefault();
    busy = true;
    errors = {};
    try {
      const r = await patch(cx("/settings"), { setting: { workload_limit: Number(form.workload_limit) || form.workload_limit, look_ahead: form.look_ahead, holidays_url: form.holidays_url.trim() } });
      fill(r);
      toast(r.summary);
      // The holiday calendar is read in the background: look again shortly.
      if (r.summary.includes("reading")) setTimeout(load, 4000);
    } catch (err) { errors = err.errors || {}; if (!Object.keys(errors).length) toastError(err); }
    busy = false;
  }

  async function addHoliday(e) {
    e.preventDefault();
    holidayErrors = {};
    try {
      toast((await post(cx("/holidays"), { holiday })).summary);
      holiday = { date: "", name: "" };
      load();
    } catch (err) { holidayErrors = err.errors || {}; if (!Object.keys(holidayErrors).length) toastError(err); }
  }

  async function removeHoliday(h) {
    if (!(await confirm({ title: `Remove ${h.name}?`, message: `${longDate(h.date)} stops being a day off for everyone.`, confirmLabel: "Remove", destructive: true }))) return;
    try { toast((await del(cx(`/holidays/${h.id}`))).summary); load(); } catch (e) { toastError(e); }
  }
</script>

<SettingsLayout title="Calendar" description="When a day is too full, the Monday email, and the days everyone has off.">
  {#if !data}
    <Skeleton class="h-64 w-full" />
  {:else}
    <form onsubmit={save}>
      <Frame title="Workload and email">
        <Field.Group>
          <Field.Field data-invalid={!!errors.workload_limit}>
            <Field.Label for="cal-limit">Workload limit</Field.Label>
            <div class="w-28"><Input id="cal-limit" type="number" min="1" max="50" class="tabular-nums" bind:value={form.workload_limit} aria-invalid={!!errors.workload_limit} /></div>
            <Field.Description>Open work due on one day, for one person, before the calendar flags the day as overloaded.</Field.Description>
            {#if errors.workload_limit}<Field.Error>Workload limit {errors.workload_limit[0]}</Field.Error>{/if}
          </Field.Field>
          <Field.Field orientation="horizontal">
            <Switch id="cal-look" bind:checked={form.look_ahead} />
            <Field.Content>
              <Field.Label for="cal-look">Monday email</Field.Label>
              <Field.Description>Each Monday morning, everyone gets their week: what’s due, what’s due on a day they’re out, and who’s away.</Field.Description>
            </Field.Content>
          </Field.Field>
          <Field.Field data-invalid={!!errors.holidays_url}>
            <Field.Label for="cal-url">Holiday calendar</Field.Label>
            <Input id="cal-url" type="url" placeholder="https://calendar.google.com/calendar/ical/…/public/basic.ics" bind:value={form.holidays_url} aria-invalid={!!errors.holidays_url} />
            <Field.Description>A public calendar of holidays (an .ics link) to follow. Read now and each night; its days are days off for everyone.</Field.Description>
            {#if errors.holidays_url}<Field.Error>Holiday calendar {errors.holidays_url[0]}</Field.Error>{/if}
          </Field.Field>
          {#if data.holidays_error}
            <Alert.Root variant="destructive">
              <TriangleAlert />
              <Alert.Title>The holiday calendar couldn’t be read.</Alert.Title>
              <Alert.Description>{data.holidays_error} Check the link, then save it again.</Alert.Description>
            </Alert.Root>
          {:else if data.holidays_url && data.holidays_synced_at}
            <p class="text-muted-foreground text-sm">Read {timeAgo(data.holidays_synced_at)}.</p>
          {/if}
        </Field.Group>
        {#snippet footer()}
          <div class="flex justify-end"><Button type="submit" disabled={busy}>Save</Button></div>
        {/snippet}
      </Frame>
    </form>

    <Frame title="Holidays" description="Days off for everyone from today on. Work due on one is flagged." bare>
      <form onsubmit={addHoliday} class="flex flex-wrap items-start gap-2 px-1 pb-2">
        <Field.Field class="w-44" data-invalid={!!holidayErrors.date}>
          <Field.Label for="hol-date" class="sr-only">Date</Field.Label>
          <DatePicker id="hol-date" bind:value={holiday.date} invalid={!!holidayErrors.date} />
          {#if holidayErrors.date}<Field.Error>Date {holidayErrors.date[0]}</Field.Error>{/if}
        </Field.Field>
        <Field.Field class="min-w-40 flex-1" data-invalid={!!holidayErrors.name}>
          <Field.Label for="hol-name" class="sr-only">Name</Field.Label>
          <Input id="hol-name" placeholder="Name, like Founders’ Day" maxlength={80} bind:value={holiday.name} aria-invalid={!!holidayErrors.name} />
          {#if holidayErrors.name}<Field.Error>Name {holidayErrors.name[0]}</Field.Error>{/if}
        </Field.Field>
        <Button type="submit" variant="outline">Add holiday</Button>
      </form>
      {#if data.holidays.length}
        <Table.Root>
          <Table.Header>
            <Table.Row>
              <Table.Head>Date</Table.Head>
              <Table.Head>Name</Table.Head>
              <Table.Head class="hidden sm:table-cell">From</Table.Head>
              <Table.Head><span class="sr-only">Actions</span></Table.Head>
            </Table.Row>
          </Table.Header>
          <Table.Body>
            {#each data.holidays as h (h.id)}
              <Table.Row>
                <Table.Cell class="tabular-nums">{longDate(h.date)}</Table.Cell>
                <Table.Cell>{h.name}</Table.Cell>
                <Table.Cell class="text-muted-foreground hidden sm:table-cell">{h.source === "feed" ? "Holiday calendar" : "Added by hand"}</Table.Cell>
                <Table.Cell class="text-right">
                  {#if h.source !== "feed"}
                    <Button variant="ghost" size="icon-sm" aria-label={`Remove ${h.name}`} onclick={() => removeHoliday(h)}><Trash /></Button>
                  {/if}
                </Table.Cell>
              </Table.Row>
            {/each}
          </Table.Body>
        </Table.Root>
      {:else}
        <EmptyState variant="inline" icon="calendar" title="No holidays coming up."
          description="Add a day off for everyone above, or follow a public holiday calendar." />
      {/if}
    </Frame>
  {/if}
</SettingsLayout>
