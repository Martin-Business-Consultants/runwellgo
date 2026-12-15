// What the Agreements screens share: the plugin's routes, how a document's
// state reads (a word and a color, never color alone) and money typed in.
export const X = "/x/agreements";

// The plugin's route, with a query: ag("/documents", {state: "draft"}).
export function ag(path, query = {}) {
  const q = new URLSearchParams(Object.entries(query).filter(([, v]) => v !== "" && v != null)).toString();
  return X + path + (q ? "?" + q : "");
}

// Each state as StatusBadge knows it: awaiting and sent live, declined red,
// signed done, draft and withdrawn quiet.
const BADGE = { draft: "draft", awaiting: "sent", sent: "sent", signed: "completed", declined: "declined", withdrawn: "void" };
export const badgeStatus = (state) => BADGE[state] || state;

export const cadences = [["", "One price"], ["weekly", "Each week"], ["monthly", "Each month"], ["quarterly", "Each quarter"]];

// Cents from what someone typed ("1,200.50", "$80"); null when it isn't money.
export function toCents(text) {
  const s = String(text ?? "").replace(/[$,\s]/g, "");
  if (!/^\d*(\.\d{0,2})?$/.test(s) || s === "" || s === ".") return null;
  return Math.round(parseFloat(s) * 100);
}

// Cents as a plain number to edit ("1200.50").
export const toAmount = (cents) => (cents == null ? "" : (cents / 100).toFixed(2));

// The placeholders a template may hold, to click into the editor.
export const placeholders = ["client", "work", "contact", "today", "business", "description", "sections"];
