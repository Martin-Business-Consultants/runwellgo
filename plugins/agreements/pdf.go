package agreements

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-pdf/fpdf"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// A document as a PDF, drawn in its look: the layout (classic, modern or
// minimal), the accent colour, the font (DejaVu Sans or Noto Serif, bundled
// with their licenses so any language prints), where the logo sits, the line
// under it and the one in every page's foot. Then the rich text, the price,
// and, when it asks for a signature, lines to sign on until it's signed and
// the signature after: the typed name or the drawing, when (in the client's
// time zone), from where, and how.

//go:embed fonts/*.ttf
var fontFiles embed.FS

var (
	fontsOnce sync.Once
	fontBytes map[string][]byte
)

func fontData() map[string][]byte {
	fontsOnce.Do(func() {
		fontBytes = map[string][]byte{}
		entries, _ := fontFiles.ReadDir("fonts")
		for _, e := range entries {
			b, err := fontFiles.ReadFile("fonts/" + e.Name())
			if err == nil {
				fontBytes[e.Name()] = b
			}
		}
	})
	return fontBytes
}

type rgb struct{ r, g, b int }

var (
	pdfInk    = rgb{0x1f, 0x20, 0x23}
	pdfSubtle = rgb{0x6b, 0x6e, 0x76}
	pdfRule   = rgb{0xd9, 0xda, 0xde}
	pdfTint   = rgb{0xf5, 0xf6, 0xfa}
)

func parseColor(hex string) rgb {
	hex = strings.TrimPrefix(hex, "#")
	if len(hex) != 6 {
		return rgb{0x3b, 0x47, 0xc4}
	}
	n, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return rgb{0x3b, 0x47, 0xc4}
	}
	return rgb{int(n >> 16 & 0xff), int(n >> 8 & 0xff), int(n & 0xff)}
}

const (
	pageW, pageH        = 612.0, 792.0 // US Letter, in points
	marginX, marginTop  = 54.0, 54.0
	marginBottom        = 64.0
	bodySize            = 10.5
	contentW            = pageW - 2*marginX
	monoFamily          = "mono"
	logoMaxW, logoMaxH  = 180.0, 44.0
	signatureW, signatH = 220.0, 70.0
)

// pdfDoc is one drawing, made and thrown away within one call, so it
// carries that call's context.
type pdfDoc struct {
	f       *fpdf.Fpdf
	ctx     context.Context //nolint:containedctx // lives only as long as the call
	api     *plugin.API
	d       *Doc
	s       *Style
	family  string
	accent  rgb
	heading rgb
	site    plugin.Site
}

// renderPDF draws d in its look; signed adds the signature block.
func renderPDF(ctx context.Context, api *plugin.API, d *Doc, signed bool) ([]byte, error) {
	s, err := look(ctx, api, d.StyleID)
	if err != nil {
		return nil, err
	}
	site, err := api.Site(ctx)
	if err != nil {
		return nil, err
	}
	f := fpdf.NewCustom(&fpdf.InitType{OrientationStr: "P", UnitStr: "pt", Size: fpdf.SizeType{Wd: pageW, Ht: pageH}})
	f.SetMargins(marginX, marginTop, marginX)
	f.SetAutoPageBreak(true, marginBottom)
	f.SetTitle(d.Title, true)
	f.SetCreator("Runwell", true)
	f.SetCreationDate(time.Now())
	f.AliasNbPages("{nb}")
	p := &pdfDoc{f: f, ctx: ctx, api: api, d: d, s: s, accent: parseColor(s.AccentColor), heading: pdfInk, site: site}
	p.fonts()
	if s.Layout == "modern" {
		p.heading = p.accent
	}
	f.SetFooterFunc(p.footer)
	f.AddPage()
	switch s.Layout {
	case "modern":
		p.modernHeader()
	case "minimal":
		p.minimalHeader()
	default:
		p.classicHeader()
	}
	p.body(d.HTML())
	p.price()
	if signed && d.SignedAt != "" {
		p.signature()
	} else if d.SignatureRequired {
		p.signatureLines()
	}
	var buf bytes.Buffer
	if err := f.Output(&buf); err != nil {
		return nil, fmt.Errorf("drawing the PDF: %w", err)
	}
	return buf.Bytes(), nil
}

