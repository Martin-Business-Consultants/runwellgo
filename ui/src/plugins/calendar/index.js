// Calendar (plugins/calendar): who's out, what's due and every date that
// matters. /calendar is the month, week, team view or agenda with the day
// picked open beside it; /calendar/time-off lists who's out;
// /calendar/subscribe makes the person's private link for their own
// calendar app; Settings › Calendar holds the workload limit, the Monday
// email and the holidays. Shown only while it's on.
import { addSettingsPage } from "$lib/settings-nav.js";
import { isOn } from "../../routes/plugins/extensions.svelte.js";
import CalendarPage from "./CalendarPage.svelte";
import TimeOffPage from "./TimeOffPage.svelte";
import SubscribePage from "./SubscribePage.svelte";
import CalendarSettings from "./CalendarSettings.svelte";

export const key = "calendar";
export const routes = [
  ["/calendar", CalendarPage],
  ["/calendar/time-off", TimeOffPage],
  ["/calendar/subscribe", SubscribePage],
  ["/settings/calendar", CalendarSettings],
];

export function setup() {
  addSettingsPage({ href: "/settings/calendar", label: "Calendar", group: "Workspace", perm: "manage_settings", order: 72, when: () => isOn(key) });
}
