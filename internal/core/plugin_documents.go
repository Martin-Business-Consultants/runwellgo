package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Martin-Business-Consultants/runwellgo/internal/apierr"
	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
	"github.com/Martin-Business-Consultants/runwellgo/internal/store"
)

// The core's documents as a plugin reads, keeps and changes them
// (plugin/documents.go): a client's library is every Document on the
// client, its engagements, their scope items and their work, whichever of
// them it's on. Writes go through the core's own document verbs
// (addDocument, the switch updateDocument flips), in one write, with the
// event the core records and search reindexed.

// documentSubjects are what a plugin can keep a document on: the records
// in a client's library.
var documentSubjects = map[string]string{"Client": "clients", "Engagement": "engagements", "ScopeItem": "scope_items", "Todo": "todos"}

// documentLibrary is each document's client (whose library it's in) and
// whether what it's on shows in their portal (a piece of work the client
// can't see keeps its files from them too, as the portal's download does).
// Requests' files aren't in a library.
const documentLibrary = `SELECT d.id AS id, CASE d.documentable_type
		WHEN 'Client' THEN d.documentable_id
		WHEN 'Engagement' THEN (SELECT client_id FROM engagements WHERE id = d.documentable_id)
		WHEN 'ScopeItem' THEN (SELECT e.client_id FROM scope_items s JOIN agreement_versions v ON v.id = s.agreement_version_id JOIN engagements e ON e.id = v.engagement_id WHERE s.id = d.documentable_id)
		WHEN 'Todo' THEN (SELECT e.client_id FROM todos t JOIN engagements e ON e.id = t.engagement_id WHERE t.id = d.documentable_id)
	END AS client_id,
	CASE d.documentable_type WHEN 'Todo' THEN (SELECT client_visible FROM todos WHERE id = d.documentable_id) ELSE 1 END AS subject_shown
	FROM documents d`