func (p *pdfDoc) fonts() {
	files := fontData()
	p.family = "body"
	set := map[string]string{"": "DejaVuSans.ttf", "B": "DejaVuSans-Bold.ttf", "I": "DejaVuSans-Oblique.ttf", "BI": "DejaVuSans-BoldOblique.ttf"}
	if p.s.Font == "serif" {
		set = map[string]string{"": "NotoSerif-Regular.ttf", "B": "NotoSerif-Bold.ttf", "I": "NotoSerif-Italic.ttf", "BI": "NotoSerif-BoldItalic.ttf"}
	}
	for style, file := range set {
		p.f.AddUTF8FontFromBytes(p.family, style, files[file])
	}
	p.f.AddUTF8FontFromBytes(monoFamily, "", files["DejaVuSansMono.ttf"])
}

func (p *pdfDoc) color(c rgb) { p.f.SetTextColor(c.r, c.g, c.b) }
func (p *pdfDoc) font(style string, size float64) {
	p.f.SetFont(p.family, style, size)
}

// line writes one block of plain text at the left margin, wrapping.
func (p *pdfDoc) line(text, style string, size float64, c rgb, align string) {
	if text == "" {
		return
	}
	p.font(style, size)
	p.color(c)
	p.f.SetX(marginX)
	p.f.MultiCell(contentW, size*1.3, text, "", align, false)
}

func (p *pdfDoc) rule(c rgb) {
	y := p.f.GetY()
	p.f.SetDrawColor(c.r, c.g, c.b)
	p.f.SetLineWidth(0.75)
	p.f.Line(marginX, y, pageW-marginX, y)
}

func (p *pdfDoc) down(n float64) { p.f.SetY(p.f.GetY() + n) }

func (p *pdfDoc) forLine() string {
	if p.d.Work != nil {
		return p.d.clientName() + " · " + str(p.d.Work["title"])
	}
	return p.d.clientName()
}

func (p *pdfDoc) dateText() string { return dateText(p.ctx, p.api, p.d) }

func (p *pdfDoc) align() string {
	switch p.s.LogoPosition {
	case "center":
		return "C"
	case "right":
		return "R"
	}
	return "L"
}

// brand is the logo (or the business's name) where the look puts it, with
// its line under it.
func (p *pdfDoc) brand(size float64) {
	if !p.logo() {
		name := p.site.Name
		if name == "" {
			name = "Runwell"
		}
		p.line(name, "B", size, pdfInk, p.align())
	}
	if p.s.HeaderText != "" {
		p.down(4)
		p.line(p.s.HeaderText, "", 8.5, pdfSubtle, p.align())
	}
}

// logo draws the logo from Settings › Appearance when it's a PNG or JPEG
// the PDF can hold; else false, and the name stands in.
func (p *pdfDoc) logo() bool {
	data, ct, err := p.api.Logo(p.ctx)
	if err != nil || len(data) == 0 {
		return false
	}
	kind := map[string]string{"image/png": "PNG", "image/jpeg": "JPG"}[ct]
	if kind == "" {
		return false
	}
	// A PNG it can't read (16-bit, interlaced) would spoil the whole PDF,
	// so it's tried on a page of its own first.
	trial := fpdf.New("P", "pt", "Letter", "")
	trial.RegisterImageOptionsReader("logo", fpdf.ImageOptions{ImageType: kind}, bytes.NewReader(data))
	if trial.Err() {
		p.api.Log("logo left out of a PDF: " + trial.Error().Error())
		return false
	}
	info := p.f.RegisterImageOptionsReader("logo", fpdf.ImageOptions{ImageType: kind}, bytes.NewReader(data))
	w, h := fit(info.Width(), info.Height(), logoMaxW, logoMaxH)
	x := marginX
	switch p.s.LogoPosition {
	case "center":
		x = (pageW - w) / 2
	case "right":
		x = pageW - marginX - w
	}
	p.f.ImageOptions("logo", x, p.f.GetY(), w, h, false, fpdf.ImageOptions{ImageType: kind}, 0, "")
	p.f.SetY(p.f.GetY() + h)
	return true
}

