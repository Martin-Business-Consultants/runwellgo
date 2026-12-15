<script>
  // Subscribe (/calendar/subscribe): a private link that puts your work due,
  // who's out and the dates that matter into Google Calendar, Apple
  // Calendar or Outlook. The link is shown once, when it's made; reset it
  // if it got out, or turn it off.
  import * as Card from "$lib/components/ui/card/index.js";
  import * as Alert from "$lib/components/ui/alert/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Skeleton } from "$lib/components/ui/skeleton/index.js";
  import CopyButton from "$lib/components/CopyButton.svelte";
  import { get, post, del } from "$lib/api.js";
  import { page } from "$lib/page.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";
  import { confirm } from "$lib/confirm.svelte.js";
  import { timeAgo } from "$lib/format.js";
  import { cx } from "./cal.js";

  page.set("Subscribe", [{ label: "Calendar", href: "/calendar" }]);

  let feed = $state(null), url = $state(""), busy = $state(false);
  get(cx("/subscribe")).then((r) => (feed = r.feed)).catch(toastError);

  async function make() {
    if (feed?.on && !(await confirm({ title: "Reset your calendar link?", message: "The old link stops working at once. Calendars subscribed to it need the new one.", confirmLabel: "Reset link" }))) return;
    busy = true;
    try { const r = await post(cx("/subscribe")); feed = r.feed; url = r.url; toast(r.summary); } catch (e) { toastError(e); }
    busy = false;
  }

  async function stop() {
    if (!(await confirm({ title: "Turn off your calendar link?", message: "Calendars subscribed to it stop updating. You can make a new one any time.", confirmLabel: "Turn off", destructive: true }))) return;
    try { const r = await del(cx("/subscribe")); feed = r.feed; url = ""; toast(r.summary); } catch (e) { toastError(e); }
  }
</script>

<div class="flex max-w-2xl flex-col gap-4">
  <h1 class="text-2xl font-semibold tracking-tight">Subscribe in your calendar app</h1>
  <Card.Root>
    <Card.Header>
      <Card.Title>Your calendar link</Card.Title>
      <Card.Description>Your work due, who’s out and the dates that matter, in Google Calendar, Apple Calendar or Outlook. Your calendar app checks it every few hours.</Card.Description>
    </Card.Header>
    <Card.Content class="flex flex-col gap-4">
      {#if !feed}
        <Skeleton class="h-10 w-full" />
      {:else if url}
        <Alert.Root>
          <Alert.Title>Copy it now: it’s shown only once.</Alert.Title>
          <Alert.Description>Anyone with this link can read your calendar, so keep it to yourself.</Alert.Description>
        </Alert.Root>
        <div class="flex items-center gap-2">
          <Input readonly value={url} aria-label="Your calendar link" class="font-mono text-xs" onfocus={(e) => e.currentTarget.select()} />
          <CopyButton text={url} />
        </div>
        <ul class="text-muted-foreground list-disc ps-5 text-sm">
          <li>Google Calendar: Other calendars, +, From URL, and paste it.</li>
          <li>Apple Calendar: File, New Calendar Subscription, and paste it.</li>
          <li>Outlook: Add calendar, Subscribe from web, and paste it.</li>
        </ul>
      {:else if feed.on}
        <p class="text-sm">Your link is on{#if feed.last_fetched_at}; your calendar app last read it {timeAgo(feed.last_fetched_at)}{:else}; no calendar app has read it yet{/if}. It was shown once, when it was made: reset it for a new one.</p>
      {:else}
        <p class="text-muted-foreground text-sm">You have no link yet.</p>
      {/if}
    </Card.Content>
    {#if feed}
      <Card.Footer class="flex flex-wrap gap-2">
        <Button onclick={make} disabled={busy}>{feed.on ? "Reset link" : "Make my link"}</Button>
        {#if feed.on}<Button variant="outline" onclick={stop}>Turn off</Button>{/if}
      </Card.Footer>
    {/if}
  </Card.Root>
</div>
