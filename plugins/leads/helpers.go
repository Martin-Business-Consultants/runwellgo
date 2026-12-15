package leads

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// ---- small things ---------------------------------------------------------------

func now() string { return time.Now().UTC().Format("2006-01-02 15:04:05.000000") }

// parseTime reads a timestamp as SQLite keeps it.
func parseTime(s string) time.Time {
	for _, layout := range []string{"2006-01-02 15:04:05.999999", time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05.999999"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// iso is a stored timestamp as JSON shows them, or nil.
func iso(s string) any {
	if s == "" {
		return nil
	}
	if t := parseTime(s); !t.IsZero() {
		return t.Format(time.RFC3339)
	}
	return s
}

func money(cents int64) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	whole := strconv.FormatInt(cents/100, 10)
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return fmt.Sprintf("%s$%s.%02d", sign, b.String(), cents%100)
}

func token() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func intParam(req *plugin.Request, name string) (int64, error) {
	s := req.Params[name]
	if s == "" {
		s = req.Query.Get(name)
	}
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0, notFound("that")
	}
	return id, nil
}

// body is the request's JSON object; with wrap, what's under it (fields
// beside it fill in what it lacks, as Rails params nest).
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
				if k != wrap {
					if _, has := inner[k]; !has {
						inner[k] = v
					}
				}
			}
			return inner, nil
		}
	}
	return out, nil
}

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
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n, err == nil
	}
	return 0, false
}

func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x == "true" || x == "1"
	case float64:
		return x != 0
	}
	return false
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// ---- answers -------------------------------------------------------------------

// answerError is an error the caller should see, as the core answers them.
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
func forbidden(msg string) error {
	return &answerError{status: http.StatusForbidden, code: "forbidden", msg: msg}
}

// invalid is a 422 with the fields' messages, the Rails way.
type fieldErrors map[string][]string

func (f fieldErrors) add(field, msg string) { f[field] = append(f[field], msg) }

func (f fieldErrors) err() error {
	if len(f) == 0 {
		return nil
	}
	return &answerError{status: http.StatusUnprocessableEntity, code: "invalid", msg: "Check the highlighted fields.", errors: f}
}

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

// each runs query and hands fn each row's Scan.
func each(ctx context.Context, q plugin.Querier, fn func(scan func(...any) error) error, query string, args ...any) error {
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows.Scan); err != nil {
			return err
		}
	}
	return rows.Err()
}

// leadsWhere are the leads a WHERE (and ORDER BY …) finds.
func leadsWhere(ctx context.Context, q plugin.Querier, where string, args ...any) ([]*Lead, error) {
	var out []*Lead
	err := each(ctx, q, func(scan func(...any) error) error {
		l, err := scanLead(scan)
		out = append(out, l)
		return err
	}, `SELECT `+leadColumns+` FROM leads_leads WHERE `+where, args...)
	return out, err
}
