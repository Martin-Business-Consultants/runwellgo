<script>
  // A document as the client reads it, in its look: the layout (classic,
  // modern or minimal), accent, font, where the logo sits, the line under
  // it and the foot; then its words, the price, and lines to sign on (or
  // the signature once signed). The look's own CSS sits in a style element
  // scoped to the look's class, so it never reaches the rest of the app.
  // heading is the title's tag: h1 where the paper is the page, h2 inside one.
  //   doc: {title, kind_label, html, price, style, brand, date, for, signature, signature_required, client}
  let { doc, html = undefined, heading = "h1" } = $props();
  const s = $derived(doc.style || {});
  const layout = $derived(s.layout || "classic");
  const align = $derived(s.logo_position === "center" ? "text-center" : s.logo_position === "right" ? "text-right" : "text-left");
  const forLine = $derived(doc.for || [doc.client?.name, doc.work?.title].filter(Boolean).join(" · "));
  const body = $derived(html ?? doc.html ?? "");
</script>

<svelte:element this={"style"}>{s.stylesheet || ""}</svelte:element>
<article
  class={["agreements-paper bg-white text-[#1F2023] shadow-xs/5 relative overflow-hidden rounded-xl border px-6 py-10 sm:px-14 sm:py-14 print:rounded-none print:border-0 print:px-0 print:shadow-none",
    s.font === "serif" ? "font-serif" : "font-sans", s.css_class]}
  style={`--agreements-accent: ${s.accent_color || "#3b47c4"}`}
  data-layout={layout}
>
  {#if layout === "modern"}<div class="absolute inset-x-0 top-0 h-2.5 bg-(--agreements-accent)"></div>{/if}

  <header class={["flex flex-col", align]}>
    {#if doc.brand?.logo_url}
      <img src={doc.brand.logo_url} alt={doc.brand.name} class={["max-h-11 max-w-44 object-contain", s.logo_position === "center" ? "self-center" : s.logo_position === "right" ? "self-end" : "self-start"]} />
    {:else}
      <p class="text-base font-bold">{doc.brand?.name}</p>
    {/if}
    {#if s.header_text}<p class="mt-1 text-xs whitespace-pre-line text-[#6B6E76]">{s.header_text}</p>{/if}
  </header>

  {#if layout === "modern"}
    <p class="mt-8 text-xs font-bold text-(--agreements-accent)">{doc.kind_label}</p>
    <svelte:element this={heading} class="mt-1 text-3xl leading-tight font-bold tracking-tight text-balance">{doc.title}</svelte:element>
    <dl class="mt-5 grid grid-cols-2 gap-4 text-sm">
      <div><dt class="text-xs text-[#6B6E76]">Prepared for</dt><dd>{forLine}</dd></div>
      <div><dt class="text-xs text-[#6B6E76]">Date</dt><dd class="tabular-nums">{doc.date || "Draft"}</dd></div>
    </dl>
  {:else if layout === "minimal"}
    <div class={["mt-10", s.logo_position === "center" ? "text-center" : ""]}>
      <svelte:element this={heading} class="text-2xl leading-tight font-normal text-balance">{doc.title}</svelte:element>
      <p class="mt-1 text-xs text-[#6B6E76]">{[forLine, doc.date].filter(Boolean).join(" · ")}</p>
    </div>
  {:else}
    <p class="mt-6 text-xs text-[#6B6E76]">{forLine}</p>
    <svelte:element this={heading} class="mt-1 text-2xl leading-tight font-bold tracking-tight text-balance">{doc.title}</svelte:element>
    {#if doc.date}<p class="text-xs text-[#6B6E76]">Sent {doc.date}</p>{/if}
    <hr class="mt-3 border-[#D9DADE]" />
  {/if}

  <div class="agreements-body mt-8">{@html body}</div>

  {#if doc.price}
    <section class="mt-8 border-t border-[#D9DADE] pt-5 break-inside-avoid" aria-label="Investment">
      <h2 class="agreements-heading text-base font-bold">Investment</h2>
      <p class="mt-1 text-2xl font-bold tabular-nums text-(--agreements-accent)">
        {doc.price.amount}{#if doc.price.cadence} <span class="text-base font-semibold">{({ weekly: "a week", monthly: "a month", quarterly: "a quarter" })[doc.price.cadence]}</span>{/if}
      </p>
      <p class="mt-1 text-sm text-[#6B6E76]">
        {#if doc.price.cadence}Billed {({ weekly: "each week", monthly: "each month", quarterly: "each quarter" })[doc.price.cadence]}, starting once this is signed.
        {:else if doc.price.deposit_percent >= 100}Due in full on signing.
        {:else if doc.price.deposit_percent > 0}A {doc.price.deposit_percent}% deposit ({doc.price.deposit}) is due on signing; the balance when the work is done.
        {:else}One price for the work described above.{/if}
      </p>
    </section>
  {/if}

  {#if doc.signature}
    <section class="mt-8 border-t border-[#D9DADE] pt-5 break-inside-avoid" aria-label="Signature">
      <h2 class="text-base font-bold">Signed</h2>
      {#if doc.signature.image}
        <img src={doc.signature.image} alt={`${doc.signature.name}’s signature`} class="mt-2 max-h-20 max-w-60" />
        <p class="text-sm">{doc.signature.name}</p>
      {:else}
        <p class="mt-1 font-serif text-2xl italic">{doc.signature.name}</p>
      {/if}
      <p class="mt-1 text-xs text-[#6B6E76]">Signed {doc.signature.at_text}{#if doc.signature.method === "recorded"}, recorded by {doc.signature.recorded_by || "the team"}: {doc.signature.note}{/if}</p>
      {#if doc.sent_digest}<p class="mt-0.5 text-xs break-all text-[#6B6E76]">Document fingerprint (SHA-256): {doc.sent_digest}</p>{/if}
    </section>
  {:else if doc.signature_required}
    <section class="mt-10 break-inside-avoid" aria-label="Signature lines">
      <p class="text-sm font-bold">Signed for {doc.client?.name}</p>
      <div class="mt-10 grid grid-cols-3 gap-5 text-xs text-[#6B6E76]">
        {#each ["Signature", "Name", "Date"] as label (label)}<div class="border-t border-[#D9DADE] pt-1">{label}</div>{/each}
      </div>
    </section>
  {/if}

  {#if s.footer_text}<footer class="mt-12 text-xs text-[#6B6E76]">{s.footer_text}</footer>{/if}
</article>