func fit(w, h, maxW, maxH float64) (float64, float64) {
	if w <= 0 || h <= 0 {
		return maxW, maxH
	}
	scale := min(maxW/w, maxH/h)
	return w * scale, h * scale
}

// Classic: the logo, the line under it, who it's for, the title and a rule.
func (p *pdfDoc) classicHeader() {
	p.brand(13)
	p.down(18)
	p.line(p.forLine(), "", 9, pdfSubtle, "L")
	p.down(4)
	p.line(p.d.Title, "B", 20, pdfInk, "L")
	if dt := p.dateText(); dt != "" {
		p.line("Sent "+dt, "", 9, pdfSubtle, "L")
	}
	p.down(10)
	p.rule(pdfRule)
	p.down(14)
}

// Modern: a band of the accent colour across the top, the kind over a
// large title, and who it's for beside the date.
func (p *pdfDoc) modernHeader() {
	p.f.SetFillColor(p.accent.r, p.accent.g, p.accent.b)
	p.f.Rect(0, 0, pageW, 14, "F")
	p.brand(13)
	p.down(26)
	p.line(kindLabels[p.d.Kind], "B", 9, p.accent, "L")
	p.down(4)
	p.line(p.d.Title, "B", 24, pdfInk, "L")
	p.down(12)
	top := p.f.GetY()
	half := contentW / 2
	p.font("", 8)
	p.color(pdfSubtle)
	p.f.SetXY(marginX, top)
	p.f.CellFormat(half-12, 11, "Prepared for", "", 2, "L", false, 0, "")
	p.font("", 10)
	p.color(pdfInk)
	p.f.SetX(marginX)
	p.f.MultiCell(half-12, 13, p.forLine(), "", "L", false)
	left := p.f.GetY()
	p.font("", 8)
	p.color(pdfSubtle)
	p.f.SetXY(marginX+half, top)
	p.f.CellFormat(half, 11, "Date", "", 2, "L", false, 0, "")
	p.font("", 10)
	p.color(pdfInk)
	p.f.SetX(marginX + half)
	date := p.dateText()
	if date == "" {
		date = "Draft"
	}
	p.f.CellFormat(half, 13, date, "", 1, "L", false, 0, "")
	p.f.SetY(max(left, p.f.GetY()))
	p.down(18)
}

// Minimal: the logo, then the title and a quiet line under it; no rules,
// more room.
func (p *pdfDoc) minimalHeader() {
	p.brand(12)
	p.down(30)
	align := "L"
	if p.s.LogoPosition == "center" {
		align = "C"
	}
	p.line(p.d.Title, "", 20, pdfInk, align)
	p.down(4)
	sub := p.forLine()
	if dt := p.dateText(); dt != "" {
		sub += " · " + dt
	}
	p.line(sub, "", 9, pdfSubtle, align)
	p.down(28)
}

func (p *pdfDoc) footer() {
	text := p.s.FooterText
	if text == "" {
		text = p.d.Title
	}
	if r := []rune(text); len(r) > 90 {
		text = string(r[:89]) + "…"
	}
	p.font("", 8)
	p.color(pdfSubtle)
	y := pageH - marginBottom + 18
	p.f.SetXY(marginX, y)
	p.f.CellFormat(contentW-60, 10, text, "", 0, "L", false, 0, "")
	p.f.SetXY(pageW-marginX-60, y)
	p.f.CellFormat(60, 10, fmt.Sprintf("%d of {nb}", p.f.PageNo()), "", 0, "R", false, 0, "")
}

// needRoom starts a new page when less than h is left on this one.
func (p *pdfDoc) needRoom(h float64) {
	if p.f.GetY()+h > pageH-marginBottom {
		p.f.AddPage()
	}
}

