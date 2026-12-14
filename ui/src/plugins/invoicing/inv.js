// What the Invoicing screens share: the plugin's routes, and how an
// invoice's status reads (a word and a color, never color alone).
export const X = "/x/invoicing";

// The plugin's route, with a query: iv("/invoices", {status: "draft"}).
export function iv(path, query = {}) {
  const q = new URLSearchParams(Object.entries(query).filter(([, v]) => v !== "" && v != null)).toString();
  return X + path + (q ? "?" + q : "");
}

// Each status as StatusBadge knows it: sent and partly paid live, overdue
// red, paid done, draft and void quiet.
const BADGE = { draft: "draft", open: "sent", partly_paid: "in_progress", overdue: "overdue", paid: "completed", void: "void", discarded: "void" };
export const badgeStatus = (status) => BADGE[status] || status;

// Cents from what someone typed ("1,200.50", "$80") or null when it isn't money.
export function toCents(text) {
  const s = String(text ?? "").replace(/[$,\s]/g, "");
  if (!/^-?\d*(\.\d{0,2})?$/.test(s) || s === "" || s === "." || s === "-") return null;
  return Math.round(parseFloat(s) * 100);
}

// Cents as a plain number to edit ("1200.50").
export const toAmount = (cents) => (cents == null ? "" : (cents / 100).toFixed(2));
