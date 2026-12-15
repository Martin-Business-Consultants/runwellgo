package media

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// fileLimit is the most files the Media page draws at once: a search or a
// kind narrows the rest.
const fileLimit = 120

// ---- how things are answered ------------------------------------------------------

// agentRef is a record's agent ref: type, id, record, display_name, url.
func agentRef(r map[string]any) map[string]any {
	if r == nil {
		return nil
	}
	out := map[string]any{}
	for _, k := range []string{"type", "id", "record", "ref", "display_name", "url", "path"} {
		if v, ok := r[k]; ok {
			out[k] = v
		}
	}
	return out
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// extension is a file name's extension, without its dot: "pdf".
func extension(name string) string {
	if i := strings.LastIndex(name, "."); i > 0 && i < len(name)-1 {
		return strings.ToLower(name[i+1:])
	}
	return ""
}

// origin is where a file is kept, when it isn't on the client itself:
// "On Website rebuild".
func origin(f *File, t terms) string {
	kept, _ := f.Rec["kept_on"].(map[string]any)
	eng, _ := f.Rec["engagement"].(map[string]any)
	switch str(kept["type"]) {
	case "Engagement":
		return "On " + str(eng["title"])
	case "ScopeItem":
		return "On " + str(eng["title"]) + ": " + str(kept["display_name"])
	case "Todo":
		return "On " + t.lower("work", 1) + " “" + str(kept["display_name"]) + "”"
	}
	return ""
}

// fileJSON is a file as lists show it: the Rails jbuilder's keys, and
// what the app draws (its title, preview, where it sits and is kept).
func fileJSON(f *File, lib *Library, t terms, place string) map[string]any {
	a := f.Asset
	if a == nil {
		a = &Asset{}
	}
	preview := previewOf(f.ContentType)
	locked := false
	if lib != nil {
		locked = lib.FileLocked(f)
	}
	return map[string]any{
		"document_id": f.ID, "filename": f.Filename, "title": nullStr(a.Title), "display_title": f.Title(),
		"alt_text": nullStr(a.AltText), "caption": nullStr(a.Caption), "credit": nullStr(a.Credit),
		"content_type": f.ContentType, "kind": kindOf(f.ContentType), "preview": nullStr(preview), "extension": extension(f.Filename),
		"byte_size": f.Size, "size": humanSize(f.Size), "folder_id": nullID(f.FolderID),
		"client_visible": f.Visible, "in_portal": f.InPortal, "kept_from_client": locked,
		"no_alt":  preview == "image" && a.AltText == "",
		"kept_on": agentRef(asMap(f.Rec["kept_on"])), "origin": nullStr(origin(f, t)), "place": nullStr(place),
		"client": agentRef(asMap(f.Rec["client"])), "created_at": f.CreatedAt,
		"url": f.Rec["download_url"], "file_path": f.Rec["file_path"],
	}
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func folderJSON(lib *Library, f *Folder) map[string]any {
	return map[string]any{"id": f.ID, "name": f.Name, "parent_id": nullID(f.ParentID), "path": lib.Path(f),
		"kept_from_client": f.Hidden, "locked": lib.Locked(f), "files": lib.CountIn(f), "total": lib.TotalIn(f), "summary": lib.Summary(f)}
}

func libraryURL(site plugin.Site, clientID, folderID int64) string {
	u := fmt.Sprintf("%s/media/clients/%d", site.URL, clientID)
	if folderID != 0 {
		u += fmt.Sprintf("?folder=%d", folderID)
	}
	return u
}

// ---- the view, remembered ------------------------------------------------------

// view is how folders and files are drawn, list (the default) or grid:
// the caller's choice when they make one (remembered for them), else the
// one they made last.
func view(ctx context.Context, api *plugin.API, req *plugin.Request) string {
	v := req.Query.Get("view")
	if req.Actor == nil || req.Actor.ID == 0 {
		if v == "grid" {
			return v
		}
		return "list"
	}
	if v == "list" || v == "grid" {
		_, _ = api.Exec(ctx, `INSERT INTO media_views (user_id, view, updated_at) VALUES (?, ?, ?)
			ON CONFLICT (user_id) DO UPDATE SET view = excluded.view, updated_at = excluded.updated_at`, req.Actor.ID, v, now())
		return v
	}
	var saved string
	if err := api.QueryRow(ctx, `SELECT view FROM media_views WHERE user_id = ?`, req.Actor.ID).Scan(&saved); err == nil && saved == "grid" {
		return saved
	}
	return "list"
}

// ---- every library -----------------------------------------------------------

// activeClients are the clients whose libraries the Media page shows: the
// active ones, the install's own first, then by name.
func activeClients(ctx context.Context, api *plugin.API) ([]map[string]any, error) {
	clients, err := api.Records(ctx, plugin.Query{Type: "Client", Status: "active", Limit: 500})
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(clients, func(a, b map[string]any) int {
		ai, bi := a["internal"] == true, b["internal"] == true
		if ai != bi {
			if ai {
				return -1
			}
			return 1
		}
		return cmp.Compare(strings.ToLower(str(a["name"])), strings.ToLower(str(b["name"])))
	})
	return clients, nil
}

// everything is every active client's files and folders, read once.
type everything struct {
	clients []map[string]any
	ids     map[int64]bool
	files   []*File
	folders []*Folder
	libs    map[int64]*Library // per client, to count and lock
}

func loadEverything(ctx context.Context, api *plugin.API) (*everything, error) {
	clients, err := activeClients(ctx, api)
	if err != nil {
		return nil, err
	}
	e := &everything{clients: clients, ids: map[int64]bool{}, libs: map[int64]*Library{}}
	for _, c := range clients {
		id, _ := num(c["id"])
		e.ids[id] = true
		e.libs[id] = &Library{ClientID: id, ClientName: str(c["name"]), Client: agentRef(c)}
	}
	files, err := loadFiles(ctx, api, plugin.Query{})
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if e.ids[f.ClientID] {
			e.files = append(e.files, f)
			e.libs[f.ClientID].Files = append(e.libs[f.ClientID].Files, f)
		}
	}
	folders, err := loadFolders(ctx, api, 0)
	if err != nil {
		return nil, err
	}
	byClient := map[int64][]*Folder{}
	for _, f := range folders {
		if e.ids[f.ClientID] {
			e.folders = append(e.folders, f)
			byClient[f.ClientID] = append(byClient[f.ClientID], f)
		}
	}
	for id, lib := range e.libs {
		lib.setFolders(byClient[id])
		for _, f := range lib.Files {
			if f.FolderID != 0 && lib.byID[f.FolderID] == nil {
				f.FolderID = 0
			}
		}
	}
	return e, nil
}

// index is the Media page: every file in every active client's library,
// newest first, under a search and a kind; the libraries matching it.
var index = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	filter := newFilter(req)
	all, err := loadEverything(ctx, api)
	if err != nil {
		return nil, err
	}
	site, _ := api.Site(ctx)
	t := terms(site.Terms)
	found := filter.Apply(all.files)
	files := []map[string]any{}
	for _, f := range found[:min(len(found), fileLimit)] {
		lib := all.libs[f.ClientID]
		row := fileJSON(f, lib, t, lib.ClientName)
		row["library_path"] = fmt.Sprintf("/media/clients/%d", f.ClientID)
		files = append(files, row)
	}
	libraries := []map[string]any{}
	for _, c := range all.clients {
		if !filter.Matches(str(c["name"])) {
			continue
		}
		id, _ := num(c["id"])
		lib := all.libs[id]
		libraries = append(libraries, map[string]any{"client": agentRef(c), "files": len(lib.Files), "folders": len(lib.Folders),
			"url": libraryURL(site, id, 0), "path": fmt.Sprintf("/media/clients/%d", id)})
	}
	summary := fmt.Sprintf("%s, %s", pluralize(len(libraries), "library"), pluralize(len(found), "file"))
	if filter.Narrowed() {
		summary += " matching"
	}
	return map[string]any{
		"summary": summary, "query": nullStr(filter.Query), "kind": nullStr(filter.Kind), "view": view(ctx, api, req),
		"libraries": libraries, "files": files, "total": len(found), "limit": fileLimit,
		"kind_counts": filter.Counts(all.files), "active_clients": len(all.clients),
	}, nil
})