// price is the Investment block: the price, and what it means.
func (p *pdfDoc) price() {
	d := p.d
	if !d.HasPrice {
		return
	}
	p.down(14)
	p.needRoom(90)
	p.rule(pdfRule)
	p.down(12)
	p.line("Investment", "B", 13, p.heading, "L")
	p.down(6)
	amount := money(d.AmountCents)
	if d.recurring() {
		amount += " " + cadenceWords[d.Cadence]
	}
	p.line(amount, "B", 18, p.accent, "L")
	p.down(2)
	var note string
	switch {
	case d.recurring():
		note = "Billed " + map[string]string{"weekly": "each week", "monthly": "each month", "quarterly": "each quarter"}[d.Cadence] + ", starting once this is signed."
	case d.DepositPercent >= 100:
		note = "Due in full on signing."
	case d.DepositPercent > 0:
		note = fmt.Sprintf("A %d%% deposit (%s) is due on signing; the balance (%s) when the work is done.", d.DepositPercent, money(d.DepositCents()), money(d.AmountCents-d.DepositCents()))
	default:
		note = "One price for the work described above."
	}
	p.line(note, "", 9.5, pdfSubtle, "L")
}

// signatureLines are lines to sign on, for a copy printed and signed by
// hand (or before it's signed online).
func (p *pdfDoc) signatureLines() {
	p.down(24)
	p.needRoom(110)
	p.line("Signed for "+p.d.clientName(), "B", 11, pdfInk, "L")
	p.down(34)
	y := p.f.GetY()
	width := (contentW - 40) / 3
	p.f.SetDrawColor(pdfRule.r, pdfRule.g, pdfRule.b)
	p.f.SetLineWidth(0.75)
	p.font("", 8)
	p.color(pdfSubtle)
	for i, label := range []string{"Signature", "Name", "Date"} {
		x := marginX + float64(i)*(width+20)
		p.f.Line(x, y, x+width, y)
		p.f.SetXY(x, y+3)
		p.f.CellFormat(width, 10, label, "", 0, "L", false, 0, "")
	}
	p.f.SetY(y + 18)
}

// signature is who signed, how, when and from where.
func (p *pdfDoc) signature() {
	d := p.d
	p.down(18)
	p.needRoom(170)
	p.rule(p.ruleColor())
	p.down(12)
	p.line("Signed", "B", 13, pdfInk, "L")
	p.down(8)
	drawn := false
	if png, err := signaturePNG(p.ctx, p.api, d); err == nil && png != nil {
		trial := fpdf.New("P", "pt", "Letter", "")
		trial.RegisterImageOptionsReader("sig", fpdf.ImageOptions{ImageType: "PNG"}, bytes.NewReader(png))
		if !trial.Err() {
			info := p.f.RegisterImageOptionsReader("signature", fpdf.ImageOptions{ImageType: "PNG"}, bytes.NewReader(png))
			w, h := fit(info.Width(), info.Height(), signatureW, signatH)
			p.f.ImageOptions("signature", marginX, p.f.GetY(), w, h, false, fpdf.ImageOptions{ImageType: "PNG"}, 0, "")
			p.f.SetY(p.f.GetY() + h + 4)
			p.line(d.SignedName, "", 11, pdfInk, "L")
			drawn = true
		}
	}
	if !drawn {
		p.line(d.SignedName, "I", 18, pdfInk, "L")
	}
	p.down(4)
	lines := []string{"Signed " + signedText(p.ctx, p.api, d)}
	if d.SignedContactID != 0 {
		if c, err := p.api.Records(p.ctx, plugin.Query{Type: "Contact", ID: d.SignedContactID}); err == nil && len(c) > 0 {
			lines = append(lines, fmt.Sprintf("%s <%s>, for %s", str(c[0]["name"]), str(c[0]["email"]), d.clientName()))
		}
	}
	switch d.SignedMethod {
	case "recorded", "imported":
		by := "the team"
		if d.RecordedByID != 0 {
			if u, err := p.api.Records(p.ctx, plugin.Query{Type: "User", ID: d.RecordedByID}); err == nil && len(u) > 0 {
				by = str(u[0]["name"])
			}
		}
		lines = append(lines, "Recorded by "+by+": "+d.SignedNote)
	default:
		how := "typing their name"
		if d.SignedKind == "drawn" {
			how = "drawing their signature"
		}
		where := "through an emailed link"
		if d.SignedMethod == "portal" {
			where = "in the client portal"
		}
		lines = append(lines, "Signed by "+how+" and agreeing, "+where)
		if d.SignedIP != "" {
			lines = append(lines, "From "+d.SignedIP)
		}
	}
	if d.SentDigest != "" {
		lines = append(lines, "Document fingerprint (SHA-256): "+d.SentDigest)
	}
	for _, l := range lines {
		p.line(l, "", 9, pdfSubtle, "L")
	}
}

