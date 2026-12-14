<script>
  // Which notifications someone also gets by email (notification_emails.go):
  // everything shows under the bell either way. Two cards, each switch saving
  // as it flips. On Your account (yours) and a person's page (for whoever
  // manages people). The core doesn't notify of client replies or requests
  // yet, so their kinds stay out of the list.
  import * as Card from "$lib/components/ui/card/index.js";
  import * as Field from "$lib/components/ui/field/index.js";
  import { Switch } from "$lib/components/ui/switch/index.js";
  import { patch } from "$lib/api.js";
  import { session } from "$lib/session.svelte.js";
  import { toast, toastError } from "$lib/toast.svelte.js";

  let { userId, values = $bindable(), you = true, name = "", email = "" } = $props();

  const work = $derived(session.term("work").toLowerCase());
  const engagements = $derived(session.term("engagement", 2).toLowerCase());
  // "a piece of work" while the word is a mass noun, else "a task".
  const aWork = $derived(session.term("work", 1) === session.term("work", 2) ? `a piece of ${work}` : `a ${work}`);

  const groups = $derived([
    {
      title: session.term("work", 2),
      description: `What happens to the ${session.term("work", 2).toLowerCase()} ${you ? "you’re" : "they’re"} on, never what ${you ? "you" : "they"} did ${you ? "yourself" : "themselves"}.`,
      choices: [
        ["task_assigned", `Put on ${aWork}`, `Someone makes ${you ? "you" : "them"} its lead, or adds ${you ? "you" : "them"} to it.`],
        ["task_completed", `${cap(aWork)} is done`, `${cap(aWork)} ${you ? "you’re" : "they’re"} on, or added, is marked done.`],
        ["task_changed", "Status or due date changes", `${cap(aWork)} ${you ? "you’re" : "they’re"} on moves to another status (blocked, in review…), or its due date moves.`],
        ["task_created", `New ${session.term("work", 2).toLowerCase()} on ${you ? "your" : "their"} ${session.term("engagement", 2).toLowerCase()}`, `Someone adds ${aWork} to one of ${you ? "your" : "their"} ${engagements}: one ${you ? "you" : "they"} started or ${you ? "have" : "has"} ${work} on.`],
      ],
    },
    {
      title: "Mentions",
      description: `What people ask of ${you ? "you" : "them"}.`,
      choices: [["mention", "Mentions", `Someone mentions ${you ? "you" : "them"} with @ in ${aWork} or a note.`]],
    },
  ]);

  function cap(s) { return s.charAt(0).toUpperCase() + s.slice(1); }

  async function set(kind, on) {
    const before = values[kind];
    values[kind] = on;
    try {
      const res = await patch(`/settings/people/${userId}/notifications`, { user: { [`email_${kind}`]: on } });
      values = res.notification_emails;
      toast(res.summary);
    } catch (e) {
      values[kind] = before;
      toastError(e);
    }
  }
</script>

<div class="flex flex-col gap-6">
  <p class="text-muted-foreground text-sm">
    Every notification shows under the bell. These choose which {you ? "you also get" : `${name} also gets`} by email{email ? `, at ${email}` : ""}.
  </p>
  {#each groups as group (group.title)}
    <Card.Root>
      <Card.Header>
        <Card.Title>{group.title}</Card.Title>
        <Card.Description>{group.description}</Card.Description>
      </Card.Header>
      <Card.Content class="flex flex-col gap-5">
        {#each group.choices as [kind, label, hint] (kind)}
          <Field.Field orientation="horizontal">
            <Field.Content>
              <Field.Label for={`email-${kind}`}>{label}</Field.Label>
              <Field.Description>{hint}</Field.Description>
            </Field.Content>
            <Switch id={`email-${kind}`} checked={values[kind]} onCheckedChange={(on) => set(kind, on)} />
          </Field.Field>
        {/each}
      </Card.Content>
    </Card.Root>
  {/each}
</div>
