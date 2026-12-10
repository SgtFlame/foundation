package emailhtml

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
)

// Options change how Render draws.
type Options struct {
	// NoFooter leaves out the footer Render adds when the design has none.
	// A marketing email always needs one; only a preview of a part of a
	// design should set it.
	NoFooter bool
}

// Render draws a design. It never fails: what it cannot draw (an unknown
// block, a bad address, too many blocks) is left out and reported in the
// result's problems.
func Render(d Design, o Options) Result {
	r := &renderer{theme: themeOf(d.Theme)}
	r.pad = 24
	inner := r.theme.Width - 2*r.pad
	blocks := d.Blocks
	if len(blocks) > MaxBlocks {
		r.problem("blocks", fmt.Sprintf("an email holds at most %d blocks; the rest are left out", MaxBlocks))
		blocks = blocks[:MaxBlocks]
	}
	footer := false
	for _, b := range blocks {
		if b.Type == Footer {
			footer = true
		}
	}
	if !footer && !o.NoFooter {
		blocks = append(append([]Block{}, blocks...), Block{Type: Footer})
	}
	var rows, texts []string
	for i, b := range blocks {
		path := fmt.Sprintf("blocks[%d]", i)
		frag, txt, ok := r.block(b, path, inner, false)
		if !ok {
			continue
		}
		rows = append(rows, `<tr><td`+r.cellStyle(b)+`>`+frag+`</td></tr>`)
		if txt != "" {
			texts = append(texts, txt)
		}
	}
	t := r.theme
	var sb strings.Builder
	sb.WriteString(`<!DOCTYPE html PUBLIC "-//W3C//DTD XHTML 1.0 Transitional//EN" "http://www.w3.org/TR/xhtml1/DTD/xhtml1-transitional.dtd">` + "\n")
	sb.WriteString(`<html xmlns="http://www.w3.org/1999/xhtml" lang="en">` + "\n<head>\n")
	sb.WriteString(`<meta http-equiv="Content-Type" content="text/html; charset=UTF-8" />` + "\n")
	sb.WriteString(`<meta name="viewport" content="width=device-width, initial-scale=1.0" />` + "\n")
	sb.WriteString(`<meta name="x-apple-disable-message-reformatting" />` + "\n")
	sb.WriteString(`<title>` + esc(clip(d.Title, 200)) + "</title>\n")
	sb.WriteString(`<style type="text/css">` + "\n")
	sb.WriteString("body{margin:0;padding:0;-webkit-text-size-adjust:100%;-ms-text-size-adjust:100%}\n")
	sb.WriteString("table,td{border-collapse:collapse;mso-table-lspace:0pt;mso-table-rspace:0pt}\n")
	sb.WriteString("img{border:0;outline:none;text-decoration:none;-ms-interpolation-mode:bicubic}\n")
	fmt.Fprintf(&sb, "@media only screen and (max-width:%dpx){.email-container{width:100%%!important}.col{display:block!important;width:100%%!important;max-width:100%%!important;padding-left:0!important;padding-right:0!important}.fluid{width:100%%!important;height:auto!important}}\n", t.Width+20)
	sb.WriteString("</style>\n")
	sb.WriteString(`<!--[if mso]><style type="text/css">body,table,td,a,p,h1,h2{font-family:Arial,sans-serif!important}</style><![endif]-->` + "\n")
	sb.WriteString("</head>\n")
	fmt.Fprintf(&sb, `<body style="margin:0;padding:0;background-color:%s;">`+"\n", t.Background)
	if pre := strings.TrimSpace(d.Preheader); pre != "" {
		sb.WriteString(`<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">`)
		sb.WriteString(esc(clip(pre, 200)))
		sb.WriteString(strings.Repeat("&#847;&zwnj;&nbsp;", 30))
		sb.WriteString("</div>\n")
	}
	fmt.Fprintf(&sb, `<table role="presentation" width="100%%" border="0" cellspacing="0" cellpadding="0" bgcolor="%s" style="background-color:%s;"><tr><td align="center" style="padding:24px 12px;">`+"\n", t.Background, t.Background)
	fmt.Fprintf(&sb, `<table role="presentation" class="email-container" width="%d" border="0" cellspacing="0" cellpadding="0" bgcolor="%s" style="width:%dpx;max-width:%dpx;background-color:%s;">`+"\n", t.Width, t.Body, t.Width, t.Width, t.Body)
	for _, row := range rows {
		sb.WriteString(row + "\n")
	}
	sb.WriteString("</table>\n</td></tr></table>\n</body>\n</html>\n")
	text := strings.Join(texts, "\n\n") + "\n"
	if r.problems == nil {
		r.problems = []Problem{}
	}
	return Result{HTML: sb.String(), Text: text, Links: r.links, Problems: r.problems}
}