func (p *pdfDoc) ruleColor() rgb {
	if p.s.Layout == "classic" {
		return pdfRule
	}
	return p.accent
}

// ---- the rich text ---------------------------------------------------------------

var headingSizes = map[string]float64{"h1": 16, "h2": 14, "h3": 12, "h4": 11, "h5": 10.5, "h6": 10.5}

// textRun is the inline state as the walk goes: what the next words look like.
type textRun struct {
	bold, italic, under, strike, mono bool
	link                              string
	size                              float64
	color                             rgb
	lastSpace                         bool
}

// body writes the rich text's HTML: headings, paragraphs, lists, quotes,
// code, links, rules and tables. What it doesn't know it writes as plain
// text; pictures are left out.
func (p *pdfDoc) body(src string) {
	nodes, err := html.ParseFragment(strings.NewReader(src), &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
	if err != nil {
		return
	}
	for _, n := range nodes {
		p.block(n, 0, pdfInk, false)
	}
}

var blockTags = map[string]bool{"p": true, "div": true, "ul": true, "ol": true, "blockquote": true, "pre": true, "table": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "hr": true, "figure": true}

func hasBlockChild(n *html.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && blockTags[c.Data] {
			return true
		}
	}
	return false
}

func (p *pdfDoc) block(n *html.Node, indent float64, c rgb, tight bool) {
	switch n.Type {
	case html.TextNode:
		if strings.TrimSpace(n.Data) != "" {
			p.paragraph([]*html.Node{n}, indent, bodySize, "", c, tight)
		}
		return
	case html.ElementNode:
	default:
		return
	}
	switch n.Data {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		p.down(6)
		p.needRoom(40)
		p.paragraph(children(n), indent, headingSizes[n.Data], "B", p.heading, false)
	case "p", "div", "figcaption", "li", "section", "article":
		if hasBlockChild(n) {
			for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
				p.block(ch, indent, c, tight)
			}
			return
		}
		p.paragraph(children(n), indent, bodySize, "", c, tight)
	case "ul", "ol":
		p.list(n, indent, c)
	case "blockquote":
		y0, page := p.f.GetY(), p.f.PageNo()
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			p.block(ch, indent+12, pdfSubtle, tight)
		}
		if p.f.PageNo() == page {
			p.f.SetDrawColor(pdfRule.r, pdfRule.g, pdfRule.b)
			p.f.SetLineWidth(2)
			p.f.Line(marginX+indent+2, y0, marginX+indent+2, p.f.GetY()-6)
			p.f.SetLineWidth(0.75)
		}
	case "pre":
		p.f.SetFont(monoFamily, "", 9)
		p.color(pdfInk)
		p.f.SetFillColor(pdfTint.r, pdfTint.g, pdfTint.b)
		p.f.SetLeftMargin(marginX + indent)
		p.f.SetX(marginX + indent)
		p.f.MultiCell(contentW-indent, 12, strings.TrimRight(textOf(n), "\n"), "", "L", true)
		p.f.SetLeftMargin(marginX)
		p.down(8)
	case "hr":
		p.down(4)
		p.rule(pdfRule)
		p.down(12)
	case "table":
		p.table(n, indent, c)
	case "img", "figure", "script", "style", "action-text-attachment":
		// pictures and attachments aren't drawn
	case "br":
		p.down(bodySize * 1.45)
	default:
		if hasBlockChild(n) {
			for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
				p.block(ch, indent, c, tight)
			}
			return
		}
		p.paragraph([]*html.Node{n}, indent, bodySize, "", c, tight)
	}
}

