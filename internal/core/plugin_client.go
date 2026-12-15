package core

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Martin-Business-Consultants/runwellgo/internal/apierr"
	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
	"github.com/Martin-Business-Consultants/runwellgo/internal/store"
)

// addClient makes the client a plugin won (a lead), or adds to one on
// file: its people as contacts, a note with the story so far and a first
// piece of work, each as create_client, create_contact, add_note and
// create_work would, in the one write.
func (e pluginEnv) addClient(ctx context.Context, t *Tx, key string, w plugin.NewClient) (map[string]any, error) {
	a := e.a
	inv := apierr.Invalid{}
	clientID, name := w.ClientID, strings.TrimSpace(w.Name)
	if clientID != 0 {
		if err := t.QueryRow(`SELECT name FROM clients WHERE id = ?`, clientID).Scan(&name); isNoRows(err) {
			return nil, notFound("client")
		} else if err != nil {
			return nil, err
		}
	} else if name == "" {
		inv.Add("name", "can't be blank")
	} else if n, err := store.Count(ctx, t, `SELECT count(*) FROM clients WHERE name = ? COLLATE NOCASE`, name); err != nil {
		return nil, err
	} else if n > 0 {
		inv.Add("name", "has already been taken")
	}
	var work map[string]any
	if strings.TrimSpace(w.Work.Title) != "" {
		var err error
		work, err = a.engagementParams(ctx, map[string]any{"client_id": clientID, "title": w.Work.Title, "label": w.Work.Label,
			"shape": w.Work.Shape, "description": w.Work.Description}, false)
		if bad, ok := errors.AsType[*apierr.Error](err); ok {
			for field, msgs := range bad.Errors {
				if field == "client" && clientID == 0 {
					continue // the client is made below
				}
				for _, m := range msgs {
					inv.Add("work."+field, m)
				}
			}
		} else if err != nil {
			return nil, err
		}
	}
	if err := inv.Err(); err != nil {
		return nil, err
	}
	now := store.Now().DB()
	if clientID == 0 {
		var err error
		clientID, err = t.Insert(`INSERT INTO clients (name, status, internal, created_at, updated_at) VALUES (?, 'active', 0, ?, ?)`, name, now, now)
		if err != nil {
			return nil, err
		}
		t.Reindex("Client", clientID)
		if err := t.Event("Client", clientID, "client.created", map[string]any{"plugin": key}); err != nil {
			return nil, err
		}
	}
	contactIDs, err := addPeople(t, clientID, w.People)
	if err != nil {
		return nil, err
	}
	if plainText(w.Note) != "" {
		if _, err := e.addNote(t, key, plugin.Note{Record: fmt.Sprintf("Client:%d", clientID), Body: w.Note, Kind: "internal"}); err != nil {
			return nil, err
		}
	}
	out := map[string]any{"type": "Client", "id": clientID, "name": name, "record": fmt.Sprintf("Client:%d", clientID), "contact_ids": contactIDs}
	if work != nil {
		work["client_id"] = clientID
		id, ref, _, err := t.insertEngagement(work, nil)
		if err != nil {
			return nil, err
		}
		out["work"] = map[string]any{"id": id, "ref": ref, "title": work["title"]}
	}
	return out, nil
}

// addPeople adds a won client's people as contacts who can approve: one
// whose email is already on the client is kept as it is; one whose email
// is another client's comes without it, rather than failing the win.
func addPeople(t *Tx, clientID int64, people []plugin.NewContact) ([]int64, error) {
	now := store.Now().DB()
	ids := []int64{}
	for _, p := range people {
		p.Name, p.Email = strings.TrimSpace(p.Name), strings.ToLower(strings.TrimSpace(p.Email))
		if p.Name == "" {
			p.Name = p.Email
		}
		if p.Name == "" {
			continue
		}
		if p.Email != "" {
			var have, onClient int64
			switch err := t.QueryRow(`SELECT id, client_id FROM contacts WHERE email = ?`, p.Email).Scan(&have, &onClient); {
			case err == nil && onClient == clientID:
				ids = append(ids, have)
				continue
			case err == nil || !validEmail(p.Email):
				p.Email = ""
			case !isNoRows(err):
				return nil, err
			}
		}
		id, err := t.Insert(`INSERT INTO contacts (client_id, name, role, email, phone, portal_access, can_approve, created_at, updated_at) VALUES (?, ?, ?, ?, ?, 0, 1, ?, ?)`,
			clientID, p.Name, nullable(strings.TrimSpace(p.Role)), nullable(p.Email), nullable(strings.TrimSpace(p.Phone)), now, now)
		if err != nil {
			return nil, err
		}
		t.Reindex("Contact", id)
		ids = append(ids, id)
	}
	return ids, nil
}