type renderer struct {
	theme    Theme
	pad      int
	links    int
	problems []Problem
}

func (r *renderer) problem(path, msg string) {
	r.problems = append(r.problems, Problem{Path: path, Message: msg})
}

// cellStyle is the padding of a top-level block's row.
func (r *renderer) cellStyle(b Block) string {
	p := r.pad
	switch b.Type {
	case Header:
		return fmt.Sprintf(` style="padding:%dpx %dpx 12px %dpx;"`, p, p, p)
	case Footer:
		return fmt.Sprintf(` style="padding:%dpx;"`, p)
	case Spacer:
		return ` style="padding:0;"`
	}
	return fmt.Sprintf(` style="padding:12px %dpx;"`, p)
}

// block draws one block's content at a width, with its plain text.
func (r *renderer) block(b Block, path string, width int, inColumn bool) (string, string, bool) {
	if inColumn && !InColumn[b.Type] {
		r.problem(path+".type", fmt.Sprintf("a column holds text, image, button, divider or spacer blocks, not %q", b.Type))
		return "", "", false
	}
	t := r.theme
	switch b.Type {
	case Header:
		var parts, txt []string
		align := alignOf(b.Align, "center")
		if b.Logo != "" {
			if src, ok := r.src(b.Logo, path+".logo"); ok {
				parts = append(parts, fmt.Sprintf(`<img src="%s" alt="%s" height="48" style="display:inline-block;height:48px;width:auto;border:0;" />`, src, esc(b.Title)))
			}
		}
		if s := strings.TrimSpace(b.Title); s != "" {
			parts = append(parts, fmt.Sprintf(`<h1 style="margin:%s;font-family:%s;font-size:26px;line-height:32px;font-weight:bold;color:%s;">%s</h1>`, topMargin(len(parts) > 0, 12), esc(t.Font), t.Text, r.inline(s, path+".title")))
			txt = append(txt, plainInline(s))
		}
		if s := strings.TrimSpace(b.Text); s != "" {
			parts = append(parts, fmt.Sprintf(`<p style="margin:%s;font-family:%s;font-size:15px;line-height:22px;color:%s;">%s</p>`, topMargin(len(parts) > 0, 6), esc(t.Font), t.Muted, r.inline(s, path+".text")))
			txt = append(txt, plainInline(s))
		}
		if len(parts) == 0 {
			r.problem(path, "a header needs a logo, a title or a line of text")
			return "", "", false
		}
		return fmt.Sprintf(`<div style="text-align:%s;">%s</div>`, align, strings.Join(parts, "")), strings.Join(txt, "\n"), true
	case Text:
		s := clip(b.Text, MaxText)
		if strings.TrimSpace(s) == "" {
			r.problem(path+".text", "a text block needs text")
			return "", "", false
		}
		h, txt := r.markdown(s, path+".text", alignOf(b.Align, "left"))
		return h, txt, true
	case Image:
		src, ok := r.src(b.Src, path+".src")
		if !ok {
			return "", "", false
		}
		w := width
		if b.Width > 0 && b.Width < w {
			w = b.Width
		}
		img := fmt.Sprintf(`<img class="fluid" src="%s" alt="%s" width="%d" style="display:block;width:100%%;max-width:%dpx;height:auto;border:0;margin:0 auto;font-family:%s;font-size:14px;color:%s;" />`, src, esc(b.Alt), w, w, esc(t.Font), t.Muted)
		txt := ""
		if alt := strings.TrimSpace(b.Alt); alt != "" {
			txt = "[" + alt + "]"
		}
		if b.Href != "" {
			if href, ok := r.href(b.Href, path+".href"); ok {
				img = fmt.Sprintf(`<a href="%s" target="_blank" style="text-decoration:none;">%s</a>`, href, img)
				txt = strings.TrimSpace(txt + " " + strings.TrimSpace(b.Href))
			}
		}
		align := alignOf(b.Align, "center")
		return fmt.Sprintf(`<table role="presentation" border="0" cellspacing="0" cellpadding="0" width="100%%"><tr><td align="%s">%s</td></tr></table>`, align, img), txt, true
	case Button:
		label := strings.TrimSpace(b.Label)
		if label == "" {
			r.problem(path+".label", "a button needs a label")
			return "", "", false
		}
		href, ok := r.href(b.Href, path+".href")
		if !ok {
			return "", "", false
		}
		return r.button(label, href, alignOf(b.Align, "center")), plainInline(label) + ": " + strings.TrimSpace(b.Href), true
	case Columns:
		n := len(b.Columns)
		if n < 2 {
			r.problem(path+".columns", "a columns block needs two or three columns")
			return "", "", false
		}
		if n > MaxColumns {
			r.problem(path+".columns", "a columns block has at most three columns; the rest are left out")
			n = MaxColumns
		}
		gap := 16
		cw := (width - gap*(n-1)) / n
		pct := 100 / n
		var cells, txt []string
		for i := 0; i < n; i++ {
			var inner []string
			for j, ib := range b.Columns[i].Blocks {
				frag, it, ok := r.block(ib, fmt.Sprintf("%s.columns[%d].blocks[%d]", path, i, j), cw, true)
				if !ok {
					continue
				}
				inner = append(inner, `<tr><td style="padding:0 0 12px 0;">`+frag+`</td></tr>`)
				if it != "" {
					txt = append(txt, it)
				}
			}
			pad := fmt.Sprintf("0 %dpx 0 %dpx", gap/2, gap/2)
			if i == 0 {
				pad = fmt.Sprintf("0 %dpx 0 0", gap/2)
			} else if i == n-1 {
				pad = fmt.Sprintf("0 0 0 %dpx", gap/2)
			}
			cells = append(cells, fmt.Sprintf(`<td class="col" width="%d%%" valign="top" style="width:%d%%;padding:%s;"><table role="presentation" border="0" cellspacing="0" cellpadding="0" width="100%%">%s</table></td>`, pct, pct, pad, strings.Join(inner, "")))
		}
		return `<table role="presentation" border="0" cellspacing="0" cellpadding="0" width="100%"><tr>` + strings.Join(cells, "") + `</tr></table>`, strings.Join(txt, "\n\n"), true
	case Divider:
		return fmt.Sprintf(`<table role="presentation" border="0" cellspacing="0" cellpadding="0" width="100%%"><tr><td style="border-top:1px solid %s;font-size:0;line-height:0;">&nbsp;</td></tr></table>`, t.Line), "----", true
	case Spacer:
		h := b.Height
		if h <= 0 {
			h = 24
		}
		if h > 200 {
			h = 200
		}
		return fmt.Sprintf(`<div style="height:%dpx;line-height:%dpx;font-size:0;">&nbsp;</div>`, h, h), "", true
	case Offer:
		var parts, txt []string
		if b.Src != "" {
			if src, ok := r.src(b.Src, path+".src"); ok {
				parts = append(parts, fmt.Sprintf(`<img class="fluid" src="%s" alt="%s" width="%d" style="display:block;width:100%%;max-width:%dpx;height:auto;border:0;margin:0 0 16px 0;" />`, src, esc(b.Alt), width-40, width-40))
			}
		}
		if s := strings.TrimSpace(b.Title); s != "" {
			parts = append(parts, fmt.Sprintf(`<h2 style="margin:0 0 8px 0;font-family:%s;font-size:20px;line-height:26px;font-weight:bold;color:%s;">%s</h2>`, esc(t.Font), t.Text, r.inline(s, path+".title")))
			txt = append(txt, plainInline(s))
		}
		if s := strings.TrimSpace(b.Text); s != "" {
			parts = append(parts, fmt.Sprintf(`<p style="margin:0 0 16px 0;font-family:%s;font-size:16px;line-height:24px;color:%s;">%s</p>`, esc(t.Font), t.Text, r.inline(s, path+".text")))
			txt = append(txt, plainInline(s))
		}
		if s := strings.TrimSpace(b.Code); s != "" {
			parts = append(parts, fmt.Sprintf(`<table role="presentation" border="0" cellspacing="0" cellpadding="0" align="center" style="margin:0 auto 16px auto;"><tr><td style="border:2px dashed %s;padding:8px 18px;font-family:'Courier New',Courier,monospace;font-size:20px;letter-spacing:2px;font-weight:bold;color:%s;">%s</td></tr></table>`, t.Accent, t.Text, esc(clip(s, 60))))
			txt = append(txt, "Code: "+clip(s, 60))
		}
		if label := strings.TrimSpace(b.Label); label != "" {
			if href, ok := r.href(b.Href, path+".href"); ok {
				parts = append(parts, r.button(label, href, "center"))
				txt = append(txt, plainInline(label)+": "+strings.TrimSpace(b.Href))
			}
		}
		if len(parts) == 0 {
			r.problem(path, "an offer needs a title, text, a code or a button")
			return "", "", false
		}
		return fmt.Sprintf(`<table role="presentation" border="0" cellspacing="0" cellpadding="0" width="100%%" style="border:1px solid %s;border-radius:%dpx;"><tr><td align="center" style="padding:20px;text-align:center;">%s</td></tr></table>`, t.Line, t.Radius, strings.Join(parts, "")), strings.Join(txt, "\n"), true
	case Footer:
		style := fmt.Sprintf("margin:0 0 8px 0;font-family:%s;font-size:12px;line-height:18px;color:%s;", esc(t.Font), t.Muted)
		var parts, txt []string
		if s := strings.TrimSpace(b.Text); s != "" {
			parts = append(parts, `<p style="`+style+`">`+r.inline(s, path+".text")+`</p>`)
			txt = append(txt, plainInline(s))
		}
		parts = append(parts, `<p style="`+style+`">{{`+FieldPostal+`}}</p>`)
		parts = append(parts, fmt.Sprintf(`<p style="%s"><a href="{{%s}}" target="_blank" style="color:%s;text-decoration:underline;">Unsubscribe or choose what you get</a></p>`, style, FieldPreferences, t.Muted))
		r.links++
		txt = append(txt, "--", "{{"+FieldPostal+"}}", "Unsubscribe or choose what you get: {{"+FieldPreferences+"}}")
		return fmt.Sprintf(`<div style="text-align:%s;">%s</div>`, alignOf(b.Align, "center"), strings.Join(parts, "")), strings.Join(txt, "\n"), true
	}
	r.problem(path+".type", fmt.Sprintf("unknown block type %q; the types are %s", b.Type, strings.Join(Types, ", ")))
	return "", "", false
}

