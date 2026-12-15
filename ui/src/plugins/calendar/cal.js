// What the Calendar screens share: the plugin's routes, the days a view
// shows, and the words for its filters. Dates are YYYY-MM-DD strings, done
// in UTC so a day is always a day wherever the browser is.
import { session } from "$lib/session.svelte.js";
import { prefs } from "$lib/prefs.svelte.js";

export const X = "/x/calendar";

// The plugin's route, with a query: cx("/calendar", {from, to}).
export function cx(path, query = {}) {
  const q = new URLSearchParams(Object.entries(query).filter(([, v]) => v !== "" && v != null)).toString();
  return X + path + (q ? "?" + q : "");
}

const MS = 864e5;
export const parse = (s) => new Date(s + "T00:00:00Z");
export const ymd = (d) => d.toISOString().slice(0, 10);
export const addDays = (s, n) => ymd(new Date(parse(s).getTime() + n * MS));
export const isDay = (s) => /^\d{4}-\d{2}-\d{2}$/.test(s || "") && !isNaN(parse(s));
export const localToday = () => { const d = new Date(); return ymd(new Date(Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()))); };

// Weeks start on Monday.
export const weekStart = (s) => addDays(s, -((parse(s).getUTCDay() + 6) % 7));
export const weekend = (s) => [0, 6].includes(parse(s).getUTCDay());
export const days = (from, to) => { const out = []; for (let d = from; d <= to && out.length < 400; d = addDays(d, 1)) out.push(d); return out; };

export const VIEWS = [["month", "Month"], ["week", "Week"], ["team", "Team"], ["agenda", "Agenda"]];
export const AGENDA_DAYS = 28;

// The days a view shows around its anchor: a month in whole weeks, a week,
// or four weeks from the anchor.
export function range(view, anchor) {
  if (view === "week" || view === "team") return { from: weekStart(anchor), to: addDays(weekStart(anchor), 6) };
  if (view === "agenda") return { from: anchor, to: addDays(anchor, AGENDA_DAYS - 1) };
  const first = anchor.slice(0, 8) + "01";
  const next = parse(first); next.setUTCMonth(next.getUTCMonth() + 1);
  const last = addDays(ymd(next), -1);
  return { from: weekStart(first), to: addDays(weekStart(last), 6) };
}

// The anchor a step before or after.
export function shift(view, anchor, step) {
  if (view === "week" || view === "team") return addDays(anchor, 7 * step);
  if (view === "agenda") return addDays(anchor, AGENDA_DAYS * step);
  const d = parse(anchor.slice(0, 8) + "01"); d.setUTCMonth(d.getUTCMonth() + step);
  return ymd(d);
}

const f = (s, opts) => parse(s).toLocaleDateString(undefined, { timeZone: "UTC", ...opts });
export const short = (s) => f(s, { month: "short", day: "numeric" });
export const weekdayShort = (s) => f(s, { weekday: "short" });
export const dayTitle = (s, today = localToday()) =>
  f(s, { weekday: "long", month: "long", day: "numeric", ...(s.slice(0, 4) !== today.slice(0, 4) ? { year: "numeric" } : {}) });

// "December 2026", "Dec 14 – 20, 2026" or "Dec 28 – Jan 3, 2027".
export function title(view, anchor) {
  if (view === "month") return f(anchor, { month: "long", year: "numeric" });
  const { from, to } = range(view, anchor);
  const sameMonth = from.slice(0, 7) === to.slice(0, 7);
  return `${short(from)} – ${sameMonth ? Number(to.slice(8)) : short(to)}, ${to.slice(0, 4)}`;
}

// What the calendar can show, in the person's words.
export const shows = () => [
  { value: "all", label: "Everything" },
  { value: "open", label: `Open ${session.term("work", 2).toLowerCase()}` },
  { value: "overdue", label: "Overdue" },
  { value: "done", label: `Done ${session.term("work", 2).toLowerCase()}` },
  { value: "time_off", label: "Time off" },
  { value: "dates", label: "Dates" },
  { value: "closed", label: `Closed ${session.term("engagement", 2).toLowerCase()}` },
];

// How each person likes it laid out, kept in this browser: weekends shown,
// the day panel open, the drawer open.
export const layout = {
  get weekends() { return prefs.get("calendar:weekends", true); },
  set weekends(v) { prefs.set("calendar:weekends", v); },
  get panel() { return prefs.get("calendar:panel", true); },
  set panel(v) { prefs.set("calendar:panel", v); },
  get drawer() { return prefs.get("calendar:drawer", false); },
  set drawer(v) { prefs.set("calendar:drawer", v); },
};

// "Priya is out" or "Priya and Marcus are out".
export function clashText(names = []) {
  const list = names.length < 2 ? names.join("") : names.slice(0, -1).join(", ") + " and " + names.at(-1);
  return `${list} ${names.length === 1 ? "is" : "are"} out`;
}

// The filters the calendar's reads carry, from the address.
export const FILTERS = ["person", "client", "engagement", "show", "q"];
export function filterQuery(query) {
  const out = {};
  for (const k of FILTERS) out[k] = query.get(k) || "";
  return out;
}
