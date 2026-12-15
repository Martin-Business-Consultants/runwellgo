// Media's own routes (plugins/media), and what its screens share: the kinds
// of file, the shelf (the sidebar's libraries and folders, kept between
// pages so moving between them doesn't flicker), dragging a file onto a
// folder, and uploading into one.
import { get, post } from "$lib/api.js";
import { session } from "$lib/session.svelte.js";
import { href } from "$lib/router.svelte.js";

export const key = "media";

// md("/libraries/3", {folder_id: 4}) → "/x/media/libraries/3?folder_id=4"
export const md = (path, query) => href("/x/media" + path, query);

export const kinds = [
  ["image", "Images"],
  ["video", "Videos"],
  ["audio", "Audio"],
  ["document", "Documents"],
  ["other", "Other"],
];

// The toolbar's view toggle says table or cards; the plugin keeps list or
// grid, remembered for each person.
export const toPlugin = (v) => (v === "cards" ? "grid" : v === "table" ? "list" : null);
export const fromPlugin = (v) => (v === "grid" ? "cards" : "table");

// The sidebar's libraries, kept between Media's pages.
export const shelf = $state({ libraries: null });
export async function loadShelf() {
  try { shelf.libraries = (await get(md("/shelf"), { quiet: true })).libraries; } catch { /* the page says what failed */ }
}

// A file dragged onto a folder: what's dragged is its id and library.
const TYPE = "application/x-runwell-media";
export function dragFile(e, file, clientId) {
  e.dataTransfer.setData(TYPE, JSON.stringify({ id: file.document_id, client: clientId }));
  e.dataTransfer.effectAllowed = "move";
}
export function dragged(e) {
  try { return JSON.parse(e.dataTransfer.getData(TYPE) || "null"); } catch { return null; }
}
export const carriesFile = (e) => [...(e.dataTransfer?.types || [])].includes(TYPE);

// move puts a file in a folder of its library (null: the top).
export const move = (id, folderId) => post(md(`/documents/${id}/move`), { folder_id: folderId || null });

// upload sends one file through the core's own upload (so the install's
// upload limit holds, not a plugin call's), onto the client, internal; then
// into the folder. progress(0–100) follows it.
export function upload(file, clientId, folderId, progress) {
  return new Promise((resolve, reject) => {
    const form = new FormData();
    form.append("record", `Client:${clientId}`);
    form.append("files", file);
    const xhr = new XMLHttpRequest();
    xhr.open("POST", "/api/documents");
    xhr.setRequestHeader("X-CSRF-Token", session.csrf);
    xhr.setRequestHeader("Accept", "application/json");
    xhr.upload.onprogress = (e) => { if (e.lengthComputable) progress?.(Math.round((e.loaded / e.total) * 100)); };
    xhr.onload = async () => {
      let body = {};
      try { body = JSON.parse(xhr.responseText || "{}"); } catch { /* not JSON */ }
      if (xhr.status < 200 || xhr.status >= 300) return reject(new Error(body.message || body.summary || `The upload failed (${xhr.status}).`));
      try {
        if (folderId) for (const d of body.documents || []) await move(d.id, folderId);
        resolve(body.documents || []);
      } catch (e) { reject(e); }
    };
    xhr.onerror = () => reject(new Error("The upload failed: the connection dropped."));
    xhr.send(form);
  });
}

// fileURL is where the app reads a file: inline to show it, else a download.
export const fileURL = (f, inline = false) => `/api/documents/${f.document_id}/file${inline ? "?disposition=inline" : ""}`;
