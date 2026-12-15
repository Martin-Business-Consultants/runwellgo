// Package media is Media: a library of each client's files, in folders.
// Every file Runwell already keeps for a client (on the client, its
// engagements, their scope items and their work: the core's Documents)
// shows in the client's library, where it's put in folders, shared with the
// client or not, moved and deleted; files added in the library go on the
// client, internal.
//
// The plugin owns only its folders (media_folders), which folder each file
// sits in (media_placements) and a file's details (media_assets: title, alt
// text, caption, credit), the Rails plugin's tables, so an imported Rails
// database's rows are its rows. The files stay the core's: read with
// Records, added and changed with the document verbs. A folder kept from the
// client (locked, as every new one starts) keeps everything in it, however
// deep, from their portal: locking unshares what was shared (remembered, so
// unlocking shares it again), and CheckSharing refuses sharing one while
// it's locked, wherever the switch is flipped. Remove the plugin and every
// file is still on its record.
//
// The port of github.com/Martin-Business-Consultants/runwell-media.
package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// Key is the plugin's key.
const Key = "media"

const schema = `
CREATE TABLE IF NOT EXISTS "media_folders" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "client_id" integer NOT NULL, "parent_id" integer, "name" varchar NOT NULL, "hidden" boolean DEFAULT 0 NOT NULL, "created_by_id" integer, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE INDEX IF NOT EXISTS "index_media_folders_on_client_id_and_parent_id" ON "media_folders" ("client_id", "parent_id");
CREATE TABLE IF NOT EXISTS "media_placements" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "document_id" integer NOT NULL, "folder_id" integer NOT NULL, "shared_before_lock" boolean DEFAULT 0 NOT NULL, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE UNIQUE INDEX IF NOT EXISTS "index_media_placements_on_document_id" ON "media_placements" ("document_id");
CREATE INDEX IF NOT EXISTS "index_media_placements_on_folder_id" ON "media_placements" ("folder_id");
CREATE TABLE IF NOT EXISTS "media_assets" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL, "document_id" integer NOT NULL, "title" varchar, "alt_text" varchar, "caption" text, "credit" varchar, "updated_by_id" integer, "created_at" datetime(6) NOT NULL, "updated_at" datetime(6) NOT NULL);
CREATE UNIQUE INDEX IF NOT EXISTS "index_media_assets_on_document_id" ON "media_assets" ("document_id");
CREATE TABLE IF NOT EXISTS "media_views" ("user_id" integer PRIMARY KEY NOT NULL, "view" varchar NOT NULL, "updated_at" datetime(6) NOT NULL);
`

func param(name, typ, desc string, required bool) plugin.ToolParam {
	return plugin.ToolParam{Name: name, Type: typ, Description: desc, Required: required}
}

