package public

import (
	"context"
	"encoding/json"
	"html/template"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/text/docx"
	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
	"github.com/gin-gonic/gin"
)

// entityShare is a document shared with guests (forge 66e-3), such as a
// client's monthly report.
const entityShare = "apprShare"

type shareView struct {
	ID, Title, Note, SharedAt string
	doc                       json.RawMessage
	sharedAt                  time.Time
}

// shares are the documents shared with the guest, read as the guest (their
// role's row rule hides revoked ones and others' guests'), newest first;
// a link made for a client shows only that client's.
func shares(ctx context.Context, d Deps, l Link, p features.Principal) []shareView {
	args := features.ServiceArgs{Ctx: ctx, Principal: p}
	res, err := data.Find(args, d.Records, data.Query{Entity: entityShare, Limit: 100})
	if err != nil {
		log.Error(ctx, log.Wrap(err), "cannot read a guest's shared documents")
		return nil
	}
	var out []shareView
	g := strconv.FormatUint(l.Guest, 10)
	for _, r := range res.Records {
		var guests []string
		var revoked bool
		_ = json.Unmarshal(r["guests"], &guests)
		_ = json.Unmarshal(r["revoked"], &revoked)
		if revoked || !slices.Contains(guests, g) || (l.Client != "" && str(r, "client") != "" && str(r, "client") != l.Client) {
			continue
		}
		at, _ := time.Parse(time.RFC3339Nano, str(r, "sharedAt"))
		sv := shareView{ID: str(r, "_id"), Title: str(r, "title"), Note: str(r, "note"), doc: json.RawMessage(r["doc"]), sharedAt: at}
		if !at.IsZero() {
			sv.SharedAt = at.UTC().Format("January 2, 2006")
		}
		out = append(out, sv)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].sharedAt.After(out[j-1].sharedAt); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// shared opens one document shared with the guest, with a session.
func (s *Server) shared(c *gin.Context) (shareView, bool) {
	d, l, p, ok := s.open(c)
	if !ok {
		return shareView{}, false
	}
	ctx := c.Request.Context()
	k, err := key(ctx, d, l.Tenant)
	if err != nil || !session(c, k, l, now(d)) {
		c.Redirect(http.StatusSeeOther, Path+l.Token)
		return shareView{}, false
	}
	id := c.Param("share")
	for _, sv := range shares(ctx, d, l, p) {
		if sv.ID == id && len(sv.doc) > 0 {
			return sv, true
		}
	}
	s.page(c, d, l, p, http.StatusNotFound, "That document is no longer shared with you.", "")
	return shareView{}, false
}

type documentView struct {
	Title, Token, ID, Note, SharedAt string
	Body                             template.HTML
}

// document draws a shared document as a page to read or print.
func (s *Server) document(c *gin.Context) {
	sv, ok := s.shared(c)
	if !ok {
		return
	}
	doc, err := prosemirror.Parse(sv.doc)
	if err != nil {
		log.With("share", sv.ID).Error(c.Request.Context(), log.Wrap(err), "a shared document cannot be read")
		notFound(c)
		return
	}
	renderDocument(c, documentView{Title: sv.Title, Token: c.Param("token"), ID: sv.ID, Note: sv.Note, SharedAt: sv.SharedAt}, doc)
}

// renderDocument draws doc as the view's body.
func renderDocument(c *gin.Context, v documentView, doc prosemirror.Node) {
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Frame-Options", "DENY")
	c.Header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; form-action 'self'; frame-ancestors 'none'")
	c.Status(http.StatusOK)
	// prosemirror.HTML escapes every text and keeps only safe links
	v.Body = template.HTML(prosemirror.HTML(doc))
	if err := pages.ExecuteTemplate(c.Writer, "document.html", v); err != nil {
		log.Error(c.Request.Context(), log.Wrap(err), "cannot render a document")
	}
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9 ._-]+`)

// word sends a shared document as a Word file.
func (s *Server) word(c *gin.Context) {
	sv, ok := s.shared(c)
	if !ok {
		return
	}
	w, err := docx.Write(sv.doc, docx.Options{Title: sv.Title})
	if err != nil {
		log.With("share", sv.ID).Error(c.Request.Context(), log.Wrap(err), "a shared document cannot be written as Word")
		notFound(c)
		return
	}
	name := strings.TrimSpace(unsafeName.ReplaceAllString(sv.Title, ""))
	if name == "" {
		name = "document"
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Content-Disposition", `attachment; filename="`+name+`.docx"`)
	c.Data(http.StatusOK, "application/vnd.openxmlformats-officedocument.wordprocessingml.document", w.Bytes)
}