// documents answers q's documents (Records, Type "Document"), newest
// first: ID or IDs, or ClientID for one client's library (every client's
// when 0), shared only when Status is "shared".
func (e pluginEnv) documents(ctx context.Context, db store.Querier, q plugin.Query) ([]map[string]any, error) {
	a := e.a
	where, args := []string{"lib.client_id IS NOT NULL"}, []any{}
	if q.ID != 0 {
		where, args = append(where, "d.id = ?"), append(args, q.ID)
	}
	if len(q.IDs) > 0 {
		where, args = append(where, "d.id IN ("+store.Placeholders(len(q.IDs))+")"), append(args, idArgs(q.IDs)...)
	}
	if q.ClientID != 0 {
		where, args = append(where, "lib.client_id = ?"), append(args, q.ClientID)
	}
	if q.Status == "shared" {
		where = append(where, "d.client_visible = 1 AND lib.subject_shown = 1")
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 100
	}
	rows, err := db.QueryContext(ctx, `SELECT d.id, d.documentable_type, d.documentable_id, d.client_visible, lib.subject_shown, d.created_at,
			COALESCE(d.uploaded_by_id, 0), COALESCE(NULLIF(u.name, ''), u.email_address, ''), COALESCE(d.uploaded_by_contact_id, 0), COALESCE(ct.name, ''),
			COALESCE(b.filename, ''), COALESCE(b.content_type, ''), COALESCE(b.byte_size, 0), COALESCE(b.metadata, ''),
			c.id, c.name, c.status, c.internal,
			CASE d.documentable_type WHEN 'Client' THEN c.name
				WHEN 'Engagement' THEN (SELECT title FROM engagements WHERE id = d.documentable_id)
				WHEN 'ScopeItem' THEN (SELECT description FROM scope_items WHERE id = d.documentable_id)
				WHEN 'Todo' THEN (SELECT title FROM todos WHERE id = d.documentable_id) END,
			COALESCE(CASE d.documentable_type WHEN 'Engagement' THEN d.documentable_id
				WHEN 'ScopeItem' THEN (SELECT v.engagement_id FROM scope_items s JOIN agreement_versions v ON v.id = s.agreement_version_id WHERE s.id = d.documentable_id)
				WHEN 'Todo' THEN (SELECT engagement_id FROM todos WHERE id = d.documentable_id) END, 0)
		FROM (`+documentLibrary+`) lib JOIN documents d ON d.id = lib.id JOIN clients c ON c.id = lib.client_id
		LEFT JOIN users u ON u.id = d.uploaded_by_id LEFT JOIN contacts ct ON ct.id = d.uploaded_by_contact_id
		LEFT JOIN active_storage_attachments x ON x.record_type = 'Document' AND x.record_id = d.id AND x.name = 'file'
		LEFT JOIN active_storage_blobs b ON b.id = x.blob_id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY d.created_at DESC, d.id DESC LIMIT `+strconv.Itoa(limit), args...)
	if err != nil {
		return nil, err
	}
	type doc struct {
		id, subjectID, uploaderID, contactID, size, clientID, engagementID int64
		subjectType, uploader, contact, filename, contentType, meta        string
		clientName, clientStatus                                           string
		subjectName                                                        sql.NullString
		visible, shown, internal                                           bool
		at                                                                 store.Time
	}
	docs, err := store.ScanAll(rows, func(r *sqlRows) (doc, error) {
		var d doc
		err := r.Scan(&d.id, &d.subjectType, &d.subjectID, &d.visible, &d.shown, &d.at, &d.uploaderID, &d.uploader, &d.contactID, &d.contact,
			&d.filename, &d.contentType, &d.size, &d.meta, &d.clientID, &d.clientName, &d.clientStatus, &d.internal, &d.subjectName, &d.engagementID)
		return d, err
	})
	if err != nil {
		return nil, err
	}
	// The engagements they're on, by id, in one read.
	engagements := map[int64][2]string{}
	var eids []int64
	for _, d := range docs {
		if d.engagementID != 0 {
			if _, ok := engagements[d.engagementID]; !ok {
				engagements[d.engagementID] = [2]string{}
				eids = append(eids, d.engagementID)
			}
		}
	}
	if len(eids) > 0 {
		rows, err := db.QueryContext(ctx, `SELECT id, ref, title FROM engagements WHERE id IN (`+store.Placeholders(len(eids))+`)`, idArgs(eids)...)
		if err != nil {
			return nil, err
		}
		if _, err := store.ScanAll(rows, func(r *sqlRows) (bool, error) {
			var id int64
			var ref, title string
			err := r.Scan(&id, &ref, &title)
			engagements[id] = [2]string{ref, title}
			return true, err
		}); err != nil {
			return nil, err
		}
	}
	base := a.BaseURL()
	out := make([]map[string]any, 0, len(docs))
	for _, d := range docs {
		ref := func(typ string, id int64, display, path string) map[string]any {
			return map[string]any{"type": typ, "id": id, "record": fmt.Sprintf("%s:%d", typ, id), "display_name": display, "url": base + path, "path": path}
		}
		client := ref("Client", d.clientID, d.clientName, fmt.Sprintf("/clients/%d", d.clientID))
		client["name"], client["status"], client["internal"] = d.clientName, d.clientStatus, d.internal
		var engagement map[string]any
		if e, ok := engagements[d.engagementID]; ok && d.engagementID != 0 {
			engagement = ref("Engagement", d.engagementID, e[0]+" "+e[1], "/engagements/"+url.PathEscape(e[0]))
			engagement["ref"], engagement["title"] = e[0], e[1]
		}
		var keptOn map[string]any
		switch d.subjectType {
		case "Client":
			keptOn = client
		case "Engagement":
			keptOn = engagement
		case "ScopeItem":
			keptOn = ref("ScopeItem", d.subjectID, d.subjectName.String, fmt.Sprintf("/scope_items/%d", d.subjectID))
		case "Todo":
			keptOn = ref("Todo", d.subjectID, d.subjectName.String, fmt.Sprintf("/work/%d", d.subjectID))
		}
		var uploader, contact any
		if d.uploaderID != 0 {
			uploader = map[string]any{"id": d.uploaderID, "name": d.uploader}
		}
		if d.contactID != 0 {
			contact = map[string]any{"id": d.contactID, "name": d.contact}
		}
		path := fmt.Sprintf("/api/documents/%d/file", d.id)
		o := map[string]any{"type": "Document", "id": d.id, "record": fmt.Sprintf("Document:%d", d.id), "display_name": d.filename,
			"filename": d.filename, "content_type": d.contentType, "byte_size": d.size,
			"client_visible": d.visible, "in_portal": d.visible && d.shown, "created_at": d.at.Time.UTC().Format("2006-01-02T15:04:05Z"),
			"uploaded_by": uploader, "uploaded_by_contact": contact,
			"client": client, "engagement": engagement, "kept_on": keptOn,
			"file_path": path, "download_url": base + path, "portal_url": fmt.Sprintf("%s/api/portal/documents/%d", base, d.id)}
		// An image's size, when the file was analyzed (Active Storage did).
		var meta struct {
			Width  int `json:"width"`
			Height int `json:"height"`
		}
		if d.meta != "" && json.Unmarshal([]byte(d.meta), &meta) == nil && meta.Width > 0 {
			o["width"], o["height"] = meta.Width, meta.Height
		}
		out = append(out, o)
	}
	return out, nil
}

