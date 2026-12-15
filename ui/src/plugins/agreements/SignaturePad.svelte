<script>
  // A box to draw a signature in, with a finger, pen or mouse. value is the
  // drawing as a PNG data URL, or "" while it's empty. Clear starts again.
  import { Button } from "$lib/components/ui/button/index.js";
  import Eraser from "@lucide/svelte/icons/eraser";

  let { value = $bindable(""), label = "Draw your signature" } = $props();
  let canvas = $state(), drawing = false, last = null;

  // Sized as it's first drawn on: it may start out in a hidden tab, with no
  // size at all.
  function fit() {
    const ratio = window.devicePixelRatio || 1;
    const { width, height } = canvas.getBoundingClientRect();
    if (canvas.width === Math.round(width * ratio) && canvas.height === Math.round(height * ratio)) return;
    canvas.width = Math.round(width * ratio);
    canvas.height = Math.round(height * ratio);
    const ctx = canvas.getContext("2d");
    ctx.scale(ratio, ratio);
    ctx.lineWidth = 2.2;
    ctx.lineCap = "round";
    ctx.lineJoin = "round";
    ctx.strokeStyle = "#1F2023";
  }

  const at = (e) => { const r = canvas.getBoundingClientRect(); return [e.clientX - r.left, e.clientY - r.top]; };

  function down(e) {
    if (!value) fit();
    canvas.setPointerCapture(e.pointerId);
    drawing = true;
    last = at(e);
    const ctx = canvas.getContext("2d");
    ctx.beginPath();
    ctx.arc(last[0], last[1], 1.1, 0, Math.PI * 2);
    ctx.fillStyle = "#1F2023";
    ctx.fill();
  }
  function move(e) {
    if (!drawing) return;
    const p = at(e), ctx = canvas.getContext("2d");
    ctx.beginPath();
    ctx.moveTo(last[0], last[1]);
    ctx.lineTo(p[0], p[1]);
    ctx.stroke();
    last = p;
  }
  function up() {
    if (!drawing) return;
    drawing = false;
    value = canvas.toDataURL("image/png");
  }
  function clear() {
    canvas.getContext("2d").clearRect(0, 0, canvas.width, canvas.height);
    value = "";
  }
</script>

<div class="flex flex-col gap-2">
  <canvas bind:this={canvas} aria-label={label}
    class="h-36 w-full touch-none rounded-lg border border-dashed bg-white" onpointerdown={down} onpointermove={move} onpointerup={up} onpointercancel={up}></canvas>
  <div class="flex items-center justify-between gap-2">
    <span class="text-muted-foreground text-xs">Draw inside the box.</span>
    <Button type="button" variant="ghost" size="sm" onclick={clear} disabled={!value}><Eraser />Clear</Button>
  </div>
</div>