// button is a bulletproof button: a table cell coloured behind a padded
// link, which Outlook draws without background images or VML.
func (r *renderer) button(label, href, align string) string {
	t := r.theme
	return fmt.Sprintf(`<table role="presentation" border="0" cellspacing="0" cellpadding="0" align="%s" style="margin:0 %s;"><tr><td align="center" bgcolor="%s" style="border-radius:%dpx;background-color:%s;"><a href="%s" target="_blank" style="display:inline-block;padding:12px 24px;font-family:%s;font-size:16px;line-height:20px;font-weight:bold;color:%s;text-decoration:none;border-radius:%dpx;">%s</a></td></tr></table>`,
		align, marginFor(align), t.Accent, t.Radius, t.Accent, href, esc(t.Font), t.ButtonText, t.Radius, esc(label))
}

func marginFor(align string) string {
	switch align {
	case "left":
		return "auto 0 0"
	case "right":
		return "0 0 auto"
	}
	return "auto"
}

func topMargin(after bool, px int) string {
	if after {
		return fmt.Sprintf("%dpx 0 0 0", px)
	}
	return "0"
}

// markdown draws a text block's small Markdown: paragraphs (lines joined
// with breaks), # and ## headings, and - or * lists.
func (r *renderer) markdown(s, path, align string) (string, string) {
	t := r.theme
	font := esc(t.Font)
	pStyle := fmt.Sprintf("margin:0 0 16px 0;font-family:%s;font-size:16px;line-height:24px;color:%s;text-align:%s;", font, t.Text, align)
	var out, txt []string
	var para, list []string
	flush := func() {
		if len(para) > 0 {
			var hs, ts []string
			for _, l := range para {
				hs = append(hs, r.inline(l, path))
				ts = append(ts, plainInline(l))
			}
			out = append(out, `<p style="`+pStyle+`">`+strings.Join(hs, "<br />")+`</p>`)
			txt = append(txt, strings.Join(ts, "\n"))
			para = nil
		}
		if len(list) > 0 {
			var hs, ts []string
			for _, l := range list {
				hs = append(hs, fmt.Sprintf(`<li style="margin:0 0 6px 0;">%s</li>`, r.inline(l, path)))
				ts = append(ts, "- "+plainInline(l))
			}
			out = append(out, fmt.Sprintf(`<ul style="margin:0 0 16px 0;padding:0 0 0 24px;font-family:%s;font-size:16px;line-height:24px;color:%s;">%s</ul>`, font, t.Text, strings.Join(hs, "")))
			txt = append(txt, strings.Join(ts, "\n"))
			list = nil
		}
	}
	for _, raw := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		l := strings.TrimRight(raw, " \t")
		trimmed := strings.TrimSpace(l)
		switch {
		case trimmed == "":
			flush()
		case strings.HasPrefix(trimmed, "## "):
			flush()
			h := strings.TrimSpace(trimmed[3:])
			out = append(out, fmt.Sprintf(`<h2 style="margin:0 0 12px 0;font-family:%s;font-size:20px;line-height:26px;font-weight:bold;color:%s;text-align:%s;">%s</h2>`, font, t.Text, align, r.inline(h, path)))
			txt = append(txt, plainInline(h))
		case strings.HasPrefix(trimmed, "# "):
			flush()
			h := strings.TrimSpace(trimmed[2:])
			out = append(out, fmt.Sprintf(`<h1 style="margin:0 0 12px 0;font-family:%s;font-size:24px;line-height:30px;font-weight:bold;color:%s;text-align:%s;">%s</h1>`, font, t.Text, align, r.inline(h, path)))
			txt = append(txt, plainInline(h))
		case strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* "):
			if len(para) > 0 {
				flush()
			}
			list = append(list, strings.TrimSpace(trimmed[2:]))
		default:
			if len(list) > 0 {
				flush()
			}
			para = append(para, trimmed)
		}
	}
	flush()
	// The last element's bottom margin would add to the row's padding.
	if n := len(out); n > 0 {
		out[n-1] = strings.Replace(out[n-1], "margin:0 0 16px 0;", "margin:0;", 1)
		out[n-1] = strings.Replace(out[n-1], "margin:0 0 12px 0;", "margin:0;", 1)
	}
	return strings.Join(out, ""), strings.Join(txt, "\n\n")
}

