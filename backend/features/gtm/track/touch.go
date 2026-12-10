package gtmtrack

import (
	"net/url"
	"strings"
)

// Touch is one page view or form sign-up as kept on a gtmTouch record.
type Touch struct {
	URL         string `json:"url"`
	Host        string `json:"host"`
	Path        string `json:"path"`
	Referrer    string `json:"referrer"`
	RefHost     string `json:"refHost"`
	UTMSource   string `json:"utmSource"`
	UTMMedium   string `json:"utmMedium"`
	UTMCampaign string `json:"utmCampaign"`
	UTMTerm     string `json:"utmTerm"`
	UTMContent  string `json:"utmContent"`
	// Source is where the visit came from: the UTM source, else the
	// referring site, else direct.
	Source string `json:"source"`
	// Label says the touch in a line: source / medium / campaign → path.
	Label string `json:"label"`
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	for n > 0 && (s[n]&0xC0) == 0x80 {
		n--
	}
	return s[:n]
}

// Parse reads a hit's page address and referrer into a touch, or false when
// the page address is not an http(s) address. The page's fragment is
// dropped, and its query kept only for UTM.
func Parse(page, referrer string) (Touch, bool) {
	u, err := url.Parse(strings.TrimSpace(page))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return Touch{}, false
	}
	q := u.Query()
	t := Touch{
		Host:        strings.ToLower(u.Hostname()),
		Path:        clip(u.EscapedPath(), 300),
		UTMSource:   clip(q.Get("utm_source"), 100),
		UTMMedium:   clip(q.Get("utm_medium"), 100),
		UTMCampaign: clip(q.Get("utm_campaign"), 100),
		UTMTerm:     clip(q.Get("utm_term"), 100),
		UTMContent:  clip(q.Get("utm_content"), 100),
	}
	if t.Path == "" {
		t.Path = "/"
	}
	u.Fragment, u.RawFragment = "", ""
	u.User = nil
	t.URL = clip(u.String(), 1000)
	if r, err := url.Parse(strings.TrimSpace(referrer)); err == nil && (r.Scheme == "https" || r.Scheme == "http") && r.Host != "" {
		r.User, r.Fragment, r.RawQuery = nil, "", ""
		t.Referrer = clip(r.String(), 500)
		if h := strings.ToLower(r.Hostname()); h != t.Host {
			t.RefHost = strings.TrimPrefix(h, "www.")
		}
	}
	switch {
	case t.UTMSource != "":
		t.Source = t.UTMSource
	case t.RefHost != "":
		t.Source = t.RefHost
	default:
		t.Source = "direct"
	}
	var parts []string
	for _, p := range []string{t.Source, t.UTMMedium, t.UTMCampaign} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	t.Label = clip(strings.Join(parts, " / ")+" → "+t.Path, 400)
	return t, true
}

// Allowed tells whether host may send hits: the public address's own host
// (landing pages), or one of domains (separated by commas, spaces or new
// lines), each also allowing its subdomains.
func Allowed(host, publicHost, domains string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if host == "" {
		return false
	}
	if publicHost != "" && host == strings.ToLower(publicHost) {
		return true
	}
	for _, d := range Domains(domains) {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// Domains splits the allowed domains setting into bare host names.
func Domains(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' || r == ';' }) {
		f = strings.ToLower(strings.TrimSpace(f))
		if u, err := url.Parse(f); err == nil && u.Host != "" {
			f = u.Hostname()
		}
		f = strings.TrimPrefix(strings.TrimSuffix(f, "."), "*.")
		if f != "" && !strings.ContainsAny(f, "/:@") {
			out = append(out, f)
		}
	}
	return out
}
