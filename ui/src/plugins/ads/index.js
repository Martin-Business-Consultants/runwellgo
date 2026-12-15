// Ads (plugins/ads): ad services tagged PPC and linked to LuminAds, with
// what each costs this month so far. /ads lists every service's month
// (owners see the totals), an Ads tab on each engagement tags it and shows
// its months (marked PPC once tagged), and Settings › Ads holds the default
// fee, the run day and the LuminAds connection. Each final month's fee is
// drafted in Invoicing. Staff screens show only while it's on.
import { addTab } from "$lib/record-tabs.js";
import { addSettingsPage } from "$lib/settings-nav.js";
import { session } from "$lib/session.svelte.js";
import { isOn } from "../../routes/plugins/extensions.svelte.js";
import AdsPage from "./AdsPage.svelte";
import AdsSettings from "./AdsSettings.svelte";
import EngagementAds from "./EngagementAds.svelte";
import { tagged, loadTagged } from "./ads.svelte.js";

export const key = "ads";
export const routes = [
  ["/ads", AdsPage],
  ["/settings/ads", AdsSettings],
];

const allowed = () => isOn(key) && session.can("ads:manage_ads");

// The tab's marker: "PPC" beside "Ads" on tagged work (the core's tab
// count, which shows a word as well as a number).
function marker(record) {
  loadTagged();
  return tagged.map?.[record.id] || null;
}

export function setup() {
  addTab("Engagement", { key, label: () => "Ads", count: marker, component: EngagementAds, order: 85, when: allowed });
  addSettingsPage({ href: "/settings/ads", label: "Ads", group: "Connections", perm: "manage_settings", order: 70, when: () => isOn(key) });
}
