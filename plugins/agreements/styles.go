package agreements

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// A look (Style): how a document is drawn, on the page and in the PDF alike.
// A layout (classic, modern or minimal), an accent colour, a font, where the
// logo sits, a line under the logo (an address) and one in every page's
// foot. Custom CSS fine-tunes the page only, scoped to the document. One is
// the default; any can be copied and changed. Archived, it stays on what
// already used it.

var (
	layouts       = []string{"classic", "modern", "minimal"}
	layoutLabels  = map[string]string{"classic": "Classic", "modern": "Modern", "minimal": "Minimal"}
	fonts         = []string{"sans", "serif"}
	fontLabels    = map[string]string{"sans": "Sans serif", "serif": "Serif"}
	logoPositions = []string{"left", "center", "right"}
	hexColor      = regexp.MustCompile(`^#[0-9a-f]{6}$`)
)

// Style is a look.
type Style struct {
	ID           int64
	Name         string
	Layout       string
	AccentColor  string
	Font         string
	LogoPosition string
	HeaderText   string
	FooterText   string
	CustomCSS    string
	Default      bool
	ArchivedAt   string
}

// styleStarters are the looks an install starts with.
var styleStarters = []Style{
	{Name: "Classic", Layout: "classic", AccentColor: "#3b47c4", Font: "sans", LogoPosition: "left", Default: true},
	{Name: "Modern", Layout: "modern", AccentColor: "#0f766e", Font: "sans", LogoPosition: "left"},
	{Name: "Formal", Layout: "minimal", AccentColor: "#1f2023", Font: "serif", LogoPosition: "center"},
}

// fallbackStyle draws a document when every look is gone.
var fallbackStyle = &Style{Name: "Classic", Layout: "classic", AccentColor: "#3b47c4", Font: "sans", LogoPosition: "left"}

const styleColumns = `id, name, layout, accent_color, font, logo_position, COALESCE(header_text, ''), COALESCE(footer_text, ''), COALESCE(custom_css, ''), "default", COALESCE(archived_at, '')`

func scanStyle(r interface{ Scan(...any) error }) (*Style, error) {
	var s Style
	err := r.Scan(&s.ID, &s.Name, &s.Layout, &s.AccentColor, &s.Font, &s.LogoPosition, &s.HeaderText, &s.FooterText, &s.CustomCSS, &s.Default, &s.ArchivedAt)
	return &s, err
}

