package gtmprefs

// Link tracking (forge 62c-1d): a bulk email's links go through the
// tenant's redirector at /t/<token>, which notes the click on the
// recipient's gtmSendTo row and sends the reader on. Open tracking, off by
// default, is a 1×1 image at the same address. The token is signed with
// the tenant's preferences key for one row and one address, so nobody can
// make the redirector send a reader elsewhere (no open redirect) or mark
// another row.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/gin-gonic/gin"
)

// TrackPath is where the redirector is served; a link is TrackPath + token.
const TrackPath = "/t/"

// MaxTrackedURL is the longest address a tracked link may carry.
const MaxTrackedURL = 2000

// MaxTrackedLinks is how many links of one email are tracked; the rest are
// left as they are.
const MaxTrackedLinks = 50

func trackMac(k []byte, tenant uint64, row, u string) string {
	h := hmac.New(sha256.New, k)
	fmt.Fprintf(h, "track|%d|%s|%s", tenant, row, u)
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// validRow tells whether s may be a gtmSendTo row's key (<send>-<contact>).
func validRow(s string) bool { return len(s) <= 130 && validID(strings.ReplaceAll(s, "-", "_")) }

// TrackToken is the token for one row and one address (u empty: the open
// image): t<tenant>.<row>.<base64url(u) or o>.<mac>.
func TrackToken(k []byte, tenant uint64, row, u string) (string, error) {
	if tenant == 0 || !validRow(row) {
		return "", errors.New("not a row key")
	}
	enc := "o"
	if u != "" {
		if !trackable(u) {
			return "", errors.New("only http and https addresses are tracked")
		}
		enc = base64.RawURLEncoding.EncodeToString([]byte(u))
	}
	return fmt.Sprintf("t%d.%s.%s.%s", tenant, row, enc, trackMac(k, tenant, row, u)), nil
}

// trackable tells whether u is an address a tracked link may lead to.
func trackable(u string) bool {
	if len(u) > MaxTrackedURL {
		return false
	}
	p, err := url.Parse(u)
	return err == nil && (p.Scheme == "http" || p.Scheme == "https") && p.Host != ""
}

// TrackTenantOf is the tenant a tracking token names, unchecked.
func TrackTenantOf(token string) (uint64, bool) {
	t, _, ok := strings.Cut(token, ".")
	if !ok || len(t) < 2 || t[0] != 't' {
		return 0, false
	}
	id, err := strconv.ParseUint(t[1:], 10, 64)
	return id, err == nil && id != 0
}

// ParseTrack checks a tracking token and gives its row and address (empty
// for the open image).
func ParseTrack(k []byte, token string) (tenant uint64, row, u string, err error) {
	tenant, ok := TrackTenantOf(token)
	parts := strings.Split(token, ".")
	if !ok || len(parts) != 4 || !validRow(parts[1]) || len(parts[3]) != 32 {
		return 0, "", "", ErrMalformed
	}
	row = parts[1]
	if parts[2] != "o" {
		b, err := base64.RawURLEncoding.DecodeString(parts[2])
		if err != nil || !trackable(string(b)) {
			return 0, "", "", ErrMalformed
		}
		u = string(b)
	}
	if !hmac.Equal([]byte(parts[3]), []byte(trackMac(k, tenant, row, u))) {
		return 0, "", "", ErrForged
	}
	return tenant, row, u, nil
}

// pixel is a transparent 1×1 GIF.
var pixel = []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;")

// track notes a click or an open and answers with the address or the
// image. A link whose row is gone still leads on: the reader never pays for
// our bookkeeping. A HEAD (a link checker) notes nothing.
func (s *Server) track(c *gin.Context) {
	d := s.Deps()
	ctx := c.Request.Context()
	token := c.Param("token")
	tenant, ok := TrackTenantOf(token)
	if !ok {
		c.String(http.StatusNotFound, "This link is not valid.")
		return
	}
	k, err := Key(ctx, d.JetStream, tenant)
	if err != nil {
		log.Error(ctx, log.Wrap(err), "cannot read the tracking key")
		c.String(http.StatusServiceUnavailable, "Try again in a minute.")
		return
	}
	_, row, u, err := ParseTrack(k, token)
	if err != nil {
		c.String(http.StatusNotFound, "This link is not valid.")
		return
	}
	if c.Request.Method == http.MethodGet {
		note(d, features.ServiceArgs{Ctx: ctx, Principal: features.AppPrincipal(tenant, App)}, row, u, now(d))
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	if u == "" {
		c.Data(http.StatusOK, "image/gif", pixel)
		return
	}
	c.Redirect(http.StatusFound, u)
}

// note writes a click (u set) or an open on the row: the first time stays
// the time, the last address clicked is kept. A click is also an open.
func note(d Deps, as features.ServiceArgs, row, u string, at time.Time) {
	rows := find(as, d, "gtmSendTo", map[string]any{"key": row}, 1)
	if len(rows) == 0 {
		return
	}
	r := rows[0]
	stamp := at.UTC().Format(time.RFC3339)
	set := map[string]any{}
	if str(r, "openedAt") == "" {
		set["openedAt"] = stamp
	}
	if u != "" {
		if str(r, "clickedAt") == "" {
			set["clickedAt"] = stamp
		}
		if str(r, "lastUrl") != u {
			set["lastUrl"] = u
		}
	}
	if len(set) == 0 {
		return
	}
	id := str(r, "_id")
	raw, _ := json.Marshal(map[string]any{"entity": "gtmSendTo", "set": set})
	if res := d.Records.Bus.Execute(bus.Request{ServiceArgs: as, ID: fmt.Sprintf("track-%s-%d", row, at.UnixNano()), Type: "record.update", Target: id, Args: raw}); res.Common.Code >= 300 {
		log.Info(as.Context(), "cannot note a click: %s", res.Common.Message)
	}
}

// href finds a link's address in an HTML body: href="…" or href='…'.
var href = regexp.MustCompile(`(?i)(<a\b[^>]*?\bhref\s*=\s*)("([^"]*)"|'([^']*)')`)

// unescapeAttr undoes the entities an address in an attribute may carry.
var unescapeAttr = strings.NewReplacer("&amp;", "&", "&#38;", "&", "&quot;", `"`, "&#34;", `"`, "&#39;", "'")

// Track is an email body whose http(s) links are replaced by merge fields
// {{track1}}…, and each row's values for them (and {{trackOpen}}, the open
// image, when opens): what a send's recipients' merge takes. Links holding a
// merge field ({{…}}, such as the preferences link) are left alone, as are
// mailto: and links past MaxTrackedLinks; without links, only the open
// image is added.
func Track(k []byte, base string, tenant uint64, body string, rows []string, links, opens bool) (string, map[string]map[string]string, error) {
	base = strings.TrimRight(base, "/")
	var found []string
	out := href.ReplaceAllStringFunc(body, func(m string) string {
		g := href.FindStringSubmatch(m)
		raw := g[3]
		if g[3] == "" {
			raw = g[4]
		}
		u := strings.TrimSpace(unescapeAttr.Replace(raw))
		if !links || strings.Contains(u, "{{") || !trackable(u) || len(found) >= MaxTrackedLinks {
			return m
		}
		found = append(found, u)
		return fmt.Sprintf(`%s"{{track%d}}"`, g[1], len(found))
	})
	if opens {
		img := `<img src="{{trackOpen}}" width="1" height="1" alt="" style="display:block;border:0">`
		if i := strings.LastIndex(strings.ToLower(out), "</body>"); i >= 0 {
			out = out[:i] + img + out[i:]
		} else {
			out += img
		}
	}
	merge := map[string]map[string]string{}
	for _, row := range rows {
		m := map[string]string{}
		for i, u := range found {
			t, err := TrackToken(k, tenant, row, u)
			if err != nil {
				return "", nil, err
			}
			m[fmt.Sprintf("track%d", i+1)] = base + TrackPath + t
		}
		if opens {
			t, err := TrackToken(k, tenant, row, "")
			if err != nil {
				return "", nil, err
			}
			m["trackOpen"] = base + TrackPath + t
		}
		merge[row] = m
	}
	return out, merge, nil
}
