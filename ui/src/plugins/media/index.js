// Media (plugins/media): a library of each client's files, in folders.
// /media shows every file across the libraries, /media/clients/:id one
// library folder by folder (each with the sidebar of libraries and folders,
// and a file's sheet at ?file=); a Media tab on each client; and, in the
// portal, Documents: what's shared with the client, in their folders (the
// portal_nav link and the page each ask the plugin's portal route).
import { addTab } from "$lib/record-tabs.js";
import { addSlot } from "$lib/plugin-slots.js";
import { isOn } from "../../routes/plugins/extensions.svelte.js";
import MediaPage from "./MediaPage.svelte";
import ClientMedia from "./ClientMedia.svelte";
import PortalLibrary from "./PortalLibrary.svelte";
import PortalNavLink from "./PortalNavLink.svelte";

export const key = "media";
export const routes = [
  ["/media", MediaPage],
  ["/media/clients/:id", MediaPage],
];
export const publicRoutes = [["/portal/library", PortalLibrary]];

export function setup() {
  addTab("Client", { key, label: () => "Media", component: ClientMedia, order: 85, when: () => isOn(key) });
  addSlot("portal_nav", { key, component: PortalNavLink });
}
