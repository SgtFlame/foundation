package public

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/docs"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/rest"
	socialnodes "github.com/SgtFlame/foundation/backend/features/social/nodes"
	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
	"github.com/gin-gonic/gin"
)

// MemberPath is where a signed-in member's approval cards read the images
// of the posts asked about (forge 66c-4); a guest's cards use SpacePath.
const MemberPath = "/api/v1/approvals/"

const (
	entityPage = "docsPage"
	entityPost = "gtmSocialPost"
)

// postView is one network's post as the page draws it.
type postView struct {
	Network, Name, Text string
	Images              []socialnodes.ShownImage
}

// Initial is the letter in the post's round badge.
func (p postView) Initial() string {
	r, _ := utf8.DecodeRuneInString(p.Name)
	if r == utf8.RuneError {
		return "•"
	}
	return string(unicode.ToUpper(r))
}

var networkNames = map[string]string{"bluesky": "Bluesky", "mastodon": "Mastodon", "linkedin": "LinkedIn", "x": "X", "facebook": "Facebook", "instagram": "Instagram"}

// askedView is what the "asked" template draws of a request.
type askedView struct {
	requestView
	Token, Account string
}

var templateFuncs = template.FuncMap{
	"asked": func(v view, r requestView) askedView {
		return askedView{requestView: r, Token: v.Token, Account: v.Title}
	},
}

// shownPosts are the posts a request showed when it was asked.
func shownPosts(r data.Record) []socialnodes.ShownPost {
	var posts []socialnodes.ShownPost
	_ = json.Unmarshal(r["posts"], &posts)
	return posts
}

// preview is how a request is drawn: its posts per network, with the
// content item's own text beside them when it says more than its title and
// is not simply one of the posts; or a Docs page, read on its own page.
func preview(r data.Record) (posts []postView, draft string, page bool) {
	entity := str(r, "entity")
	if entity == entityPage {
		return nil, "", true
	}
	for _, p := range shownPosts(r) {
		name := networkNames[p.Network]
		if name == "" {
			name = p.Network
		}
		posts = append(posts, postView{Network: p.Network, Name: name, Text: p.Text, Images: p.Images})
	}
	if len(posts) == 0 || entity == entityPost {
		return posts, "", false
	}
	shown := str(r, "shown")
	_, body, _ := strings.Cut(shown, "\n\n")
	body = strings.TrimSpace(body)
	if body == "" || slices.ContainsFunc(posts, func(p postView) bool { return strings.TrimSpace(p.Text) == body }) {
		return posts, "", false
	}
	return posts, shown, false
}

// asker is who asked, whose own reading of the Volume the request was made
// from: an approver holds no Volume, and sees only what the asker showed.
func asker(r data.Record, tenant uint64) features.Principal {
	return features.Principal{Kind: features.PrincipalUser, UserID: uid(r, "requestedBy"), TenantID: tenant}
}

func root(d Deps) string {
	if d.Root == nil {
		return ""
	}
	return d.Root()
}

// sendImage answers with image i of post p of a request its reader may
// read, only while it is still the image that was shown.
func sendImage(c *gin.Context, d Deps, tenant uint64, r data.Record) {
	gone := func() { c.String(http.StatusNotFound, "This image is no longer the one that was asked about.") }
	if r == nil {
		gone()
		return
	}
	posts := shownPosts(r)
	p, err1 := strconv.Atoi(c.Param("post"))
	i, err2 := strconv.Atoi(c.Param("image"))
	if err1 != nil || err2 != nil || p < 0 || p >= len(posts) || i < 0 || i >= len(posts[p].Images) {
		gone()
		return
	}
	want := posts[p].Images[i]
	im, err := socialnodes.ReadImage(c.Request.Context(), root(d), asker(r, tenant), want.File)
	if err != nil || want.Hash == "" || im.Hash() != want.Hash {
		gone()
		return
	}
	c.Header("Cache-Control", "private, max-age=300")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Header("Referrer-Policy", "no-referrer")
	c.Data(http.StatusOK, im.ContentType, im.Bytes)
}