// shelfRoute is the sidebar on every Media page: each active client's
// library with its folders and how many files each holds.
var shelfRoute = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	all, err := loadEverything(ctx, api)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, c := range all.clients {
		id, _ := num(c["id"])
		lib := all.libs[id]
		folders := []map[string]any{}
		for _, f := range lib.Folders {
			folders = append(folders, map[string]any{"id": f.ID, "parent_id": nullID(f.ParentID), "name": f.Name,
				"kept_from_client": f.Hidden, "locked": lib.Locked(f), "files": lib.CountIn(f), "total": lib.TotalIn(f)})
		}
		out = append(out, map[string]any{"id": id, "name": lib.ClientName, "internal": c["internal"] == true,
			"files": len(lib.Files), "top": lib.CountIn(nil), "folders": folders})
	}
	return map[string]any{"libraries": out}, nil
})

// ---- one library ---------------------------------------------------------------

// showLibrary is a client's library, folder by folder (folder_id), under
// the toolbar's search and kind: a search looks through the whole library,
// otherwise it's the open folder's.
var showLibrary = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	clientID, err := idParam(req, "client_id", "that client")
	if err != nil {
		return nil, err
	}
	lib, err := loadLibrary(ctx, api, clientID, false)
	if err != nil {
		return nil, err
	}
	filter := newFilter(req)
	site, _ := api.Site(ctx)
	t := terms(site.Terms)
	var folder *Folder
	if id, ok := optionalID(cmp.Or(req.Query.Get("folder_id"), req.Query.Get("folder"))); ok && id != 0 {
		folder = lib.Folder(id)
	}
	base := lib.FilesIn(folder)
	if filter.Searching() {
		base = lib.Files
	}
	found := filter.Apply(base)
	var folders []*Folder
	if filter.Searching() {
		for _, f := range lib.Folders {
			if filter.Matches(f.Name) {
				folders = append(folders, f)
			}
		}
	} else {
		folders = lib.FoldersIn(folder)
	}

	summary := lib.ClientName + "’s library"
	if folder != nil {
		summary += ": " + lib.Path(folder)
	}
	if filter.Searching() {
		summary += " searched for “" + filter.Query + "”"
	}
	summary += fmt.Sprintf(": %s, %s", pluralize(len(folders), "folder"), pluralize(len(found), "file"))
	if filter.Kind != "" {
		summary += " (" + strings.ToLower(kindLabel(filter.Kind)) + ")"
	}
	if !filter.Searching() {
		summary += " here"
	}

	folderRows := []map[string]any{}
	for _, f := range folders {
		folderRows = append(folderRows, folderJSON(lib, f))
	}
	files := []map[string]any{}
	for _, f := range found {
		place := ""
		if filter.Searching() {
			if in := lib.Folder(f.FolderID); in != nil {
				place = "In " + lib.Path(in)
			} else {
				place = "At the top"
			}
		}
		files = append(files, fileJSON(f, lib, t, place))
	}
	var open any
	crumbs := []map[string]any{}
	if folder != nil {
		o := folderJSON(lib, folder)
		o["empty"] = lib.Empty(folder)
		o["subtree_ids"] = lib.SubtreeIDs(folder)
		open = o
		for _, f := range lib.Chain(folder) {
			crumbs = append(crumbs, map[string]any{"id": f.ID, "name": f.Name})
		}
	}
	return map[string]any{
		"summary": summary, "query": nullStr(filter.Query), "kind": nullStr(filter.Kind), "view": view(ctx, api, req),
		"client": lib.Client, "folder": open, "breadcrumbs": crumbs, "folders": folderRows, "files": files,
		"kind_counts": filter.Counts(base), "total": len(lib.Files), "folder_count": len(lib.Folders),
		"folder_options": lib.FolderOptions(), "url": libraryURL(site, clientID, folderID(folder)),
	}, nil
})

