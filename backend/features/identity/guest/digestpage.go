package guest

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/identity"
	"github.com/gin-gonic/gin"
	"github.com/nats-io/nats.go/jetstream"
)

// DigestToken is the token of a guest's digest settings link (forge
// 68d-2): their id and a MAC with the deployment's guest key, so the link
// in a digest opens their settings without signing in, and nothing else.
func DigestToken(ctx context.Context, js jetstream.JetStream, user uint64) (string, error) {
	k, err := key(ctx, js)
	if err != nil {
		return "", err
	}
	id := strconv.FormatUint(user, 10)
	return id + "." + digestMAC(k, id), nil
}

func digestMAC(k []byte, id string) string {
	m := hmac.New(sha256.New, k)
	m.Write([]byte("digest:" + id))
	return hex.EncodeToString(m.Sum(nil)[:16])
}

// digestUser checks a digest token, giving the user it names.
func digestUser(ctx context.Context, js jetstream.JetStream, token string) (uint64, bool) {
	id, mac, ok := strings.Cut(token, ".")
	user, err := strconv.ParseUint(id, 10, 64)
	if !ok || err != nil || user == 0 {
		return 0, false
	}
	k, err := key(ctx, js)
	if err != nil {
		return 0, false
	}
	return user, hmac.Equal([]byte(mac), []byte(digestMAC(k, id)))
}

var digestTmpl = template.Must(template.New("digest").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="robots" content="noindex">
<title>Mention digest</title>
<style>
:root{color-scheme:light dark}body{font-family:system-ui,sans-serif;max-width:28rem;margin:3rem auto;padding:0 1rem;line-height:1.5}
fieldset{border:1px solid #8886;border-radius:.5rem;padding:1rem}label{display:block;margin:.4rem 0}
button{margin-top:1rem;padding:.5rem 1.2rem;border-radius:.4rem;border:0;background:#2563eb;color:#fff;font-size:1rem}
.saved{padding:.5rem .8rem;border-radius:.4rem;background:#16a34a22}
</style></head><body>
<h1>Mention digest</h1>
<p>How often should we email {{.Email}} the mentions and replies they have not seen?</p>
{{if .Saved}}<p class="saved">Saved.</p>{{end}}
<form method="post"><fieldset>
<label><input type="radio" name="digest" value="hourly"{{if eq .Digest "hourly"}} checked{{end}}> Every hour</label>
<label><input type="radio" name="digest" value="daily"{{if eq .Digest "daily"}} checked{{end}}> Every day</label>
<label><input type="radio" name="digest" value="weekly"{{if eq .Digest "weekly"}} checked{{end}}> Every week, on
<select name="digestDay">{{range $i, $d := .Days}}<option value="{{$i}}"{{if eq $i $.Day}} selected{{end}}>{{$d}}</option>{{end}}</select></label>
<label><input type="radio" name="digest" value="off"{{if eq .Digest "off"}} checked{{end}}> Never: turn the digest off</label>
</fieldset><button type="submit">Save</button></form>
</body></html>`))

// digestPage shows and saves a guest's digest settings from the link in a
// digest (forge 68d-2, Tony 2026-12-12: disable it or change how often).
func (s *Server) digestPage(c *gin.Context) {
	if !identity.OnGuestHost(c.Request) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	d := s.Deps()
	ctx := c.Request.Context()
	c.Header("Cache-Control", "no-store")
	c.Header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
	c.Header("Referrer-Policy", "no-referrer")
	user, ok := digestUser(ctx, d.JetStream, c.Param("token"))
	var u identity.User
	if !ok || d.DB.WithContext(ctx).First(&u, user).Error != nil || u.Disabled {
		c.String(http.StatusNotFound, "This link is not valid.")
		return
	}
	saved := false
	if c.Request.Method == http.MethodPost {
		set := map[string]any{}
		digest := c.PostForm("digest")
		var day *int
		if v, err := strconv.Atoi(c.PostForm("digestDay")); err == nil {
			day = &v
		}
		var dp *string
		if digest != "" {
			dp = &digest
		}
		if !digestSet(c, set, dp, day) {
			return
		}
		if len(set) > 0 {
			if err := d.DB.WithContext(ctx).Model(&u).Updates(set).Error; err != nil {
				c.String(http.StatusServiceUnavailable, "Try again in a minute.")
				return
			}
			_ = d.DB.WithContext(ctx).First(&u, user).Error
		}
		saved = true
	}
	c.Status(http.StatusOK)
	c.Header("Content-Type", "text/html; charset=utf-8")
	_ = digestTmpl.Execute(c.Writer, map[string]any{"Email": u.Email, "Digest": identity.DigestOf(u), "Day": u.DigestDay, "Saved": saved,
		"Days": []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}})
}
