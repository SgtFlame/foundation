package wiring

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	foundation "github.com/SgtFlame/foundation/backend/features"
	approvalsnodes "github.com/SgtFlame/foundation/backend/features/approvals/nodes"
	approvalspublic "github.com/SgtFlame/foundation/backend/features/approvals/public"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/connectors/oauth"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/identity/guest"
	"github.com/gin-gonic/gin"
)

// Approvals (forge 66c-2): the review pages at /r/<token>, where a guest
// approver decides by a link and a code sent to their email through the
// link's outgoing mail connection, as the person who sent the link. The
// approvals library app's definitions are features/approvals/app, seeded
// by Forge's starter.
func init() {
	Register(Feature{
		Name: "approvals",
		// Review link address (forge 66c-3), at the forms' public address
		Contribute: func(reg *extensions.Registry, env *Env) error {
			approvalsnodes.Contribute(reg, func(ctx context.Context, tenant uint64) string { return formsBase(ctx, env, tenant) })
			return nil
		},
		Routes: func(router gin.IRouter, env *Env) {
			approvalspublic.Register(router, func() approvalspublic.Deps {
				return approvalspublic.Deps{Records: env.RecordDeps(), JetStream: env.JetStreamFor, Send: func(ctx context.Context, l approvalspublic.Link, to, code string) error {
					return sendReviewCode(env, ctx, l, to, code)
				},
					// a client connects an account from the page (forge 66d-4a)
					SignIn: func(ctx context.Context, tenant uint64, connection, returnTo, nonce string) (string, error) {
						return oauth.StartHandoff(ctx, env.OAuthDeps(), tenant, connection, returnTo, nonce)
					},
					SignedIn: func(ctx context.Context, tenant uint64, connection string) (string, bool) {
						cd := env.Connections()
						if cd.Projections == nil {
							return "", false
						}
						c, ok, err := connections.Get(ctx, cd.Projections, tenant, connection)
						if err != nil || !ok || c.Secrets[connections.OAuthSecret] == "" {
							return "", false
						}
						return c.Account, true
					},
					// the posts' images and pages asked about (forge 66c-4)
					Root: func() string { return env.Knowledge().Root },
					// a client's people download and connect from the space's cards (forge 66g-3)
					Guest: func(r *http.Request) (foundation.Principal, error) {
						if env.Identity == nil {
							return foundation.AnonymousPrincipal(), errors.New("guests are not set up here")
						}
						return guest.Authenticate(r, env.Identity.Signer)
					},
				}
			})
		},
	})
}

// sendReviewCode mails a review code through the link's mail connection
// (a mail.transport@1 connection), as the link's sender, whose own
// connection it is.
func sendReviewCode(env *Env, ctx context.Context, l approvalspublic.Link, to, code string) error {
	d := env.Connectors().Dispatcher
	if d == nil || l.Connection == "" || l.By == 0 {
		return errors.New("no mail connection is set for this link")
	}
	msg := map[string]any{
		"to":      []map[string]any{{"address": to}},
		"subject": code + " is your code for " + l.Title,
		"format":  "text",
		"body":    "Your code to open the review page for " + l.Title + " is " + code + ".\n\nIt works for ten minutes. If you did not ask for it, you can ignore this email.",
	}
	if l.From != "" {
		msg["from"] = map[string]any{"address": l.From}
	}
	raw, _ := json.Marshal(map[string]any{"message": msg})
	args := foundation.ServiceArgs{Ctx: ctx, Principal: foundation.Principal{Kind: foundation.PrincipalUser, UserID: l.By, TenantID: l.Tenant}}
	args.Meta = args.Meta.WithFeature("approvals-review-code")
	if _, e := d.Call(args, connectors.Call{Contract: "mail.transport@1", Operation: "send", Connection: l.Connection, Args: raw}); e != nil {
		return e
	}
	return nil
}