// named tells whether the request asks this user.
func named(r data.Record, user uint64) bool {
	var approvers []string
	_ = json.Unmarshal(r["approvers"], &approvers)
	return slices.Contains(approvers, strconv.FormatUint(user, 10))
}

// linked opens a request naming the link's guest, with a session.
func (s *Server) linked(c *gin.Context) (Deps, Link, data.Record, bool) {
	d, l, p, ok := s.open(c)
	if !ok {
		return d, l, nil, false
	}
	k, err := key(c.Request.Context(), d, l.Tenant)
	if err != nil || !session(c, k, l, now(d)) {
		c.Redirect(http.StatusSeeOther, Path+l.Token)
		return d, l, nil, false
	}
	r := readAs(c, d, p, entityRequest, c.Param("request"))
	if r == nil || !named(r, l.Guest) {
		notFound(c)
		return d, l, nil, false
	}
	return d, l, r, true
}

// image is a post's image on the review page.
func (s *Server) image(c *gin.Context) {
	if d, l, r, ok := s.linked(c); ok {
		sendImage(c, d, l.Tenant, r)
	}
}

// spaceImage is a post's image on a card in the guest's space.
func (s *Server) spaceImage(c *gin.Context) {
	d, p, tenant, ok := s.spaceGuest(c)
	if !ok {
		return
	}
	r := readAs(c, d, p, entityRequest, c.Param("request"))
	if r != nil && !named(r, p.UserID) {
		r = nil // the row rule says so too: kept here, as spaceWord does
	}
	sendImage(c, d, tenant, r)
}

// memberImage is a post's image on a member's card: the request's row rule
// (its asker and approvers) decides who sees it.
func (s *Server) memberImage(c *gin.Context) {
	d := s.Deps()
	p := rest.Args(c).Principal
	if p.Kind != features.PrincipalUser || p.UserID == 0 || p.TenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "sign in first", "errorCode": "unauthenticated"})
		return
	}
	sendImage(c, d, p.TenantID, readAs(c, d, p, entityRequest, c.Param("request")))
}

// pageAsked is the document of the Docs page a request asks about, only
// while it is still the content that was asked about.
func pageAsked(ctx context.Context, d Deps, tenant uint64, r data.Record) (prosemirror.Node, bool) {
	id, _ := json.Marshal(str(r, "record"))
	found, err := data.Find(features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipalFor(tenant, "approvals")}, d.Records,
		data.Query{Entity: entityPage, Where: map[string]json.RawMessage{"_id": id}, Limit: 1})
	if err != nil || len(found.Records) == 0 {
		return prosemirror.Node{}, false
	}
	volume := str(found.Records[0], "volume")
	raw, err := docs.Deps{Root: root(d)}.ReadPageFile(features.ServiceArgs{Ctx: ctx, Principal: asker(r, tenant)}, docs.PageFile(volume, str(r, "record")))
	if err != nil {
		return prosemirror.Node{}, false
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != str(r, "shown") {
		return prosemirror.Node{}, false
	}
	doc, err := prosemirror.Parse(raw)
	return doc, err == nil
}

// askedPage draws the Docs page a request asks about, to read.
func (s *Server) askedPage(c *gin.Context) {
	d, l, r, ok := s.linked(c)
	if !ok {
		return
	}
	doc, ok := prosemirror.Node{}, false
	if str(r, "entity") == entityPage {
		doc, ok = pageAsked(c.Request.Context(), d, l.Tenant, r)
	}
	if !ok {
		p, _ := guest(c.Request.Context(), l)
		s.page(c, d, l, p, http.StatusConflict, "This page changed since you were asked, so it cannot be shown. Ask for it to be sent again.", "")
		return
	}
	renderDocument(c, documentView{Title: str(r, "title"), Token: l.Token}, doc)
}