// Module is the plugin, for the core to register.
func Module() *plugin.Module {
	route := func(method, path, export string, tool *plugin.Tool) plugin.Route {
		return plugin.Route{Method: method, Path: path, Export: export, Tool: tool}
	}
	kindParam := param("kind", "", "Only files of this kind: image, video, audio, document or other.", false)
	qParam := param("q", "", "Search file names, titles, alt text and captions.", false)
	return &plugin.Module{
		Manifest: plugin.Manifest{
			Key:         Key,
			Name:        "Media",
			Version:     "1.0.0",
			Author:      "Martin Business Consultants",
			Homepage:    "https://github.com/Martin-Business-Consultants/runwell-media",
			Description: "A library of each client's files and media, in folders: everything already kept on the client, its engagements and its work, arranged and shared from one place. Folders can be kept from the client, so nothing in them reaches the portal; clients browse what's shared in their portal.",
			Permissions: plugin.Grants{Tables: true, RecordsRead: true, RecordsWrite: true, Portal: true},
			Hooks:       []string{"client.deleted"},
			Schema:      schema,
			Routes: []plugin.Route{
				route("GET", "/libraries", "index", &plugin.Tool{Name: "list_media_libraries", Title: "List clients' media libraries",
					Description: "Every client with how many files and folders their library has, and the newest files across every library. q searches file names, titles, alt text and captions (and libraries by client name); kind narrows the files to image, video, audio, document or other. show_media_library opens one.",
					Query:       []plugin.ToolParam{qParam, kindParam}}),
				route("GET", "/libraries/{client_id}", "library", &plugin.Tool{Name: "show_media_library", Title: "Show a client's media library",
					Description: "A client's files (every Document on the client, its engagements, their scope items and its work) arranged in folders: folder_id for one folder (blank: the top). Each file says whether the client sees it; each folder whether it's kept from the client (locked: nothing in it reaches their portal). q searches the whole library (file names, titles, alt text, captions, folder names); kind narrows the files to image, video, audio, document or other.",
					Query:       []plugin.ToolParam{param("folder_id", "integer", "The folder to open (blank: the top).", false), qParam, kindParam}}),
				route("GET", "/shelf", "shelf", nil),
				route("POST", "/folders", "createFolder", &plugin.Tool{Name: "create_media_folder", Title: "Add a folder to a client's media library",
					Description: "parent_id: the folder it goes in (blank: the top). New folders start kept from the client (locked): nothing in them reaches the client's portal until unlock_media_folder opens one to them.",
					Params:      []plugin.ToolParam{param("client_id", "integer", "Whose library it's in.", true)},
					Wrap:        "folder", Body: `{name (required), parent_id}`}),
				route("PATCH", "/folders/{id}", "updateFolder", &plugin.Tool{Name: "update_media_folder", Title: "Rename or move a media folder",
					Description: "parent_id moves it into another folder of the same library (blank: the top).",
					Wrap:        "folder", Body: `{name, parent_id}`}),
				route("DELETE", "/folders/{id}", "deleteFolder", &plugin.Tool{Name: "delete_media_folder", Title: "Delete an empty media folder",
					Description: "Only once nothing is in it: move its files (move_media_file) and folders out first."}),
				route("POST", "/folders/{folder_id}/lock", "lock", &plugin.Tool{Name: "lock_media_folder", Title: "Keep a media folder from the client",
					Description: "It and everything in it, however deep, stops reaching the client's portal: files shared there are unshared (and remembered), and none can be shared while it's locked."}),
				route("DELETE", "/folders/{folder_id}/lock", "unlock", &plugin.Tool{Name: "unlock_media_folder", Title: "Open a media folder to the client again",
					Description: "The files locking it unshared are shared again, unless a folder above is still locked.",
					Confirm:     "Unlocking shows the files that were shared before it was locked to the client in their portal again."}),
				{Method: "POST", Path: "/uploads", Export: "upload", MaxBody: 10 << 20, Tool: &plugin.Tool{Name: "upload_media_files", Title: "Add files to a client's media library",
					Description: "folder_id: the folder they go in (blank: the top). They're internal until shared (set_document_visibility). Each file is {filename, content_base64, content_type}; 10 MB in all a call.",
					Params:      []plugin.ToolParam{param("client_id", "integer", "Whose library they go in.", true), param("folder_id", "integer", "The folder they go in (blank: the top).", false)},
					Wrap:        "document", Body: `{files (required): [{filename, content_base64, content_type}]}`}},
				route("GET", "/files/{id}", "showFile", &plugin.Tool{Name: "show_media_file", Title: "Show a file in a media library",
					Description: "id: the file's document id (show_media_library lists them). Its name, title, alt text, caption, credit, size, folder, where it's kept and whether the client sees it."}),
				route("PATCH", "/files/{id}", "updateFile", &plugin.Tool{Name: "update_media_file", Title: "Change a media file's details",
					Description: "filename renames the stored file (its extension stays); title is shown instead of the file name; alt_text describes an image for anyone who can't see it; caption and credit as they'd be printed. Blank clears one.",
					Wrap:        "asset", Body: `{filename, title, alt_text, caption, credit}`}),
				route("POST", "/documents/{document_id}/move", "move", &plugin.Tool{Name: "move_media_file", Title: "Move a file to another media folder",
					Description: "document_id: the file (show_media_library lists them); folder_id: where it goes (blank: the top of the library). Moved into a locked folder, a shared file is unshared.",
					Params:      []plugin.ToolParam{param("folder_id", "integer", "Where it goes (blank: the top).", false)}}),
				// The client's own view, in their portal.
				{Method: "GET", Path: "/portal/library", Export: "portalLibrary", Portal: true, Tool: &plugin.Tool{Name: "portal_library", Title: "Your library",
					Description: "The files shared with you, in their folders: folder_id for one folder (blank: the top).",
					Query:       []plugin.ToolParam{param("folder_id", "integer", "The folder to open (blank: the top).", false)}}},
				{Method: "GET", Path: "/portal/status", Export: "portalStatus", Portal: true},
			},
			Nav: &plugin.NavPage{Label: "Media", Path: "/media", Icon: "images"},
		},
		Handlers: map[string]plugin.Handler{
			"index": index, "library": showLibrary, "shelf": shelfRoute, "createFolder": createFolder, "updateFolder": updateFolder,
			"deleteFolder": deleteFolder, "lock": lockFolder, "unlock": unlockFolder, "upload": upload, "showFile": showFile,
			"updateFile": updateFile, "move": moveFile, "portalLibrary": portalLibrary, "portalStatus": portalStatus,
		},
		OnEvent:      onEvent,
		CheckSharing: checkSharing,
	}
}

