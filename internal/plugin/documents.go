package plugin

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/Martin-Business-Consultants/runwellgo/internal/apierr"
)

// The core's documents, as a plugin keeps and arranges them (a media
// library): read with Records (Type "Document", records:read), each the
// file on a client, an engagement, a scope item or a piece of work, with
// the client whose it is; added and changed through the core's own
// document verbs (records:write), so the file is the core's Document,
// shown on its record, searched and served as the core serves it. And a
// hook that may keep a record from the client's portal (CheckSharing).

// Upload is a file to keep: its name, its type and its bytes.
type Upload struct {
	Filename    string
	ContentType string
	Body        io.Reader
}

// NewDocuments are files to keep as Documents on a record ("Client:12",
// an Engagement, ScopeItem or Todo), internal until someone shares them:
// document.added on the record, Payload added to the event's (with the
// plugin named).
type NewDocuments struct {
	Record  string
	Files   []Upload
	Payload map[string]any
}

// DocumentChange changes a Document: Filename renames its stored file (its
// extension stays; blank leaves it), ClientVisible shares it with the
// client in their portal or stops. Nil fields are left as they are.
// Sharing asks every plugin's CheckSharing first, as the core's own
// switch does.
type DocumentChange struct {
	ID            int64
	Filename      *string
	ClientVisible *bool
}

// AddDocuments keeps files on a record (records:write) and answers
// {"documents": [...]}, each as Records reads it.
func (a *API) AddDocuments(ctx context.Context, d NewDocuments) (map[string]any, error) {
	return a.write(ctx, d)
}

// ChangeDocuments changes documents, all in one write (records:write), and
// answers {"documents": [...]}. One refused (sharing a document a plugin
// keeps from the client) changes none.
func (a *API) ChangeDocuments(ctx context.Context, changes ...DocumentChange) (map[string]any, error) {
	return a.write(ctx, changes)
}

// CheckSharing asks the plugins that are on, and hold records:read, whether
// a record ("Document:12") may be shown to its client in their portal: the
// first that answers a reason refuses it (a 422 with that reason). A
// plugin that fails to answer refuses it too, so what it keeps from the
// client never leaks because it was slow.
func (h *Host) CheckSharing(ctx context.Context, record string) error {
	for _, p := range h.List() {
		if !p.Enabled || p.module == nil || p.module.CheckSharing == nil || !p.Granted.RecordsRead {
			continue
		}
		p, api := h.enabled(p.Key, nil)
		if p == nil {
			continue
		}
		var reason string
		err := guard(ctx, "plugin "+p.Key+" sharing", func(ctx context.Context) error {
			var err error
			reason, err = p.module.CheckSharing(ctx, api, record)
			return err
		})
		if err != nil {
			h.log.Warn("plugin sharing check", "plugin", p.Key, "record", record, "err", err)
			return &apierr.Error{Status: http.StatusServiceUnavailable, Code: "failed",
				Message: fmt.Sprintf("Couldn't check with %s whether it may be shared: try again.", p.Name)}
		}
		if reason != "" {
			return &apierr.Error{Status: http.StatusUnprocessableEntity, Code: "invalid", Message: reason,
				Errors: map[string][]string{"client_visible": {reason}}}
		}
	}
	return nil
}
