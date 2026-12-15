// Leads (plugins/leads): the people who might become clients, from a
// website's form or a call, each with a stage, someone on it and its next
// follow-up. /leads lists them (or shows the open ones on a board by
// stage), /leads/:id works one (log a call, email them, move it on, win or
// lose it), Settings › Leads keeps the stages, email templates and forms.
import { addSettingsPage } from "$lib/settings-nav.js";
import { isOn } from "../../routes/plugins/extensions.svelte.js";
import LeadsPage from "./LeadsPage.svelte";
import LeadPage from "./LeadPage.svelte";
import LeadsSettings from "./LeadsSettings.svelte";

export const key = "leads";
export const routes = [
  ["/leads", LeadsPage],
  ["/leads/:id", LeadPage],
  ["/settings/leads", LeadsSettings],
];

export function setup() {
  addSettingsPage({ href: "/settings/leads", label: "Leads", group: "Workspace", perm: "leads:settings", order: 65, when: () => isOn(key) });
}
