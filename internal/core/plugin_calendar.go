package core

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
	"github.com/Martin-Business-Consultants/runwellgo/internal/store"
)

// What a plugin reads by date (the calendar's): engagements closed between
// two days, and the values of date fields, each with its record.

// closedBetween is the condition, and its arguments, for engagements closed
// from one day to another (either may be blank), the days in the install's
// zone.
func (e pluginEnv) closedBetween(ctx context.Context, from, to string) (string, any, any, any, any) {
	loc := e.a.zone(ctx)
	bound := func(day string, next bool) any {
		d, err := time.ParseInLocation(time.DateOnly, day, loc)
		if err != nil {
			return nil
		}
		if next {
			d = d.AddDate(0, 0, 1)
		}
		return store.TimeOf(d).DB()
	}
	start, end := bound(from, false), bound(to, true)
	return "e.closed_at IS NOT NULL AND (? IS NULL OR e.closed_at >= ?) AND (? IS NULL OR e.closed_at < ?)", start, start, end, end
}

// customDates are the values of the date fields in use (not archived)
// dated from q.From to q.To, on clients, engagements and work that are
// there, soonest first; q.Status narrows them to one model's fields. Each
// has its field, its record (as its agent ref), and the client and
// engagement it's under.
func (e pluginEnv) customDates(ctx context.Context, q plugin.Query,
	ref func(typ string, id int64, ref, display, path string) map[string]any,
	clientRef func(id int64, name string) map[string]any,
	engagementRef func(id int64, ref, title string) map[string]any,
) ([]map[string]any, error) {
	where := []string{"cf.kind = 'date'", "cf.archived_at IS NULL", "cv.subject_type = cf.model_type", "c.id IS NOT NULL"}
	var args []any
	if q.From != "" {
		where, args = append(where, "cv.value >= ?"), append(args, q.From)
	}
	if q.To != "" {
		where, args = append(where, "cv.value <= ?"), append(args, q.To)
	}
	if q.Status != "" {
		where, args = append(where, "cf.model_type = ?"), append(args, q.Status)
	}
	if q.ClientID != 0 {
		where, args = append(where, "c.id = ?"), append(args, q.ClientID)
	}
	if q.EngagementID != 0 {
		where, args = append(where, "e.id = ?"), append(args, q.EngagementID)
	}
	rows, err := e.a.store.QueryContext(ctx, `SELECT cv.id, substr(cv.value, 1, 10), cf.id, cf.key, cf.label, cf.model_type, cf.client_visible, cv.subject_id,
			COALESCE(t.title, ''), COALESCE(t.status, ''), c.id, c.name, e.id, e.ref, e.title, e.closed_at IS NULL
		FROM custom_values cv JOIN custom_fields cf ON cf.id = cv.custom_field_id
		LEFT JOIN todos t ON cf.model_type = 'Todo' AND t.id = cv.subject_id
		LEFT JOIN engagements e ON e.id = CASE cf.model_type WHEN 'Engagement' THEN cv.subject_id WHEN 'Todo' THEN t.engagement_id END
		LEFT JOIN clients c ON c.id = CASE cf.model_type WHEN 'Client' THEN cv.subject_id ELSE e.client_id END
		WHERE `+strings.Join(where, " AND ")+` ORDER BY cv.value, cf.position, cv.id LIMIT `+strconv.Itoa(q.Limit), args...)
	if err != nil {
		return nil, err
	}
	return store.ScanAll(rows, func(r *sql.Rows) (map[string]any, error) {
		var id, fieldID, subjectID, clientID int64
		var date, key, label, model, title, status, client string
		var visible bool
		var engID sql.NullInt64
		var eref, etitle sql.NullString
		var open sql.NullBool
		if err := r.Scan(&id, &date, &fieldID, &key, &label, &model, &visible, &subjectID, &title, &status, &clientID, &client, &engID, &eref, &etitle, &open); err != nil {
			return nil, err
		}
		o := map[string]any{"type": "CustomDate", "id": id, "date": date,
			"field":  map[string]any{"id": fieldID, "key": key, "label": label, "model_type": model, "client_visible": visible},
			"client": clientRef(clientID, client), "engagement": nil}
		if engID.Valid {
			o["engagement"] = engagementRef(engID.Int64, eref.String, etitle.String)
			o["engagement_open"] = open.Bool
		}
		switch model {
		case "Client":
			o["subject"] = clientRef(clientID, client)
		case "Engagement":
			o["subject"] = engagementRef(engID.Int64, eref.String, etitle.String)
		default:
			s := ref("Todo", subjectID, "", title, fmt.Sprintf("/work/%d", subjectID))
			s["status"] = status
			o["subject"] = s
		}
		return o, nil
	})
}
