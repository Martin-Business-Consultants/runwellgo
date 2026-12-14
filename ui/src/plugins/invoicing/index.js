// Invoicing (plugins/invoicing): invoices drafted from what clients agreed,
// reviewed and sent from Runwell, kept in QuickBooks. /invoices lists them
// (drafts first, with Send all), /invoices/:id reviews or shows one, an
// Invoices tab on each engagement and client, Settings › Invoicing for the
// QuickBooks connection, and /i/:token, the invoice a client opens from
// their email (open, no sign-in). Staff screens show only while it's on.
import { addTab } from "$lib/record-tabs.js";
import { addSettingsPage } from "$lib/settings-nav.js";
import { session } from "$lib/session.svelte.js";
import { isOn } from "../../routes/plugins/extensions.svelte.js";
import InvoicesPage from "./InvoicesPage.svelte";
import InvoicePage from "./InvoicePage.svelte";
import PublicInvoice from "./PublicInvoice.svelte";
import EngagementInvoices from "./EngagementInvoices.svelte";
import ClientInvoices from "./ClientInvoices.svelte";
import InvoicingSettings from "./InvoicingSettings.svelte";

export const key = "invoicing";
export const routes = [
  ["/invoices", InvoicesPage],
  ["/invoices/:id", InvoicePage],
  ["/settings/invoicing", InvoicingSettings],
];
export const publicRoutes = [["/i/:token", PublicInvoice]];

const allowed = () => isOn(key) && session.can("invoicing:manage");

export function setup() {
  addTab("Engagement", { key, label: () => "Invoices", component: EngagementInvoices, order: 80, when: allowed });
  addTab("Client", { key, label: () => "Invoices", component: ClientInvoices, order: 80, when: allowed });
  addSettingsPage({ href: "/settings/invoicing", label: "Invoicing", group: "Connections", perm: "manage_settings", order: 60, when: () => isOn(key) });
}