// ---- folders -------------------------------------------------------------------

// folderFields reads a folder's name and parent from body, checked against
// its library as Rails' Media::Folder validates them: the messages each
// field has, and the full ones.
func folderFields(lib *Library, folder *Folder, b map[string]any) (name string, parentID int64, err error) {
	errs, full := map[string][]string{}, []string{}
	add := func(field, label, msg string) {
		errs[field] = append(errs[field], msg)
		full = append(full, label+" "+msg)
	}
	if folder != nil {
		name, parentID = folder.Name, folder.ParentID
	}
	if _, ok := b["name"]; ok || folder == nil {
		name = squish(str(b["name"]))
	}
	switch {
	case name == "":
		add("name", "Name", "can't be blank")
	case len([]rune(name)) > 80:
		add("name", "Name", "is too long (maximum is 80 characters)")
	}
	if v, ok := b["parent_id"]; ok {
		id, valid := optionalID(v)
		if !valid {
			add("parent_id", "Parent", "is in another library")
		}
		parentID = id
	}
	if parentID != 0 {
		switch {
		case lib.Folder(parentID) == nil:
			add("parent_id", "Parent", "is in another library")
		case folder != nil && slices.Contains(lib.SubtreeIDs(folder), parentID):
			add("parent_id", "Parent", "can’t be the folder itself or one inside it")
		}
	}
	if len(errs) > 0 {
		return "", 0, invalid(errs, full)
	}
	return name, parentID, nil
}

// folderOf is a folder by its id and its library.
func folderOf(ctx context.Context, api *plugin.API, req *plugin.Request, param string) (*Folder, *Library, error) {
	id, err := idParam(req, param, "that folder")
	if err != nil {
		return nil, nil, err
	}
	var clientID int64
	if err := api.QueryRow(ctx, `SELECT client_id FROM media_folders WHERE id = ?`, id).Scan(&clientID); err != nil {
		return nil, nil, notFound("that folder")
	}
	lib, err := loadLibrary(ctx, api, clientID, false)
	if err != nil {
		return nil, nil, err
	}
	folder := lib.Folder(id)
	if folder == nil {
		return nil, nil, notFound("that folder")
	}
	return folder, lib, nil
}

func recordEvent(ctx context.Context, api *plugin.API, clientID int64, kind string, payload map[string]any) error {
	_, err := api.RecordEvent(ctx, plugin.Event{Record: fmt.Sprintf("Client:%d", clientID), Kind: kind, Payload: payload})
	return err
}

func actorID(req *plugin.Request) any {
	if req.Actor == nil || req.Actor.ID == 0 {
		return nil
	}
	return req.Actor.ID
}

// createFolder adds a folder, kept from the client until someone opens it
// to them.
var createFolder = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	b, err := body(req, "folder")
	if err != nil {
		return nil, err
	}
	clientID, ok := num(b["client_id"])
	if !ok || clientID <= 0 {
		return nil, notFound("that client")
	}
	lib, err := loadLibrary(ctx, api, clientID, false)
	if err != nil {
		return nil, err
	}
	name, parentID, err := folderFields(lib, nil, b)
	if err != nil {
		return nil, err
	}
	at := now()
	res, err := api.Exec(ctx, `INSERT INTO media_folders (client_id, parent_id, name, hidden, created_by_id, created_at, updated_at) VALUES (?, ?, ?, 1, ?, ?, ?)`,
		clientID, nullID(parentID), name, actorID(req), at, at)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	folder := &Folder{ID: id, ClientID: clientID, ParentID: parentID, Name: name, Hidden: true}
	lib.setFolders(append(lib.Folders, folder))
	if err := recordEvent(ctx, api, clientID, "media.folder_created", map[string]any{"folder": lib.Path(folder)}); err != nil {
		return nil, err
	}
	site, _ := api.Site(ctx)
	summary := fmt.Sprintf("%s added, kept from the %s until you open it to them.", name, terms(site.Terms).lower("client", 1))
	return plugin.JSON(http.StatusCreated, map[string]any{"summary": summary, "folder": folderJSON(lib, folder), "client": lib.Client,
		"url": libraryURL(site, clientID, id)}), nil
})

// updateFolder renames a folder or moves it into another of its library.
var updateFolder = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	folder, lib, err := folderOf(ctx, api, req, "id")
	if err != nil {
		return nil, err
	}
	b, err := body(req, "folder")
	if err != nil {
		return nil, err
	}
	name, parentID, err := folderFields(lib, folder, b)
	if err != nil {
		return nil, err
	}
	if _, err := api.Exec(ctx, `UPDATE media_folders SET name = ?, parent_id = ?, updated_at = ? WHERE id = ?`, name, nullID(parentID), now(), folder.ID); err != nil {
		return nil, err
	}
	folder.Name, folder.ParentID = name, parentID
	site, _ := api.Site(ctx)
	return map[string]any{"summary": name + " saved.", "folder": folderJSON(lib, folder), "url": libraryURL(site, folder.ClientID, folder.ID)}, nil
})

// deleteFolder deletes a folder once nothing is in it.
var deleteFolder = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	folder, lib, err := folderOf(ctx, api, req, "id")
	if err != nil {
		return nil, err
	}
	if !lib.Empty(folder) {
		return nil, refused(folder.Name + " still has files or folders in it: move or delete them first.")
	}
	path := lib.Path(folder)
	err = api.Tx(ctx, func(tx plugin.Querier) error {
		// What's left are placements of files deleted since (the core's).
		if _, err := tx.Exec(ctx, `DELETE FROM media_placements WHERE folder_id = ?`, folder.ID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM media_folders WHERE id = ?`, folder.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := recordEvent(ctx, api, folder.ClientID, "media.folder_deleted", map[string]any{"folder": path}); err != nil {
		return nil, err
	}
	site, _ := api.Site(ctx)
	return map[string]any{"summary": folder.Name + " deleted.", "deleted": true, "parent_id": nullID(folder.ParentID),
		"url": libraryURL(site, folder.ClientID, folder.ParentID)}, nil
})

// lockFolder keeps a folder from the client: its files that were shared,
// however deep, stop being (remembered, so unlocking shares them again).
var lockFolder = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	folder, lib, err := folderOf(ctx, api, req, "folder_id")
	if err != nil {
		return nil, err
	}
	site, _ := api.Site(ctx)
	summary := fmt.Sprintf("%s is kept from %s: nothing in it reaches their portal.", folder.Name, lib.ClientName)
	if !folder.Hidden {
		subtree := lib.SubtreeIDs(folder)
		var changes []plugin.DocumentChange
		var docs []any
		hide := false
		for _, f := range lib.Files {
			if f.Visible && f.FolderID != 0 && slices.Contains(subtree, f.FolderID) {
				changes = append(changes, plugin.DocumentChange{ID: f.ID, ClientVisible: &hide})
				docs = append(docs, f.ID)
			}
		}
		// Unshared first: whatever happens next, nothing in it leaks.
		if len(changes) > 0 {
			if _, err := api.ChangeDocuments(ctx, changes...); err != nil {
				return nil, err
			}
		}
		err := api.Tx(ctx, func(tx plugin.Querier) error {
			if _, err := tx.Exec(ctx, `UPDATE media_folders SET hidden = 1, updated_at = ? WHERE id = ?`, now(), folder.ID); err != nil {
				return err
			}
			if len(docs) == 0 {
				return nil
			}
			_, err := tx.Exec(ctx, `UPDATE media_placements SET shared_before_lock = 1, updated_at = ? WHERE document_id IN (`+marks(len(docs))+`)`,
				append([]any{now()}, docs...)...)
			return err
		})
		if err != nil {
			return nil, err
		}
		folder.Hidden = true
		if err := recordEvent(ctx, api, folder.ClientID, "media.folder_locked", map[string]any{"folder": lib.Path(folder)}); err != nil {
			return nil, err
		}
	}
	return map[string]any{"summary": summary, "folder": folderJSON(lib, folder), "url": libraryURL(site, folder.ClientID, folder.ID)}, nil
})

// unlockFolder opens a folder to the client again: the files locking it
// unshared are shared again, unless a folder above still keeps them.
var unlockFolder = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	folder, lib, err := folderOf(ctx, api, req, "folder_id")
	if err != nil {
		return nil, err
	}
	site, _ := api.Site(ctx)
	summary := fmt.Sprintf("%s is open to %s again: what was shared in it is shared again.", folder.Name, lib.ClientName)
	if folder.Hidden {
		if _, err := api.Exec(ctx, `UPDATE media_folders SET hidden = 0, updated_at = ? WHERE id = ?`, now(), folder.ID); err != nil {
			return nil, err
		}
		folder.Hidden = false
		subtree := lib.SubtreeIDs(folder)
		var changes []plugin.DocumentChange
		var docs []any
		show := true
		for _, f := range lib.Files {
			if f.SharedBeforeLock && f.FolderID != 0 && slices.Contains(subtree, f.FolderID) && !lib.Locked(lib.Folder(f.FolderID)) {
				changes = append(changes, plugin.DocumentChange{ID: f.ID, ClientVisible: &show})
				docs = append(docs, f.ID)
			}
		}
		if len(changes) > 0 {
			if _, err := api.ChangeDocuments(ctx, changes...); err != nil {
				return nil, err
			}
			// Remembered until they're shared, so a failure can be tried again.
			if _, err := api.Exec(ctx, `UPDATE media_placements SET shared_before_lock = 0, updated_at = ? WHERE document_id IN (`+marks(len(docs))+`)`,
				append([]any{now()}, docs...)...); err != nil {
				return nil, err
			}
		}
		if err := recordEvent(ctx, api, folder.ClientID, "media.folder_unlocked", map[string]any{"folder": lib.Path(folder)}); err != nil {
			return nil, err
		}
	}
	return map[string]any{"summary": summary, "folder": folderJSON(lib, folder), "url": libraryURL(site, folder.ClientID, folder.ID)}, nil
})

func marks(n int) string { return strings.TrimSuffix(strings.Repeat("?, ", n), ", ") }

// ---- files ---------------------------------------------------------------------

// place puts a file in a folder (nil: the top of the library). Moved into
// a folder kept from the client, a shared file stops being (remembered).
func place(ctx context.Context, api *plugin.API, lib *Library, f *File, folder *Folder) error {
	if folder == nil {
		_, err := api.Exec(ctx, `DELETE FROM media_placements WHERE document_id = ?`, f.ID)
		f.FolderID, f.SharedBeforeLock = 0, false
		return err
	}
	unshare := lib.Locked(folder) && f.Visible
	if unshare {
		hide := false
		if _, err := api.ChangeDocuments(ctx, plugin.DocumentChange{ID: f.ID, ClientVisible: &hide}); err != nil {
			return err
		}
		f.Visible, f.InPortal = false, false
	}
	at := now()
	_, err := api.Exec(ctx, `INSERT INTO media_placements (document_id, folder_id, shared_before_lock, created_at, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (document_id) DO UPDATE SET folder_id = excluded.folder_id, shared_before_lock = excluded.shared_before_lock, updated_at = excluded.updated_at`,
		f.ID, folder.ID, unshare, at, at)
	f.FolderID, f.SharedBeforeLock = folder.ID, unshare
	return err
}

// fileOf is a document by its id, in its client's library.
func fileOf(ctx context.Context, api *plugin.API, req *plugin.Request, param string) (*File, *Library, error) {
	id, err := idParam(req, param, "that file")
	if err != nil {
		return nil, nil, err
	}
	recs, err := api.Records(ctx, plugin.Query{Type: "Document", ID: id, Limit: 1})
	if err != nil {
		return nil, nil, err
	}
	if len(recs) == 0 {
		return nil, nil, notFound("that file")
	}
	clientID, _ := num(asMap(recs[0]["client"])["id"])
	lib, err := loadLibrary(ctx, api, clientID, false)
	if err != nil {
		return nil, nil, err
	}
	for _, f := range lib.Files {
		if f.ID == id {
			return f, lib, nil
		}
	}
	return nil, nil, notFound("that file")
}

// fileDetail is a file's sheet: its details, what it is, where it's kept,
// sharing and its folder (show.json's keys first).
func fileDetail(ctx context.Context, api *plugin.API, req *plugin.Request, f *File, lib *Library) map[string]any {
	site, _ := api.Site(ctx)
	t := terms(site.Terms)
	a := f.Asset
	if a == nil {
		a = &Asset{}
	}
	var folder any
	if in := lib.Folder(f.FolderID); in != nil {
		folder = map[string]any{"id": in.ID, "path": lib.Path(in), "locked": lib.Locked(in)}
	}
	uploader := asMap(f.Rec["uploaded_by"])
	uploaderID, _ := num(uploader["id"])
	deletable := req.Actor != nil && ((uploaderID != 0 && uploaderID == req.Actor.ID) || req.Actor.Can("delete_records"))
	base, ext := f.Filename, ""
	if e := extension(f.Filename); e != "" {
		ext = f.Filename[len(f.Filename)-len(e)-1:]
		base = strings.TrimSuffix(f.Filename, ext)
	}
	out := map[string]any{
		"summary":     fmt.Sprintf("%s (%s) in %s’s library", f.Title(), f.Filename, lib.ClientName),
		"document_id": f.ID, "filename": f.Filename,
		"title": nullStr(a.Title), "alt_text": nullStr(a.AltText), "caption": nullStr(a.Caption), "credit": nullStr(a.Credit),
		"content_type": f.ContentType, "byte_size": f.Size, "client_visible": f.Visible, "folder": folder,
		"kept_on": agentRef(asMap(f.Rec["kept_on"])), "client": lib.Client, "url": f.Rec["download_url"],
		// What the app's sheet draws.
		"display_title": f.Title(), "basename": base, "extension": ext, "kind": kindOf(f.ContentType), "preview": nullStr(previewOf(f.ContentType)),
		"size": humanSize(f.Size), "width": f.Rec["width"], "height": f.Rec["height"], "in_portal": f.InPortal,
		"kept_from_client": lib.FileLocked(f), "origin": nullStr(origin(f, t)), "created_at": f.CreatedAt,
		"uploaded_by": f.Rec["uploaded_by"], "uploaded_by_contact": f.Rec["uploaded_by_contact"], "file_path": f.Rec["file_path"],
		"folder_options": lib.FolderOptions(), "deletable": deletable, "library_path": fmt.Sprintf("/media/clients/%d", lib.ClientID),
	}
	return out
}

var showFile = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	f, lib, err := fileOf(ctx, api, req, "id")
	if err != nil {
		return nil, err
	}
	return fileDetail(ctx, api, req, f, lib), nil
})

// assetLimits are the details' lengths, as Media::Asset validates them.
var assetLimits = []struct {
	key, label string
	max        int
}{{"title", "Title", 200}, {"alt_text", "Alt text", 500}, {"caption", "Caption", 2000}, {"credit", "Credit", 200}}

// updateFile saves a file's details and, when given, a new file name (its
// extension kept).
var updateFile = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	f, lib, err := fileOf(ctx, api, req, "id")
	if err != nil {
		return nil, err
	}
	b, err := body(req, "asset")
	if err != nil {
		return nil, err
	}
	a := Asset{}
	if f.Asset != nil {
		a = *f.Asset
	}
	fields := map[string]*string{"title": &a.Title, "alt_text": &a.AltText, "caption": &a.Caption, "credit": &a.Credit}
	changed := false
	errs, full := map[string][]string{}, []string{}
	for _, l := range assetLimits {
		v, ok := b[l.key]
		if !ok {
			continue
		}
		s := squish(str(v))
		if l.key == "caption" {
			s = str(v) // its lines kept
		}
		if len([]rune(s)) > l.max {
			msg := fmt.Sprintf("is too long (maximum is %d characters)", l.max)
			errs[l.key] = append(errs[l.key], msg)
			full = append(full, l.label+" "+msg)
		}
		if *fields[l.key] != s {
			*fields[l.key], changed = s, true
		}
	}
	if len(errs) > 0 {
		return nil, invalid(errs, full)
	}
	// Kept once something's set; a row that's there is kept up to date.
	if changed && (f.Asset != nil || a.Title != "" || a.AltText != "" || a.Caption != "" || a.Credit != "") {
		at := now()
		if _, err := api.Exec(ctx, `INSERT INTO media_assets (document_id, title, alt_text, caption, credit, updated_by_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (document_id) DO UPDATE SET title = excluded.title, alt_text = excluded.alt_text, caption = excluded.caption, credit = excluded.credit,
				updated_by_id = excluded.updated_by_id, updated_at = excluded.updated_at`,
			f.ID, nullStr(a.Title), nullStr(a.AltText), nullStr(a.Caption), nullStr(a.Credit), actorID(req), at, at); err != nil {
			return nil, err
		}
		f.Asset = &a
	}
	if name := str(b["filename"]); name != "" {
		res, err := api.ChangeDocuments(ctx, plugin.DocumentChange{ID: f.ID, Filename: &name})
		if err != nil {
			return nil, err
		}
		if docs, ok := res["documents"].([]map[string]any); ok && len(docs) > 0 {
			f.Filename, f.Rec = str(docs[0]["filename"]), docs[0]
		}
	}
	out := fileDetail(ctx, api, req, f, lib)
	out["summary"] = f.Title() + " saved."
	return out, nil
})

// moveFile puts a file in another folder of its library (or the top).
var moveFile = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	f, lib, err := fileOf(ctx, api, req, "document_id")
	if err != nil {
		return nil, err
	}
	b, err := body(req, "")
	if err != nil {
		return nil, err
	}
	var folder *Folder
	raw, given := b["folder_id"]
	if !given {
		raw = req.Query.Get("folder_id")
	}
	id, ok := optionalID(raw)
	if ok && id != 0 {
		folder = lib.Folder(id)
	}
	if !ok || (id != 0 && folder == nil) {
		msg := "That folder isn’t in " + lib.ClientName + "’s library."
		return nil, &answerError{status: http.StatusUnprocessableEntity, code: "invalid", msg: msg, errors: map[string][]string{"folder_id": {msg}}}
	}
	if err := place(ctx, api, lib, f, folder); err != nil {
		return nil, err
	}
	where := "the top of the library"
	if folder != nil {
		where = folder.Name
	}
	out := fileDetail(ctx, api, req, f, lib)
	out["summary"] = f.Title() + " moved to " + where + "."
	return out, nil
})
