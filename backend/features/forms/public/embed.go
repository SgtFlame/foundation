package public

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// Embedding (forge 45b-2): a site puts a public form on its own page with
//
//	<script src="https://<axiom>/f/<token>/embed.js" async></script>
//
// which puts an iframe of the form where the script tag is, passes the
// page's own query (utm_* and the like, for hidden fields) to it, and
// resizes it to the form's height, which the form's page posts to its
// parent. A form with a redirect after its confirmation asks the script to
// move the whole page there (forge 45g). The form's page allows any frame
// ancestor.

// embedScript is embed.js; {{origin}} and {{token}} are filled per form.
const embedScript = `(function () {
  var me = document.currentScript
  if (!me) return
  var origin = {{origin}}, token = {{token}}
  var frame = document.createElement('iframe')
  frame.src = origin + '/f/' + token + location.search
  frame.title = me.getAttribute('data-title') || 'Form'
  frame.loading = 'lazy'
  frame.style.cssText = 'display:block;width:100%;border:0;min-height:320px;color-scheme:normal'
  frame.setAttribute('allow', 'clipboard-write')
  me.parentNode.insertBefore(frame, me)
  window.addEventListener('message', function (e) {
    if (e.origin !== origin || e.source !== frame.contentWindow) return
    var m = e.data
    if (m && m.type === 'axiom-form-height' && typeof m.height === 'number' && m.height > 0 && m.height < 100000) {
      frame.style.height = Math.ceil(m.height) + 'px'
    }
    if (m && m.type === 'axiom-form-redirect' && typeof m.url === 'string' && (/^https:\/\//.test(m.url) || m.url.indexOf(origin + '/') === 0)) {
      location.assign(m.url)
    }
  })
})()
`

func (s *Server) embed(c *gin.Context) {
	d := s.Deps()
	_, ok := find(c.Request.Context(), d, c.Param("token"))
	c.Header("Content-Type", "text/javascript; charset=utf-8")
	c.Header("X-Content-Type-Options", "nosniff")
	if !ok {
		c.Header("Cache-Control", "no-store")
		c.String(http.StatusNotFound, "/* this form does not exist or is not taking answers */\n")
		return
	}
	scheme := "https"
	if c.Request.TLS == nil && !strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") {
		scheme = "http"
	}
	origin := scheme + "://" + c.Request.Host
	js := strings.NewReplacer("{{origin}}", jsString(origin), "{{token}}", jsString(c.Param("token"))).Replace(embedScript)
	c.Header("Cache-Control", "public, max-age=300")
	c.String(http.StatusOK, js)
}

// jsString quotes s as a JavaScript string literal safe inside a script.
func jsString(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		switch {
		case r == '\'' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == '<' || r == '>' || r == '&' || r == 0x2028 || r == 0x2029:
			b.WriteString(`\u`)
			const hex = "0123456789abcdef"
			b.WriteByte(hex[r>>12&0xf])
			b.WriteByte(hex[r>>8&0xf])
			b.WriteByte(hex[r>>4&0xf])
			b.WriteByte(hex[r&0xf])
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}