// ensureStyles makes the starting looks the first time anyone needs one
// (never again once there are any, so deleting them all doesn't bring them
// back: archiving keeps them out of sight).
func ensureStyles(ctx context.Context, api *plugin.API) error {
	var n int
	if err := api.QueryRow(ctx, `SELECT count(*) FROM agreements_styles`).Scan(&n); err != nil || n > 0 {
		return err
	}
	return api.Tx(ctx, func(tx plugin.Querier) error {
		for _, s := range styleStarters {
			t := now()
			if _, err := tx.Exec(ctx, `INSERT INTO agreements_styles (name, layout, accent_color, font, logo_position, "default", created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				s.Name, s.Layout, s.AccentColor, s.Font, s.LogoPosition, s.Default, t, t); err != nil {
				return err
			}
		}
		return nil
	})
}

func allStyles(ctx context.Context, api *plugin.API) ([]*Style, error) {
	if err := ensureStyles(ctx, api); err != nil {
		return nil, err
	}
	rows, err := api.Query(ctx, `SELECT `+styleColumns+` FROM agreements_styles ORDER BY "default" DESC, name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Style
	for rows.Next() {
		s, err := scanStyle(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func styleByID(ctx context.Context, api *plugin.API, id int64) (*Style, error) {
	s, err := scanStyle(api.QueryRow(ctx, `SELECT `+styleColumns+` FROM agreements_styles WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, notFound("that look")
	}
	return s, err
}

// defaultStyle is the look for documents and templates without one.
func defaultStyle(ctx context.Context, api *plugin.API) (*Style, error) {
	list, err := allStyles(ctx, api)
	if err != nil {
		return nil, err
	}
	for _, s := range list {
		if s.Default && s.ArchivedAt == "" {
			return s, nil
		}
	}
	for _, s := range list {
		if s.ArchivedAt == "" {
			return s, nil
		}
	}
	if len(list) > 0 {
		return list[0], nil
	}
	return fallbackStyle, nil
}

// look is the style a document or template is drawn in: its own, or the default.
func look(ctx context.Context, api *plugin.API, id int64) (*Style, error) {
	if id != 0 {
		if s, err := styleByID(ctx, api, id); err == nil {
			return s, nil
		} else if !isNotFound(err) {
			return nil, err
		}
	}
	return defaultStyle(ctx, api)
}

func isNotFound(err error) bool {
	e, ok := errors.AsType[*answerError](err)
	return ok && e.status == http.StatusNotFound
}

// CSSClass is the page's class for this look; custom CSS nests under it.
func (s *Style) CSSClass() string { return fmt.Sprintf("agreements-paper--style-%d", s.ID) }

// Stylesheet is the look's own CSS: its accent and custom CSS, inside its class.
func (s *Style) Stylesheet() string {
	css := strings.TrimSpace(s.CustomCSS)
	return fmt.Sprintf(".%s {\n  --agreements-accent: %s;\n%s\n}\n", s.CSSClass(), s.AccentColor, indent(css))
}

func indent(s string) string {
	if s == "" {
		return ""
	}
	return "  " + strings.ReplaceAll(s, "\n", "\n  ")
}

func styleJSON(s *Style, uses int) map[string]any {
	return map[string]any{
		"id": s.ID, "record": fmt.Sprintf("Agreements::Style:%d", s.ID), "name": s.Name,
		"layout": s.Layout, "layout_label": layoutLabels[s.Layout], "accent_color": s.AccentColor,
		"font": s.Font, "font_label": fontLabels[s.Font], "logo_position": s.LogoPosition,
		"header_text": nullStr(s.HeaderText), "footer_text": nullStr(s.FooterText), "custom_css": nullStr(s.CustomCSS),
		"default": s.Default, "archived": s.ArchivedAt != "", "archived_at": iso(s.ArchivedAt),
		"css_class": s.CSSClass(), "stylesheet": s.Stylesheet(), "used_by": uses,
	}
}

// styleUses is how many documents and templates use each look.
func styleUses(ctx context.Context, api *plugin.API) (map[int64]int, error) {
	rows, err := api.Query(ctx, `SELECT style_id, count(*) FROM (SELECT style_id FROM agreements_agreements WHERE style_id IS NOT NULL
		UNION ALL SELECT style_id FROM agreements_templates WHERE style_id IS NOT NULL) GROUP BY style_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// ---- checking what's written ------------------------------------------------------

// applyStyle sets the fields in from in onto s, checking them as the Rails
// model does.
func applyStyle(s *Style, in map[string]any) error {
	errs := fieldErrors{}
	if v, ok := in["name"]; ok {
		s.Name = str(v)
	}
	if v, ok := in["layout"]; ok {
		s.Layout = str(v)
	}
	if v, ok := in["accent_color"]; ok {
		c := strings.ToLower(str(v))
		if c != "" && !strings.HasPrefix(c, "#") {
			c = "#" + c
		}
		s.AccentColor = c
	}
	if v, ok := in["font"]; ok {
		s.Font = str(v)
	}
	if v, ok := in["logo_position"]; ok {
		s.LogoPosition = str(v)
	}
	if v, ok := in["header_text"]; ok {
		s.HeaderText = str(v)
	}
	if v, ok := in["footer_text"]; ok {
		s.FooterText = str(v)
	}
	if v, ok := in["custom_css"]; ok {
		s.CustomCSS = strings.TrimSpace(fmt.Sprint(nilString(v)))
	}
	if v, ok := in["default"]; ok {
		s.Default = truthy(v)
	}
	switch {
	case s.Name == "":
		errs.add("name", "can't be blank")
	case len([]rune(s.Name)) > 80:
		errs.add("name", "is too long (maximum is 80 characters)")
	}
	if !slices.Contains(layouts, s.Layout) {
		errs.add("layout", "is not included in the list")
	}
	if !slices.Contains(fonts, s.Font) {
		errs.add("font", "is not included in the list")
	}
	if !slices.Contains(logoPositions, s.LogoPosition) {
		errs.add("logo_position", "is not included in the list")
	}
	if !hexColor.MatchString(s.AccentColor) {
		errs.add("accent_color", "should be a colour like #3b47c4")
	}
	if len([]rune(s.HeaderText)) > 200 {
		errs.add("header_text", "is too long (maximum is 200 characters)")
	}
	if len([]rune(s.FooterText)) > 200 {
		errs.add("footer_text", "is too long (maximum is 200 characters)")
	}
	for _, msg := range cssProblems(s.CustomCSS) {
		errs.add("custom_css", msg)
	}
	return errs.err()
}

func nilString(v any) any {
	if v == nil {
		return ""
	}
	return v
}

var cssURL = regexp.MustCompile(`(?i)url\(\s*['"]?([^'")\s]*)`)

// cssProblems keeps custom CSS a theme for one document, not a way into the
// page: no imports, no outside files, no markup, and braces that balance so
// it stays inside the document's class.
func cssProblems(css string) []string {
	if strings.TrimSpace(css) == "" {
		return nil
	}
	var out []string
	if strings.Contains(strings.ToLower(css), "@import") {
		out = append(out, "can’t import other stylesheets")
	}
	for _, m := range cssURL.FindAllStringSubmatch(css, -1) {
		if !strings.HasPrefix(m[1], "data:") {
			out = append(out, "can only use data: URLs")
			break
		}
	}
	if strings.Contains(css, "<") {
		out = append(out, "can’t contain markup")
	}
	depth := 0
	for _, c := range css {
		switch c {
		case '{':
			depth++
		case '}':
			depth--
		}
		if depth < 0 {
			break
		}
	}
	if depth != 0 {
		out = append(out, "has braces that don’t match")
	}
	if len(css) > 20000 {
		out = append(out, "is too long")
	}
	return out
}

// saveStyle writes s (new when its ID is 0) and keeps one default.
func saveStyle(ctx context.Context, api *plugin.API, s *Style) error {
	return api.Tx(ctx, func(tx plugin.Querier) error {
		t := now()
		if s.ID == 0 {
			res, err := tx.Exec(ctx, `INSERT INTO agreements_styles (name, layout, accent_color, font, logo_position, header_text, footer_text, custom_css, "default", created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, s.Name, s.Layout, s.AccentColor, s.Font, s.LogoPosition, nullStr(s.HeaderText), nullStr(s.FooterText), nullStr(s.CustomCSS), s.Default, t, t)
			if err != nil {
				return err
			}
			s.ID, _ = res.LastInsertId()
		} else if _, err := tx.Exec(ctx, `UPDATE agreements_styles SET name = ?, layout = ?, accent_color = ?, font = ?, logo_position = ?, header_text = ?, footer_text = ?, custom_css = ?, "default" = ?, updated_at = ? WHERE id = ?`,
			s.Name, s.Layout, s.AccentColor, s.Font, s.LogoPosition, nullStr(s.HeaderText), nullStr(s.FooterText), nullStr(s.CustomCSS), s.Default, t, s.ID); err != nil {
			return err
		}
		if s.Default {
			_, err := tx.Exec(ctx, `UPDATE agreements_styles SET "default" = 0 WHERE id <> ? AND "default" = 1`, s.ID)
			return err
		}
		return nil
	})
}

// ---- handlers ----------------------------------------------------------------------

var styles = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	list, err := allStyles(ctx, api)
	if err != nil {
		return nil, err
	}
	uses, err := styleUses(ctx, api)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(list))
	for _, s := range list {
		out = append(out, styleJSON(s, uses[s.ID]))
	}
	return map[string]any{"summary": fmt.Sprintf("%d %s", len(out), plural(len(out), "look", "looks")), "styles": out,
		"layouts": options(layouts, layoutLabels), "fonts": options(fonts, fontLabels),
		"logo_positions": options(logoPositions, map[string]string{"left": "Left", "center": "Centre", "right": "Right"})}, nil
})

func options(keys []string, labels map[string]string) []map[string]any {
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		out = append(out, map[string]any{"value": k, "label": labels[k]})
	}
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func styleAnswer(ctx context.Context, api *plugin.API, s *Style, status int, summary string) (any, error) {
	uses, err := styleUses(ctx, api)
	if err != nil {
		return nil, err
	}
	return plugin.JSON(status, map[string]any{"summary": summary, "style": styleJSON(s, uses[s.ID])}), nil
}

var createStyle = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	in, err := body(req, "style")
	if err != nil {
		return nil, err
	}
	s := &Style{Layout: "classic", AccentColor: "#3b47c4", Font: "sans", LogoPosition: "left"}
	if err := applyStyle(s, in); err != nil {
		return nil, err
	}
	if err := saveStyle(ctx, api, s); err != nil {
		return nil, err
	}
	return styleAnswer(ctx, api, s, http.StatusCreated, "Made the look "+s.Name+".")
})

var updateStyle = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	s, err := styleByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	in, err := body(req, "style")
	if err != nil {
		return nil, err
	}
	if err := applyStyle(s, in); err != nil {
		return nil, err
	}
	if s.Default && s.ArchivedAt != "" {
		return nil, refused("Restore it before making it the default.")
	}
	if err := saveStyle(ctx, api, s); err != nil {
		return nil, err
	}
	return styleAnswer(ctx, api, s, http.StatusOK, "Saved the look "+s.Name+".")
})

var deleteStyle = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	s, err := styleByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	uses, err := styleUses(ctx, api)
	if err != nil {
		return nil, err
	}
	switch {
	case s.Default:
		return nil, refused("The default look can’t be deleted. Make another the default first.")
	case uses[s.ID] > 0:
		return nil, refused("Documents or templates use it: archive it instead.")
	}
	if _, err := api.Exec(ctx, `DELETE FROM agreements_styles WHERE id = ?`, s.ID); err != nil {
		return nil, err
	}
	return map[string]any{"summary": "Deleted the look " + s.Name + "."}, nil
})

var copyStyle = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	s, err := styleByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	in, err := body(req, "")
	if err != nil {
		return nil, err
	}
	c := *s
	c.ID, c.Default, c.ArchivedAt = 0, false, ""
	c.Name = str(in["name"])
	if c.Name == "" {
		c.Name = s.Name + " copy"
	}
	if err := applyStyle(&c, map[string]any{}); err != nil {
		return nil, err
	}
	if err := saveStyle(ctx, api, &c); err != nil {
		return nil, err
	}
	if _, err := api.Exec(ctx, `UPDATE agreements_styles SET copied_from_id = ? WHERE id = ?`, s.ID, c.ID); err != nil {
		return nil, err
	}
	return styleAnswer(ctx, api, &c, http.StatusCreated, "Copied "+s.Name+" as "+c.Name+".")
})

var archiveStyle = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	return setStyleArchived(ctx, api, req, true)
})

var restoreStyle = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	return setStyleArchived(ctx, api, req, false)
})

func setStyleArchived(ctx context.Context, api *plugin.API, req *plugin.Request, archive bool) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	s, err := styleByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	if archive && s.Default {
		return nil, refused("The default look can’t be archived.")
	}
	var at any
	summary := "Restored the look " + s.Name + "."
	if archive {
		at, summary = now(), "Archived the look "+s.Name+"."
	}
	if _, err := api.Exec(ctx, `UPDATE agreements_styles SET archived_at = ?, updated_at = ? WHERE id = ?`, at, now(), s.ID); err != nil {
		return nil, err
	}
	if s, err = styleByID(ctx, api, id); err != nil {
		return nil, err
	}
	return styleAnswer(ctx, api, s, http.StatusOK, summary)
}

// previewStyle is a sample document drawn in the look, as a PDF.
var previewStyle = handler(func(ctx context.Context, api *plugin.API, req *plugin.Request) (any, error) {
	id, err := intParam(req, "id")
	if err != nil {
		return nil, err
	}
	s, err := styleByID(ctx, api, id)
	if err != nil {
		return nil, err
	}
	d := sampleDocument(s)
	pdf, err := renderPDF(ctx, api, d, false)
	if err != nil {
		return nil, err
	}
	return pdfResponse(pdf, "sample-"+slug(s.Name)+".pdf"), nil
})
