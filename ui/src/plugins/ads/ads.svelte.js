// What the Ads screens share: the plugin's routes, how a month's state
// reads (a word and a color, never color alone), money typed in, and which
// pieces of work are tagged (the PPC marker on their Ads tab).
import { get } from "$lib/api.js";

export const X = "/x/ads";

// The plugin's route, with a query: ad("/statements", {period: "2026-11"}).
export function ad(path, query = {}) {
  const q = new URLSearchParams(Object.entries(query).filter(([, v]) => v !== "" && v != null)).toString();
  return X + path + (q ? "?" + q : "");
}

// Each state as StatusBadge knows it: a running month live, a drafted one
// done, final and skipped quiet; drafting live.
const BADGE = { running: "in_progress", final: "final", invoiced: "completed", skipped: "skipped" };
export const badgeStatus = (s) => (s.drafting ? "in_progress" : BADGE[s.state] || s.state);

export const STATES = [["running", "So far"], ["final", "Final"], ["invoiced", "Drafted"], ["skipped", "Skipped"]];

// Cents from what someone typed ("1,200.50", "$80"); "" for blank, null
// when it isn't money.
export function toCents(text) {
  const s = String(text ?? "").replace(/[$,\s]/g, "");
  if (s === "") return "";
  if (!/^\d*(\.\d{0,2})?$/.test(s) || s === ".") return null;
  return Math.round(parseFloat(s) * 100);
}

export const toAmount = (cents) => (cents == null ? "" : (cents / 100).toFixed(2));

// "2026-11" as "November 2026".
export function monthName(ym) {
  const [y, m] = String(ym).split("-").map(Number);
  return new Date(y, m - 1, 1).toLocaleDateString(undefined, { month: "long", year: "numeric" });
}

// Tagged work: {engagement id: "PPC" or "PPC, paused"}, read once and
// again after a tag changes.
// Asked for while a tab's count is drawn, so only the answer (later) is
// state.
export const tagged = $state({ map: null });
let loading = false;

export function loadTagged(force = false) {
  if (loading || (tagged.map && !force)) return;
  loading = true;
  get(ad("/tagged"), { quiet: true })
    .then((r) => (tagged.map = r.tagged || {}))
    .catch(() => (tagged.map = {}))
    .finally(() => (loading = false));
}
