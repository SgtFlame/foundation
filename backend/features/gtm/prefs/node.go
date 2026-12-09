package gtmprefs

import (
	"context"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
	uinodes "github.com/SgtFlame/foundation/backend/features/ui/nodes"
)

// LinkID is the Preferences link node's type.
const LinkID = "gtm.preferencesLink"

// Base gives a tenant's public address.
type Base func(ctx context.Context, tenant uint64) string

// Contribute registers the Preferences link node.
func Contribute(reg *extensions.Registry, base Base, js func() JetStreamFor) {
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: LinkID, Source: "gtm", Order: 967}, Title: "Preferences link", Category: "Go to market",
		Description: "A contact's signed preferences link (forge 62b-2): /prefs/<token> at this deployment's public address, where the contact chooses their topics or unsubscribes without signing in, for a year. Given a topic, the link to confirm that topic's double opt-in. The token is signed for that contact alone. Gives problem, and an empty url, when the contact is missing or no public address is set.",
		Example:     "Preferences link for the new contact and the topic, then put url in the confirmation email",
		Tags:        []string{"gtm", "consent", "unsubscribe", "link", "public"},
		Kinds:       []string{livenodes.KindAction, livenodes.KindTrigger, uinodes.KindHandler, cognition.KindFunction, cognition.KindAgent},
		Pins: cognition.Pins{
			In: []cognition.Pin{
				cognition.DataPin("contact", "Contact", "string", "The CRM contact's id"),
				{ID: "topic", Name: "Topic", Type: "string", Optional: true, Description: "A topic's id, for the link that confirms its double opt-in"},
			},
			Out: []cognition.Pin{
				cognition.DataPin("url", "Address", "string", "The link's full address, or empty"),
				cognition.DataPin("problem", "Problem", "string", "Why there is no link, or empty"),
			},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			contact, _ := cognition.Get[string](in, "contact")
			topic, _ := cognition.Get[string](in, "topic")
			contact, topic = strings.TrimSpace(contact), strings.TrimSpace(topic)
			if !validID(contact) || (topic != "" && !validID(topic)) {
				return cognition.Values{"url": "", "problem": "give a contact's id"}, "", nil
			}
			b := ""
			if base != nil {
				b = strings.TrimSpace(base(x.Context(), x.Principal.TenantID))
			}
			if b == "" {
				return cognition.Values{"url": "", "problem": "this server's public address is not set (Settings › Forms › Public address)"}, "", nil
			}
			var j JetStreamFor
			if js != nil {
				j = js()
			}
			u, err := Link(x.Context(), j, b, x.Principal.TenantID, contact, topic, time.Now())
			if err != nil {
				return nil, "", err
			}
			return cognition.Values{"url": u, "problem": ""}, "", nil
		},
	})
}