// onEvent clears a deleted client's library: its folders and where its
// files sat (the files went with the client).
func onEvent(ctx context.Context, api *plugin.API, event string, data json.RawMessage) error {
	if event != "client.deleted" {
		return nil
	}
	var ev struct {
		SubjectID int64 `json:"subject_id"`
	}
	if err := json.Unmarshal(data, &ev); err != nil || ev.SubjectID == 0 {
		return err
	}
	return api.Tx(ctx, func(tx plugin.Querier) error {
		if _, err := tx.Exec(ctx, `DELETE FROM media_placements WHERE folder_id IN (SELECT id FROM media_folders WHERE client_id = ?)`, ev.SubjectID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM media_folders WHERE client_id = ?`, ev.SubjectID)
		return err
	})
}

// ---- small helpers -------------------------------------------------------------

// now is a timestamp as Rails keeps one.
func now() string { return time.Now().UTC().Format("2006-01-02 15:04:05.000000") }

// terms are the install's words (Settings › Names), lowercased where asked.
type terms map[string]map[string]string

func loadTerms(ctx context.Context, api *plugin.API) terms {
	site, err := api.Site(ctx)
	if err != nil || site.Terms == nil {
		return terms{}
	}
	return terms(site.Terms)
}

// term is a thing's word, one or several: "Client", "clients".
func (t terms) term(key string, n int) string {
	form := "one"
	if n != 1 {
		form = "other"
	}
	if w := t[key][form]; w != "" {
		return w
	}
	fallback := map[string]string{"client": "Client", "engagement": "Engagement", "scope_item": "Scope item", "work": "Work", "commitment": "Commitment"}[key]
	if n != 1 {
		return fallback + "s"
	}
	return fallback
}

func (t terms) lower(key string, n int) string { return strings.ToLower(t.term(key, n)) }

func pluralize(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	if stem, ok := strings.CutSuffix(word, "y"); ok {
		return fmt.Sprintf("%d %sies", n, stem)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// humanSize is a byte count as Rails' number_to_human_size says it.
func humanSize(n int64) string {
	units := []string{"Bytes", "KB", "MB", "GB", "TB"}
	f, i := float64(n), 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d Bytes", n)
	}
	format := "%.2f"
	if f >= 100 {
		format = "%.0f"
	} else if f >= 10 {
		format = "%.1f"
	}
	s := fmt.Sprintf(format, f)
	if strings.Contains(s, ".") {
		s = strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
	}
	return s + " " + units[i]
}

// squish is s with its spaces collapsed, as Rails' squish.
func squish(s string) string { return strings.Join(strings.Fields(s), " ") }

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

func num(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		return int64(x), true
	case int64:
		return x, true
	case int:
		return int64(x), true
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n, err == nil
	}
	return 0, false
}

// idParam is a route's {name} segment (or query parameter) as an id.
func idParam(req *plugin.Request, name, what string) (int64, error) {
	s := req.Params[name]
	if s == "" {
		s = req.Query.Get(name)
	}
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0, notFound(what)
	}
	return id, nil
}

// optionalID is an id the caller may leave blank: 0 for none, ok false when
// it isn't an id at all.
func optionalID(v any) (int64, bool) {
	if v == nil || str(v) == "" {
		return 0, true
	}
	id, ok := num(v)
	return id, ok && id > 0
}

// body reads the request's JSON body, unwrapping wrap ({"folder": {…}})
// when it's there, with the top-level keys beside it.
func body(req *plugin.Request, wrap string) (map[string]any, error) {
	out := map[string]any{}
	if len(strings.TrimSpace(string(req.Body))) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(req.Body, &out); err != nil {
		return nil, badRequest("The body isn't JSON.")
	}
	if wrap != "" {
		if inner, ok := out[wrap].(map[string]any); ok {
			for k, v := range out {
				if _, has := inner[k]; !has && k != wrap {
					inner[k] = v
				}
			}
			return inner, nil
		}
	}
	return out, nil
}

// ---- answers that aren't the plugin failing ------------------------------------

type answerError struct {
	status int
	code   string
	msg    string
	errors map[string][]string
}

func (e *answerError) Error() string { return e.msg }

func notFound(what string) error {
	return &answerError{status: http.StatusNotFound, code: "not_found", msg: "Couldn't find " + what + "."}
}

func badRequest(msg string) error {
	return &answerError{status: http.StatusBadRequest, code: "bad_request", msg: msg}
}

func refused(msg string) error {
	return &answerError{status: http.StatusConflict, code: "refused", msg: msg}
}

// invalid is a 422 with Rails' full messages as its message and the
// fields' own beside them.
func invalid(errs map[string][]string, full []string) error {
	return &answerError{status: http.StatusUnprocessableEntity, code: "invalid", msg: strings.Join(full, ", ") + ".", errors: errs}
}

// answer turns a handler's error into its response: one the caller should
// see, or nil (the plugin failed; the core logs it).
func answer(err error) (*plugin.Response, error) {
	if e, ok := errors.AsType[*answerError](err); ok {
		b := map[string]any{"error": e.code, "message": e.msg}
		if e.errors != nil {
			b["errors"] = e.errors
		}
		return plugin.JSON(e.status, b), nil
	}
	if res := plugin.Answer(err); res != nil {
		return res, nil
	}
	return nil, err
}

// handler wraps a handler so the errors it means for the caller answer them.
func handler(fn func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error)) plugin.Handler {
	return func(ctx context.Context, api *plugin.API, req *plugin.Request) (*plugin.Response, error) {
		out, err := fn(ctx, api, req)
		if err != nil {
			return answer(err)
		}
		if res, ok := out.(*plugin.Response); ok {
			return res, nil
		}
		return plugin.JSON(http.StatusOK, out), nil
	}
}