var (
	linkRE   = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
	boldRE   = regexp.MustCompile(`\*\*(.+?)\*\*`)
	italicRE = regexp.MustCompile(`\*([^*\s][^*]*)\*`)
	mergeRE  = regexp.MustCompile(`^\{\{\s*[A-Za-z0-9_.]+\s*\}\}$`)
)

// inline escapes a line and draws its links, bold and italics.
func (r *renderer) inline(s, path string) string {
	var sb strings.Builder
	last := 0
	for _, m := range linkRE.FindAllStringSubmatchIndex(s, -1) {
		sb.WriteString(emphasis(esc(s[last:m[0]])))
		label, u := s[m[2]:m[3]], s[m[4]:m[5]]
		if href, ok := r.href(u, path); ok {
			fmt.Fprintf(&sb, `<a href="%s" target="_blank" style="color:%s;text-decoration:underline;">%s</a>`, href, r.theme.Accent, emphasis(esc(label)))
		} else {
			sb.WriteString(emphasis(esc(label)))
		}
		last = m[1]
	}
	sb.WriteString(emphasis(esc(s[last:])))
	return sb.String()
}

func emphasis(s string) string {
	s = boldRE.ReplaceAllString(s, "<strong>$1</strong>")
	return italicRE.ReplaceAllString(s, "<em>$1</em>")
}

