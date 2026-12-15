// Agreements (plugins/agreements): proposals, contracts, work orders and
// letters, written from templates in a look of your own, sent with a PDF and
// a link to sign, and, once signed on a piece of work, its approval at the
// price it gives. /agreements lists them, /agreements/:id writes or shows
// one, a Proposals tab on each client and engagement, Settings › Proposals
// for the templates and looks, and /agreements/sign/:token, the page a
// client opens from their email (open, no sign-in). Staff screens show only
// while it's on.
import { addTab } from "$lib/record-tabs.js";
import { addSettingsPage } from "$lib/settings-nav.js";
import { isOn } from "../../routes/plugins/extensions.svelte.js";
import AgreementsPage from "./AgreementsPage.svelte";
import AgreementPage from "./AgreementPage.svelte";
import AgreementsSettings from "./AgreementsSettings.svelte";
import TemplatePage from "./TemplatePage.svelte";
import RecordAgreements from "./RecordAgreements.svelte";
import SignPage from "./SignPage.svelte";

export const key = "agreements";
export const routes = [
  ["/agreements", AgreementsPage],
  ["/agreements/:id", AgreementPage],
  ["/settings/agreements", AgreementsSettings],
  ["/settings/agreements/templates/:id", TemplatePage],
];
export const publicRoutes = [["/agreements/sign/:token", SignPage]];

export function setup() {
  addTab("Engagement", { key, label: () => "Proposals", component: RecordAgreements, order: 70, when: () => isOn(key) });
  addTab("Client", { key, label: () => "Proposals", component: RecordAgreements, order: 70, when: () => isOn(key) });
  addSettingsPage({ href: "/settings/agreements", label: "Proposals", group: "Workspace", perm: "agreements:manage_templates", order: 70, when: () => isOn(key) });
}
