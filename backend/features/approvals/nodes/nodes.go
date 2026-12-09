// Package approvalsnodes is the approvals app's Cognition nodes (forge
// 66c-3): Review link address turns a review link's token into the address
// a client opens, at this deployment's public address, so a graph can mail
// it without knowing where the server is reached.
package approvalsnodes

import (
	"context"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
	uinodes "github.com/SgtFlame/foundation/backend/features/ui/nodes"
)

const source = "approvals"

// ReviewURLID is the Review link address node's type id.
const ReviewURLID = "approvals.reviewUrl"

// Base gives where a tenant's public pages are reached, such as
// https://axiom.example.com, or "" when it is not known.
type Base func(ctx context.Context, tenant uint64) string

var kinds = []string{livenodes.KindAction, livenodes.KindTrigger, uinodes.KindHandler, cognition.KindFunction, cognition.KindAgent}

// Contribute registers the nodes. base may be nil (no public address).
func Contribute(reg *extensions.Registry, base Base) {
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: ReviewURLID, Source: source, Order: 966}, Title: "Review link address", Category: "Approvals",
		Description: "The address a client's reviewer opens for a review link (an apprLink's token): this deployment's public address followed by /r/<token>. Gives problem, and an empty url, when the token is empty or no public address is set (the forms section's public address, the connector hooks' public base URL, or serve's --public-url).",
		Example:     "Review link address of the token approvals.link gave, then put url in the email",
		Tags:        []string{"approvals", "review", "link", "url", "public"},
		Kinds:       kinds,
		Pins: cognition.Pins{
			In: []cognition.Pin{
				cognition.DataPin("token", "Token", "string", "The review link's token"),
			},
			Out: []cognition.Pin{
				cognition.DataPin("url", "Address", "string", "The page's full address, or empty"),
				cognition.DataPin("problem", "Problem", "string", "Why there is no address, or empty"),
			},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			token, _ := cognition.Get[string](in, "token")
			token = strings.TrimSpace(token)
			if token == "" {
				return cognition.Values{"url": "", "problem": "the link has no token"}, "", nil
			}
			b := ""
			if base != nil {
				b = strings.TrimRight(strings.TrimSpace(base(x.Context(), x.Principal.TenantID)), "/")
			}
			if b == "" {
				return cognition.Values{"url": "", "problem": "this server's public address is not set (Settings › Forms › Public address)"}, "", nil
			}
			return cognition.Values{"url": b + "/r/" + token, "problem": ""}, "", nil
		},
	})
}
