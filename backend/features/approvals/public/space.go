package public

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/connectors/oauth"
	"github.com/SgtFlame/foundation/backend/features/identity"
	"github.com/SgtFlame/foundation/backend/features/nexus/invites"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/text/docx"
	"github.com/gin-gonic/gin"
)

// SpacePath is where a guest who reads a card in a client's space (forge
// 66g-3) downloads a shared report and connects an account: routes on the
// guest host, under the guest session's cookie path, for a guest signed in
// with no review link.
const SpacePath = "/api/v1/guest/approvals/"

// registerSpace adds the guest routes of the space's cards.
func registerSpace(router gin.IRouter, s *Server) {
	router.GET(SpacePath+":tenant/s/:share/docx", s.spaceWord)
	router.GET(SpacePath+":tenant/i/:request/:post/:image", s.spaceImage)
	router.GET(SpacePath+":tenant/connect/:request", s.spaceConnect)
	router.GET(SpacePath+":tenant/connected/:request", s.spaceConnected)
}

// spaceGuest is the signed-in guest as a guest of the tenant the path
// names; false (and answered) when there is no guest session or they are
// no guest there.
func (s *Server) spaceGuest(c *gin.Context) (Deps, features.Principal, uint64, bool) {
	d := s.Deps()
	tenant, err := strconv.ParseUint(c.Param("tenant"), 10, 64)
	if err != nil || tenant == 0 || d.Guest == nil {
		notFound(c)
		return d, features.Principal{}, 0, false
	}
	g, err := d.Guest(c.Request)
	if err != nil || g.UserID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "sign in first", "errorCode": "unauthenticated"})
		return d, features.Principal{}, 0, false
	}
	p := authz.MarkGuest(c.Request.Context(), features.Principal{Kind: features.PrincipalUser, UserID: g.UserID, TenantID: tenant})
	if !p.Guest {
		notFound(c)
		return d, features.Principal{}, 0, false
	}
	return d, p, tenant, true
}

// readAs reads one record as the guest: nil when their role and its row
// rule do not let them.
func readAs(c *gin.Context, d Deps, p features.Principal, entity, id string) data.Record {
	args := features.ServiceArgs{Ctx: c.Request.Context(), Principal: p}
	idJSON, _ := json.Marshal(id)
	res, err := data.Find(args, d.Records, data.Query{Entity: entity, Where: map[string]json.RawMessage{"_id": idJSON}, Limit: 1})
	if err != nil || len(res.Records) == 0 {
		return nil
	}
	return res.Records[0]
}

// spaceWord sends a report shared with the guest as a Word file, as the
// review page's download does.
func (s *Server) spaceWord(c *gin.Context) {
	d, p, _, ok := s.spaceGuest(c)
	if !ok {
		return
	}
	r := readAs(c, d, p, entityShare, c.Param("share"))
	var revoked bool
	var guests []string
	if r != nil {
		_ = json.Unmarshal(r["revoked"], &revoked)
		_ = json.Unmarshal(r["guests"], &guests)
	}
	// the row rule says so too: kept here, as shares does
	if r == nil || revoked || !slices.Contains(guests, strconv.FormatUint(p.UserID, 10)) || len(r["doc"]) == 0 {
		notFound(c)
		return
	}
	title := str(r, "title")
	w, err := docx.Write(json.RawMessage(r["doc"]), docx.Options{Title: title})
	if err != nil {
		log.With("share", c.Param("share")).Error(c.Request.Context(), log.Wrap(err), "a shared document cannot be written as Word")
		notFound(c)
		return
	}
	name := strings.TrimSpace(unsafeName.ReplaceAllString(title, ""))
	if name == "" {
		name = "document"
	}
	c.Header("Content-Disposition", `attachment; filename="`+name+`.docx"`)
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "application/vnd.openxmlformats-officedocument.wordprocessingml.document", w.Bytes)
}