// plainInline is a line's plain text: links as "label (address)", an
// address the HTML leaves out left out here too.
func plainInline(s string) string {
	s = linkRE.ReplaceAllStringFunc(s, func(m string) string {
		g := linkRE.FindStringSubmatch(m)
		if !safe(g[2], true) {
			return g[1]
		}
		if g[1] == g[2] {
			return g[2]
		}
		return g[1] + " (" + g[2] + ")"
	})
	s = boldRE.ReplaceAllString(s, "$1")
	return italicRE.ReplaceAllString(s, "$1")
}

// href checks a link's address and escapes it for an attribute.
func (r *renderer) href(u, path string) (string, bool) {
	u = strings.TrimSpace(u)
	if !safe(u, true) {
		if u == "" {
			r.problem(path, "the link needs an address")
		} else {
			r.problem(path, fmt.Sprintf("%q is not a link an email may hold: use https://, mailto: or a merge field like {{preferences}}", clip(u, 80)))
		}
		return "", false
	}
	r.links++
	return esc(u), true
}

// src checks an image's address.
func (r *renderer) src(u, path string) (string, bool) {
	u = strings.TrimSpace(u)
	if !safe(u, false) {
		if u == "" {
			r.problem(path, "the image needs an address")
		} else {
			r.problem(path, fmt.Sprintf("%q is not an image address an email may hold: use https:// or a merge field", clip(u, 80)))
		}
		return "", false
	}
	return esc(u), true
}

