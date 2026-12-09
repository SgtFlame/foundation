package public

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors/oauth"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/gin-gonic/gin"
)

// entityConnect is a request that a guest sign a connection in (forge
// 66d-4a).
const entityConnect = "apprConnect"

// connects are the requests to connect an account asked of the guest, read
// as the guest: those still asked, and those connected in the last
// Decided. One whose connection now holds a sign-in is marked connected
// here, as the app, so the asker sees it without a hook from the sign-in.
func connects(ctx context.Context, d Deps, l Link, p features.Principal) (asked, done []connectView) {
	if d.SignIn == nil {
		return nil, nil
	}
	args := features.ServiceArgs{Ctx: ctx, Principal: p}
	g, _ := json.Marshal(strconv.FormatUint(l.Guest, 10))
	res, err := data.Find(args, d.Records, data.Query{Entity: entityConnect, Where: map[string]json.RawMessage{"guest": g}, Limit: 100,
		Sort: []data.Sort{{Field: "_createdAt", Desc: true}}})
	if err != nil {
		log.Error(ctx, log.Wrap(err), "cannot read a guest's connect requests")
		return nil, nil
	}
	since := now(d).Add(-d.Limits.Decided)
	for _, r := range res.Records {
		cv := connectView{ID: str(r, "_id"), Title: str(r, "title"), Network: str(r, "network"), Account: str(r, "account"), connection: str(r, "connection")}
		switch str(r, "status") {
		case "asked":
			if d.SignedIn != nil {
				if account, ok := d.SignedIn(ctx, l.Tenant, str(r, "connection")); ok {
					markConnected(ctx, d, l, cv.ID, account)
					cv.Account = account
					done = append(done, cv)
					continue
				}
			}
			asked = append(asked, cv)
		case "connected":
			at, _ := time.Parse(time.RFC3339Nano, str(r, "_updatedAt"))
			if at.After(since) {
				done = append(done, cv)
			}
		}
	}
	return asked, done
}

// markConnected sets a request connected, as the approvals app, once.
func markConnected(ctx context.Context, d Deps, l Link, id, account string) {
	raw, _ := json.Marshal(map[string]any{"entity": entityConnect, "set": map[string]any{"status": "connected", "account": account, "connectedAt": now(d).UTC().Format(time.RFC3339)}})
	args := features.ServiceArgs{Ctx: ctx, Principal: features.AppPrincipal(l.Tenant, "approvals")}
	res := d.Records.Bus.Execute(bus.Request{ServiceArgs: args, ID: "review-connected-" + id, Type: "record.update", Target: id, Args: raw})
	if res.Common.Code >= 300 {
		log.With("request", id).Info(ctx, "a connect request was not marked connected: %s", res.Common.Message)
	}
}

func nonce() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// connect starts the sign-in of a request asked of the guest: a link (a
// navigation, which the page's form-action does not limit), answered by a
// redirect to the network's sign-in, which comes back to the page.
func (s *Server) connect(c *gin.Context) {
	d, l, p, ok := s.open(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	k, err := key(ctx, d, l.Tenant)
	if err != nil || !session(c, k, l, now(d)) {
		s.page(c, d, l, p, http.StatusUnauthorized, "Ask for a code to continue.", "")
		return
	}
	if d.SignIn == nil {
		s.page(c, d, l, p, http.StatusServiceUnavailable, "Connecting an account is not available here.", "")
		return
	}
	asked, _ := connects(ctx, d, l, p)
	id := c.Param("request")
	connection := ""
	for _, a := range asked {
		if a.ID == id {
			connection = a.connection
		}
	}
	if connection == "" {
		s.page(c, d, l, p, http.StatusNotFound, "This was already connected or withdrawn.", "")
		return
	}
	n := nonce()
	u, err := d.SignIn(ctx, l.Tenant, connection, Path+l.Token, n)
	if err != nil {
		log.With("request", id).Info(ctx, "a hand-off sign-in did not start: %v", err)
		s.page(c, d, l, p, http.StatusBadGateway, "The sign-in cannot start right now. Ask whoever sent this page to check the connection.", "")
		return
	}
	oauth.SetHandoffCookie(c.Writer, c.Request.TLS != nil, n)
	c.Header("Cache-Control", "no-store")
	c.Redirect(http.StatusSeeOther, u)
}
