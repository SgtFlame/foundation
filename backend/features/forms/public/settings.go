package public

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/config"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// SectionID is the public forms' settings section (forge 45b-2b): the
// tenant's branding on its public pages and its own Turnstile key.
const SectionID = "forms"

// Settings are a tenant's settings for its public forms.
type Settings struct {
	// Name is the organization shown above every public form.
	Name string `json:"name"`
	// Logo is an https address or a data: URL of an image (at most 64 KB).
	Logo      string    `json:"logo"`
	Turnstile Turnstile `json:"turnstile"`
	// PublicURL is where this tenant's form links point (forge 45e-2),
	// such as https://forms.example.com; empty is the server's public URL.
	PublicURL string `json:"publicUrl"`
}

// Turnstile is a tenant's own Cloudflare Turnstile key: with both set,
// every public form of the tenant whose spam settings do not turn the
// CAPTCHA off also asks Turnstile, beside the built-in checks.
type Turnstile struct {
	SiteKey   string `json:"siteKey"`
	SecretKey string `json:"secretKey"`
}

func (t Turnstile) on() bool { return t.SiteKey != "" && t.SecretKey != "" }

const schema = `{
  "type": "object",
  "properties": {
    "name": {"type": "string", "title": "Organization name", "description": "Shown above every public form of this tenant."},
    "logo": {"type": "string", "title": "Logo", "description": "An https address of the logo image (or a data: URL of at most 64 KB), shown beside the name on public forms."},
    "publicUrl": {"type": "string", "title": "Public address", "description": "Where this tenant's form links and QR codes point, such as https://forms.example.com (it must reach this server). Empty uses the server's public URL."},
    "turnstile": {
      "type": "object",
      "title": "Cloudflare Turnstile",
      "description": "Your own Turnstile widget's keys. With both set, public forms also ask Turnstile, beside Axiom's own checks (a form's spam settings can turn it off).",
      "properties": {
        "siteKey": {"type": "string", "title": "Site key"},
        "secretKey": {"type": "secret", "title": "Secret key"}
      }
    }
  }
}`

// ContributeSettings registers the forms section.
func ContributeSettings(reg *extensions.Registry) {
	config.Sections.Register(reg, config.Section{
		Descriptor:  extensions.Descriptor{ID: SectionID, Order: 960, Source: "forms"},
		Title:       "Public forms",
		Description: "How this tenant's public forms look, where their links point and the CAPTCHA they may also ask for.",
		Category:    []string{"Applications", "Forms"},
		Scopes:      []string{"tenant"},
		Schema:      json.RawMessage(schema),
		Defaults:    json.RawMessage(`{}`),
		Version:     1,
	})
}

// logoOf is a logo address the page may show, or "".
func logoOf(s string) string {
	s = strings.TrimSpace(s)
	switch {
	case strings.HasPrefix(s, "https://") && len(s) <= 2048 && !strings.ContainsAny(s, " \"'<>"):
		return s
	case strings.HasPrefix(s, "data:image/") && len(s) <= 64<<10 && !strings.HasPrefix(s, "data:image/svg"):
		return s
	}
	return ""
}

// Theme is a form's theme tokens as its page uses them (forge 45b-2b):
// colours as #rgb or #rrggbb, a font from a short list and a corner
// radius. Anything else is ignored, so a theme never reaches the page as
// CSS of its own.
type Theme struct {
	Accent     string `json:"accent"`
	Background string `json:"background"`
	Text       string `json:"text"`
	Font       string `json:"font"`
	Radius     *int   `json:"radius"`
}

var colour = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

var fonts = map[string]string{
	"system":  `system-ui, -apple-system, "Segoe UI", sans-serif`,
	"serif":   `Georgia, "Times New Roman", serif`,
	"rounded": `ui-rounded, "SF Pro Rounded", system-ui, sans-serif`,
	"mono":    `ui-monospace, "SF Mono", Menlo, monospace`,
}

// css is the theme as custom properties for the page's :root, or "".
func (t Theme) css() string {
	var b strings.Builder
	put := func(name, v string) {
		if colour.MatchString(v) {
			b.WriteString(name + ": " + v + "; ")
		}
	}
	if colour.MatchString(t.Accent) {
		put("--accent", t.Accent)
		b.WriteString("--on-accent: " + onColour(t.Accent) + "; ")
	}
	// background and text only together, so they keep their contrast in
	// either colour scheme
	if colour.MatchString(t.Background) && colour.MatchString(t.Text) {
		put("--bg", t.Background)
		put("--fg", t.Text)
		b.WriteString("--muted: color-mix(in srgb, var(--fg) 72%, var(--bg)); --line: color-mix(in srgb, var(--fg) 35%, var(--bg)); ")
	}
	if f, ok := fonts[t.Font]; ok {
		b.WriteString("--font: " + f + "; ")
	}
	if t.Radius != nil && *t.Radius >= 0 && *t.Radius <= 24 {
		b.WriteString("--radius: " + strconv.Itoa(*t.Radius) + "px; ")
	}
	return strings.TrimSpace(b.String())
}

// onColour is black or white, whichever reads better on a #rgb or #rrggbb
// colour (WCAG relative luminance).
func onColour(hex string) string {
	h := strings.TrimPrefix(hex, "#")
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	lum := 0.0
	for i, w := range []float64{0.2126, 0.7152, 0.0722} {
		v, _ := strconv.ParseUint(h[2*i:2*i+2], 16, 8)
		c := float64(v) / 255
		if c <= 0.04045 {
			c /= 12.92
		} else {
			c = math.Pow((c+0.055)/1.055, 2.4)
		}
		lum += w * c
	}
	// contrast with black (lum+0.05)/0.05 against white 1.05/(lum+0.05)
	if (lum+0.05)/0.05 >= 1.05/(lum+0.05) {
		return "#000"
	}
	return "#fff"
}