// addPluginDocuments keeps a plugin's files on a record, internal, as the
// core's own upload does: document.added on the record (when it keeps a
// history), with the plugin's payload and its key.
func (e pluginEnv) addPluginDocuments(t *Tx, key string, d plugin.NewDocuments) (map[string]any, error) {
	typ, subjectID, err := pluginSubject(t, d.Record, documentSubjects)
	if err != nil {
		return nil, err
	}
	if len(d.Files) == 0 {
		return nil, &apierr.Error{Status: 422, Code: "refused", Message: "Choose a file to upload."}
	}
	var uploader any
	if t.Actor != nil {
		if uid := t.Actor.UserID(); uid != 0 {
			uploader = uid
		}
	}
	var ids []int64
	var names []any
	for _, f := range d.Files {
		name := strings.TrimSpace(f.Filename)
		if name == "" || f.Body == nil {
			inv := apierr.Invalid{}
			inv.Add("files", "need a name and the file")
			return nil, inv.Err()
		}
		id, stored, err := t.addDocument(typ, subjectID, name, f.ContentType, f.Body, uploader, nil, false)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
		names = append(names, stored)
	}
	if slices.Contains(eventfulSubjects, typ) {
		payload := maps.Clone(d.Payload)
		if payload == nil {
			payload = map[string]any{}
		}
		payload["files"], payload["plugin"] = names, key
		if err := t.Event(typ, subjectID, "document.added", payload); err != nil {
			return nil, err
		}
	}
	docs, err := e.documents(t.Ctx, t, plugin.Query{IDs: ids, Limit: len(ids)})
	return map[string]any{"documents": docs}, err
}

var pathSeparators = regexp.MustCompile(`[/\\]`)

// changePluginDocuments renames documents' files (their extensions kept)
// and shares them or stops, as the core's switch does, after asking the
// plugins whether each may be shared.
func (e pluginEnv) changePluginDocuments(t *Tx, changes []plugin.DocumentChange) (map[string]any, error) {
	var ids []int64
	for _, ch := range changes {
		list, err := e.documents(t.Ctx, t, plugin.Query{ID: ch.ID, Limit: 1})
		if err != nil {
			return nil, err
		}
		if len(list) == 0 {
			return nil, notFound("document")
		}
		ids = append(ids, ch.ID)
		if ch.Filename != nil {
			if err := t.renameDocument(ch.ID, str(list[0]["filename"]), *ch.Filename); err != nil {
				return nil, err
			}
		}
		if ch.ClientVisible != nil {
			if *ch.ClientVisible {
				if err := e.a.plugins.CheckSharing(t.Ctx, fmt.Sprintf("Document:%d", ch.ID)); err != nil {
					return nil, err
				}
			}
			if err := t.update("documents", ch.ID, map[string]any{"client_visible": *ch.ClientVisible}); err != nil {
				return nil, err
			}
		}
	}
	docs, err := e.documents(t.Ctx, t, plugin.Query{IDs: ids, Limit: max(len(ids), 1)})
	return map[string]any{"documents": docs}, err
}

// renameDocument names a document's stored file name, the extension it
// has kept: "Brief" or "Brief.pdf" for brief.pdf is Brief.pdf. A blank
// name, or the one it has, changes nothing.
func (t *Tx) renameDocument(id int64, current, name string) error {
	ext := ""
	if i := strings.LastIndex(current, "."); i > 0 {
		ext = current[i:]
	}
	base := strings.Join(strings.Fields(pathSeparators.ReplaceAllString(strings.TrimSuffix(strings.TrimSpace(name), ext), "-")), " ")
	if base == "" || base+ext == current {
		return nil
	}
	if _, err := t.Exec(`UPDATE active_storage_blobs SET filename = ? WHERE id = (SELECT blob_id FROM active_storage_attachments
		WHERE record_type = 'Document' AND record_id = ? AND name = 'file' ORDER BY id DESC LIMIT 1)`, base+ext, id); err != nil {
		return err
	}
	if _, err := t.Exec(`UPDATE documents SET updated_at = ? WHERE id = ?`, store.Now().DB(), id); err != nil {
		return err
	}
	t.Reindex("Document", id)
	return nil
}