func children(n *html.Node) []*html.Node {
	var out []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		out = append(out, c)
	}
	return out
}

func textOf(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "br" {
			b.WriteString("\n")
			continue
		}
		b.WriteString(textOf(c))
	}
	return b.String()
}

// paragraph writes inline nodes as one wrapped paragraph.
func (p *pdfDoc) paragraph(nodes []*html.Node, indent, size float64, style string, c rgb, tight bool) {
	left := marginX + indent
	p.f.SetLeftMargin(left)
	if p.f.GetX() < left {
		p.f.SetX(left)
	}
	r := &textRun{size: size, color: c, bold: strings.Contains(style, "B"), italic: strings.Contains(style, "I"), lastSpace: true}
	wrote := false
	for _, n := range nodes {
		if p.inline(n, r) {
			wrote = true
		}
	}
	lh := size * 1.45
	p.f.Ln(lh)
	if !wrote && !tight {
		p.down(lh * 0.4)
	}
	if tight {
		p.down(2)
	} else {
		p.down(6)
	}
	p.f.SetLeftMargin(marginX)
}

func (p *pdfDoc) setRun(r *textRun) {
	if r.mono {
		p.f.SetFont(monoFamily, "", r.size-1)
	} else {
		style := ""
		if r.bold {
			style += "B"
		}
		if r.italic {
			style += "I"
		}
		if r.under || r.link != "" {
			style += "U"
		}
		if r.strike {
			style += "S"
		}
		p.f.SetFont(p.family, style, r.size)
	}
	if r.link != "" {
		p.color(p.accent)
	} else {
		p.color(r.color)
	}
}

// inline writes n's words in the run's look; it answers whether it wrote any.
func (p *pdfDoc) inline(n *html.Node, r *textRun) bool {
	lh := r.size * 1.45
	switch n.Type {
	case html.TextNode:
		s := strings.Join(strings.Fields(n.Data), " ")
		if s == "" {
			if n.Data != "" && !r.lastSpace {
				s = " "
			} else {
				return false
			}
		} else {
			if startsSpace(n.Data) && !r.lastSpace {
				s = " " + s
			}
			if endsSpace(n.Data) {
				s += " "
			}
		}
		p.setRun(r)
		if r.link != "" {
			p.f.WriteLinkString(lh, s, r.link)
		} else {
			p.f.Write(lh, s)
		}
		r.lastSpace = strings.HasSuffix(s, " ")
		return strings.TrimSpace(s) != ""
	case html.ElementNode:
	default:
		return false
	}
	saved := *r
	defer func() {
		last := r.lastSpace
		*r = saved
		r.lastSpace = last
	}()
	switch n.Data {
	case "br":
		p.f.Ln(lh)
		r.lastSpace = true
		return false
	case "strong", "b":
		r.bold = true
	case "em", "i":
		r.italic = true
	case "u":
		r.under = true
	case "s", "del", "strike":
		r.strike = true
	case "code":
		r.mono = true
	case "a":
		href := attr(n, "href")
		if strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://") || strings.HasPrefix(href, "mailto:") {
			r.link = href
		}
	case "img", "script", "style":
		return false
	}
	wrote := false
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if p.inline(c, r) {
			wrote = true
		}
	}
	return wrote
}

