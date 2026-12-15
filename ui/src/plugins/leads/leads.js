// What the Leads screens share: the plugin's routes, how a lead's state
// reads (a word and a color, never color alone), and money typed in.
export const X = "/x/leads";

// The plugin's route, with a query: ld("/leads", {show: "due"}).
export function ld(path, query = {}) {
  const q = new URLSearchParams(Object.entries(query).filter(([, v]) => v !== "" && v != null)).toString();
  return X + path + (q ? "?" + q : "");
}

// A lead's badge: what needs someone (overdue, going cold) red or loud,
// won done, lost quiet, else its stage.
export function badgeOf(lead) {
  if (lead.state === "won") return { status: "completed", label: "Won" };
  if (lead.state === "lost") return { status: "void", label: lead.lost_reason_label ? `Lost: ${lead.lost_reason_label.toLowerCase()}` : "Lost" };
  if (lead.attention === "overdue") return { status: "overdue", label: "Overdue" };
  if (lead.attention) return { status: "draft", label: lead.attention_label };
  return null;
}

export const kinds = [
  { value: "call", label: "Call" },
  { value: "email", label: "Email" },
  { value: "meeting", label: "Meeting" },
  { value: "note", label: "Note" },
];

// Cents from what someone typed ("5,000", "$80") or null when it isn't money.
export function toCents(text) {
  const s = String(text ?? "").replace(/[$,\s]/g, "");
  if (!/^\d*(\.\d{0,2})?$/.test(s) || s === "" || s === ".") return null;
  return Math.round(parseFloat(s) * 100);
}
export const toAmount = (cents) => (cents == null ? "" : String(cents / 100));