// safe says whether an address may be put in an email: a lone merge
// field, an http(s) address with a host, or (links) a mailto address.
func safe(u string, link bool) bool {
	if u == "" || len(u) > 2000 {
		return false
	}
	if mergeRE.MatchString(u) {
		return true
	}
	if strings.ContainsAny(u, " \t\r\n\"'<>\\`") {
		return false
	}
	l := strings.ToLower(u)
	if link && strings.HasPrefix(l, "mailto:") {
		return len(u) > len("mailto:") && strings.Contains(u, "@")
	}
	if !strings.HasPrefix(l, "https://") && !strings.HasPrefix(l, "http://") {
		return false
	}
	p, err := url.Parse(u)
	return err == nil && p.Host != ""
}

var colourRE = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)
var fontRE = regexp.MustCompile(`^[A-Za-z0-9 ,'\-]+$`)

// themeOf fills a theme's unset or invalid fields from the default.
func themeOf(t Theme) Theme {
	d := DefaultTheme
	colour := func(v, def string) string {
		if colourRE.MatchString(v) {
			return strings.ToLower(v)
		}
		return def
	}
	out := Theme{
		Background: colour(t.Background, d.Background), Body: colour(t.Body, d.Body),
		Text: colour(t.Text, d.Text), Muted: colour(t.Muted, d.Muted), Accent: colour(t.Accent, d.Accent),
		Line: colour(t.Line, d.Line), ButtonText: colour(t.ButtonText, d.ButtonText),
		Font: d.Font, Width: d.Width, Radius: d.Radius,
	}
	if f := strings.TrimSpace(t.Font); f != "" && len(f) <= 120 && fontRE.MatchString(f) {
		out.Font = f
	}
	if t.Width >= 480 && t.Width <= 800 {
		out.Width = t.Width
	}
	if t.Radius > 0 && t.Radius <= 30 {
		out.Radius = t.Radius
	}
	return out
}

func alignOf(a, def string) string {
	switch a {
	case "left", "center", "right":
		return a
	}
	return def
}

func esc(s string) string { return html.EscapeString(s) }

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut]
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }
