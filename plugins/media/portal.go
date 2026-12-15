package media

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// upload adds files to a client's library, into a folder or at the top:
// Documents on the client (the core's), internal until someone shares them.
// The app sends larger files through the core's own upload and moves them
// (move_media_file); this is the agents' way, each file as base64.
var upload = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	b, err := body(req, "document")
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
	var folder *Folder
	if id, ok := optionalID(b["folder_id"]); ok && id != 0 {
		folder = lib.Folder(id)
	}
	list, _ := b["files"].([]any)
	if f, ok := b["files"].(map[string]any); ok {
		list = []any{f}
	}
	var files []plugin.Upload
	for _, v := range list {
		f, _ := v.(map[string]any)
		name := str(f["filename"])
		data, err := base64.StdEncoding.DecodeString(str(f["content_base64"]))
		if err != nil || name == "" {
			return nil, badRequest(`Each file is {"filename": "…", "content_base64": "…", "content_type": "…"}.`)
		}
		files = append(files, plugin.Upload{Filename: name, ContentType: str(f["content_type"]), Body: bytes.NewReader(data)})
	}
	if len(files) == 0 {
		return nil, &answerError{status: http.StatusUnprocessableEntity, code: "refused", msg: "Choose a file to upload."}
	}
	payload := map[string]any{}
	if folder != nil {
		payload["folder"] = lib.Path(folder)
	}
	res, err := api.AddDocuments(ctx, plugin.NewDocuments{Record: fmt.Sprintf("Client:%d", clientID), Files: files, Payload: payload})
	if err != nil {
		return nil, err
	}
	docs, _ := res["documents"].([]map[string]any)
	slices.Reverse(docs) // in the order they were sent
	site, _ := api.Site(ctx)
	t := terms(site.Terms)
	out := []map[string]any{}
	for _, d := range docs {
		id, _ := num(d["id"])
		size, _ := num(d["byte_size"])
		f := &File{ID: id, Rec: d, ClientID: clientID, Filename: str(d["filename"]), ContentType: str(d["content_type"]), Size: size, CreatedAt: str(d["created_at"])}
		if folder != nil {
			if err := place(ctx, api, lib, f, folder); err != nil {
				return nil, err
			}
		}
		out = append(out, fileJSON(f, lib, t, ""))
	}
	summary := pluralize(len(out), "file") + " added"
	if folder != nil {
		summary += " to " + folder.Name
	}
	return plugin.JSON(http.StatusCreated, map[string]any{"summary": summary + ".", "files": out, "url": libraryURL(site, clientID, folderID(folder))}), nil
})

// ---- the portal ------------------------------------------------------------------

// portalLibrary is the client's library in their portal: what's shared
// with them, in the folders not kept from them, folder by folder.
var portalLibrary = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	if req.Contact == nil {
		return nil, notFound("your library")
	}
	lib, err := loadLibrary(ctx, api, req.Contact.ClientID, true)
	if err != nil {
		return nil, err
	}
	var folder *Folder
	if id, ok := optionalID(firstOf(req.Query.Get("folder_id"), req.Query.Get("folder"))); ok && id != 0 {
		folder = lib.Folder(id)
	}
	folders := []map[string]any{}
	for _, f := range lib.FoldersIn(folder) {
		if lib.Shown(f) {
			folders = append(folders, map[string]any{"id": f.ID, "name": f.Name, "files": lib.CountIn(f)})
		}
	}
	files := []map[string]any{}
	for _, f := range lib.FilesIn(folder) {
		a := f.Asset
		if a == nil {
			a = &Asset{}
		}
		files = append(files, map[string]any{"filename": f.Filename, "content_type": f.ContentType, "byte_size": f.Size, "url": f.Rec["portal_url"],
			"id": f.ID, "title": f.Title(), "alt_text": nullStr(a.AltText), "caption": nullStr(a.Caption), "credit": nullStr(a.Credit),
			"size": humanSize(f.Size), "created_at": f.CreatedAt, "image": previewOf(f.ContentType) == "image", "extension": extension(f.Filename),
			"path": fmt.Sprintf("/api/portal/documents/%d", f.ID)})
	}
	name := "Your library"
	var open any
	crumbs := []map[string]any{}
	if folder != nil {
		name = folder.Name
		open = map[string]any{"id": folder.ID, "name": folder.Name}
		for _, f := range lib.Chain(folder) {
			crumbs = append(crumbs, map[string]any{"id": f.ID, "name": f.Name})
		}
	}
	return map[string]any{"summary": fmt.Sprintf("%s: %s", name, pluralize(len(files), "file")), "folder": open, "breadcrumbs": crumbs,
		"folders": folders, "files": files}, nil
})

func firstOf(list ...string) string {
	for _, s := range list {
		if s != "" {
			return s
		}
	}
	return ""
}

// portalStatus says the portal's Documents page shows, while the plugin is
// on (off, the route isn't there).
var portalStatus = handler(func(context.Context, *plugin.API, *plugin.Request) (any, error) {
	return map[string]any{"available": true, "label": "Documents"}, nil
})

// ---- the lock rule -----------------------------------------------------------------

// checkSharing keeps a file in a folder kept from the client from being
// shared, wherever the switch is flipped (the library, a record's
// documents, an agent), so a locked folder never leaks into the portal.
func checkSharing(ctx context.Context, api *plugin.API, record string) (string, error) {
	typ, id, err := plugin.ParseRecord(record)
	if err != nil || typ != "Document" {
		return "", nil //nolint:nilerr // not a record this plugin keeps
	}
	var folderID, clientID int64
	err = api.QueryRow(ctx, `SELECT p.folder_id, f.client_id FROM media_placements p JOIN media_folders f ON f.id = p.folder_id WHERE p.document_id = ?`, id).Scan(&folderID, &clientID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	folders, err := loadFolders(ctx, api, clientID)
	if err != nil {
		return "", err
	}
	lib := &Library{}
	lib.setFolders(folders)
	folder := lib.Folder(folderID)
	if folder == nil || !lib.Locked(folder) {
		return "", nil
	}
	name := "This file"
	if recs, err := api.Records(ctx, plugin.Query{Type: "Document", ID: id, Limit: 1}); err == nil && len(recs) > 0 {
		name = str(recs[0]["filename"])
	}
	return fmt.Sprintf("%s is in %s, which is kept from the %s: move it out or unlock the folder to share it.",
		name, lib.Path(folder), strings.ToLower(loadTerms(ctx, api).term("client", 1))), nil
}