func startsSpace(s string) bool { return s != "" && strings.ContainsRune(" \t\n\r", rune(s[0])) }
func endsSpace(s string) bool   { return s != "" && strings.ContainsRune(" \t\n\r", rune(s[len(s)-1])) }

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// list writes each item after its bullet or number.
func (p *pdfDoc) list(n *html.Node, indent float64, c rgb) {
	i := 0
	for li := n.FirstChild; li != nil; li = li.NextSibling {
		if li.Type != html.ElementNode || li.Data != "li" {
			continue
		}
		i++
		marker := "•"
		if n.Data == "ol" {
			marker = strconv.Itoa(i) + "."
		}
		p.needRoom(bodySize * 1.45)
		p.font("", bodySize)
		p.color(c)
		p.f.SetX(marginX + indent)
		p.f.CellFormat(14, bodySize*1.45, marker, "", 0, "L", false, 0, "")
		if hasBlockChild(li) {
			for ch := li.FirstChild; ch != nil; ch = ch.NextSibling {
				if ch.Type == html.TextNode && strings.TrimSpace(ch.Data) == "" {
					continue
				}
				p.block(ch, indent+14, c, true)
			}
		} else {
			p.paragraph(children(li), indent+14, bodySize, "", c, true)
		}
	}
	p.down(4)
}

// table writes rows of equal columns, the head in bold, a rule under each.
func (p *pdfDoc) table(n *html.Node, indent float64, c rgb) {
	var rows [][]*html.Node
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		for ch := x.FirstChild; ch != nil; ch = ch.NextSibling {
			if ch.Type != html.ElementNode {
				continue
			}
			if ch.Data == "tr" {
				var cells []*html.Node
				for cell := ch.FirstChild; cell != nil; cell = cell.NextSibling {
					if cell.Type == html.ElementNode && (cell.Data == "td" || cell.Data == "th") {
						cells = append(cells, cell)
					}
				}
				rows = append(rows, cells)
				continue
			}
			walk(ch)
		}
	}
	walk(n)
	cols := 0
	for _, r := range rows {
		cols = max(cols, len(r))
	}
	if cols == 0 {
		return
	}
	x0 := marginX + indent
	colW := (contentW - indent) / float64(cols)
	p.down(4)
	for _, r := range rows {
		p.needRoom(30)
		y := p.f.GetY()
		bottom := y
		for j, cell := range r {
			style := ""
			if cell.Data == "th" {
				style = "B"
			}
			p.font(style, 9.5)
			p.color(c)
			p.f.SetXY(x0+float64(j)*colW, y+3)
			p.f.MultiCell(colW-6, 13, strings.Join(strings.Fields(textOf(cell)), " "), "", "L", false)
			bottom = max(bottom, p.f.GetY())
		}
		p.f.SetY(bottom + 3)
		p.f.SetDrawColor(pdfRule.r, pdfRule.g, pdfRule.b)
		p.f.SetLineWidth(0.5)
		p.f.Line(x0, p.f.GetY(), pageW-marginX, p.f.GetY())
	}
	p.down(10)
}

// sampleDocument is what a look's preview draws: a short proposal with a
// bit of everything.
func sampleDocument(s *Style) *Doc {
	return &Doc{
		StyleID: s.ID, Kind: "proposal", Title: "Proposal: Website refresh", SignatureRequired: true,
		Client: map[string]any{"name": "Example client"}, Work: map[string]any{"title": "Website refresh", "ref": "P-1"},
		HasPrice: true, AmountCents: 480000, DepositPercent: 50,
		Body: `<p>Prepared for Sam at Example client.</p>
<h2>What you’re after</h2>
<p>A site that’s <strong>quicker to update</strong> and easier to find, ready before the spring launch.</p>
<h2>What we’ll do</h2>
<ul><li><p>Review what’s there and agree what stays.</p></li><li><p>Design and build the new pages.</p></li><li><p>Move the content over and <em>go live</em>.</p></li></ul>
<blockquote><p>We’ll check in every week with what’s done and what’s next.</p></blockquote>
<h2>When</h2>
<p>We can start on March 2 and expect to finish by April 24. Questions? Visit <a href="https://example.com">example.com</a>.</p>`,
	}
}