// spaceConnect starts the sign-in of a connect request asked of the guest,
// as the review page's Connect does, coming back to spaceConnected.
func (s *Server) spaceConnect(c *gin.Context) {
	d, p, tenant, ok := s.spaceGuest(c)
	if !ok {
		return
	}
	id := c.Param("request")
	r := readAs(c, d, p, entityConnect, id)
	if r == nil || str(r, "guest") != strconv.FormatUint(p.UserID, 10) || str(r, "status") != "asked" || str(r, "connection") == "" || d.SignIn == nil {
		notFound(c)
		return
	}
	n := nonce()
	u, err := d.SignIn(c.Request.Context(), tenant, str(r, "connection"), SpacePath+strconv.FormatUint(tenant, 10)+"/connected/"+id, n)
	if err != nil {
		log.With("request", id).Info(c.Request.Context(), "a hand-off sign-in from a space did not start: %v", err)
		c.JSON(http.StatusBadGateway, gin.H{"message": "The sign-in cannot start right now. Ask whoever asked you to check the connection.", "errorCode": "signin_failed"})
		return
	}
	oauth.SetHandoffCookie(c.Writer, c.Request.TLS != nil, n)
	c.Header("Cache-Control", "no-store")
	c.Redirect(http.StatusSeeOther, u)
}

// spaceConnected marks the request connected once its connection holds a
// sign-in, then goes back to the guest client.
func (s *Server) spaceConnected(c *gin.Context) {
	d, p, tenant, ok := s.spaceGuest(c)
	if !ok {
		return
	}
	id := c.Param("request")
	r := readAs(c, d, p, entityConnect, id)
	if r != nil && str(r, "guest") == strconv.FormatUint(p.UserID, 10) && str(r, "status") == "asked" && d.SignedIn != nil {
		if account, ok := d.SignedIn(c.Request.Context(), tenant, str(r, "connection")); ok {
			markConnected(c.Request.Context(), d, Link{Tenant: tenant}, id, account)
		}
	}
	c.Header("Cache-Control", "no-store")
	c.Redirect(http.StatusSeeOther, "/")
}

// yourSpace is the review page's way into the client's space (forge
// 66g-3): Open your space for a guest who has joined it, Join your space
// (their personal invite's link) for one who has not; nothing when the
// link names no client, the client's space is not open to them or no
// guest host is set.
func yourSpace(c *gin.Context, d Deps, l Link, guestEmail string) (url string, joined bool) {
	ctx := c.Request.Context()
	if l.Client == "" {
		return "", false
	}
	hosts := identity.GuestHosts(ctx)
	if len(hosts) == 0 {
		return "", false
	}
	args := features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipal(l.Tenant)}
	one := func(entity string, where map[string]any) []data.Record {
		w := map[string]json.RawMessage{}
		for k, v := range where {
			w[k], _ = json.Marshal(v)
		}
		res, err := data.Find(args, d.Records, data.Query{Entity: entity, Where: w, Limit: 50})
		if err != nil {
			return nil
		}
		return res.Records
	}
	clients := one("cwClient", map[string]any{"_id": l.Client})
	if len(clients) == 0 {
		return "", false
	}
	var open bool
	_ = json.Unmarshal(clients[0]["spaceOpen"], &open)
	space := str(clients[0], "space")
	if !open || space == "" {
		return "", false
	}
	tenant := strconv.FormatUint(l.Tenant, 10)
	if len(one("nexusSpaceMember", map[string]any{"_id": space + "-" + strconv.FormatUint(l.Guest, 10)})) > 0 {
		return "https://" + hosts[0] + "/" + tenant + "/" + space + "/" + space + "-approvals", true
	}
	addr := strings.ToLower(strings.TrimSpace(guestEmail))
	for _, inv := range one("nexusInvite", map[string]any{"space": space, "email": addr}) {
		var revoked bool
		_ = json.Unmarshal(inv["revoked"], &revoked)
		if str(inv, "kind") == "personal" && !revoked && str(inv, "token") != "" && str(inv, "status") != "added" {
			return invites.JoinURL(hosts, str(inv, "token")), false
		}
	}
	return "", false
}
