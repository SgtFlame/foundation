package pace

import (
	"context"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
	"github.com/nats-io/nats.go/jetstream"
)

// NodeID is the Send allowance node's type.
const NodeID = "mail.bulkPace"

// JetStreamFor gives a tenant's JetStream.
type JetStreamFor func(ctx context.Context, tenant uint64) (jetstream.JetStream, error)

// Contribute registers the Send allowance node; js is read late.
func Contribute(reg *extensions.Registry, js func() JetStreamFor) {
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: NodeID, Source: "mailbulk", Order: 968}, Title: "Send allowance", Category: "Connectors",
		Description: "Takes up to count bulk sends from a connection's shared allowance (forge 62c-1c): its daily cap (sends a UTC day, 0 for none) and pace (sends a second, 0 for none), kept in the tenant's JetStream so every process sending through the connection shares them. What is granted is reserved: send that many after waitMs. Granted 0 means the day's cap is spent or the pace is more than four minutes behind: ask again at resumeAt.",
		Example:     "Send allowance for the batch's 50 recipients on the send's connection, then wait waitMs and send the first granted",
		Tags:        []string{"email", "bulk", "rate limit", "pace"},
		Kinds:       []string{livenodes.KindAction, cognition.KindFunction},
		External:    true,
		Sample:      cognition.Values{"granted": float64(1), "waitMs": float64(0), "usedToday": float64(1), "resumeAt": ""},
		Pins: cognition.Pins{
			In: []cognition.Pin{
				cognition.DataPin("connection", "Connection", "string", "The mail.bulk connection's id"),
				cognition.DataPin("count", "Count", "number", "How many sends are wanted"),
				{ID: "daily", Name: "Daily cap", Type: "number", Optional: true, Description: "Sends a UTC day through the connection; 0 or unset for none"},
				{ID: "perSecond", Name: "Per second", Type: "number", Optional: true, Description: "Sends a second through the connection; 0 or unset for no pace"},
			},
			Out: []cognition.Pin{
				cognition.DataPin("granted", "Granted", "number", "How many may be sent now, after waitMs"),
				cognition.DataPin("waitMs", "Wait", "number", "Milliseconds to wait before sending"),
				cognition.DataPin("usedToday", "Used today", "number", "Sends counted today, this grant's included"),
				cognition.DataPin("resumeAt", "Resume at", "string", "When granted is 0: when to ask again, RFC 3339; else empty"),
			},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			conn, _ := cognition.Get[string](in, "connection")
			count, _ := cognition.Get[float64](in, "count")
			daily, _ := cognition.Get[float64](in, "daily")
			per, _ := cognition.Get[float64](in, "perSecond")
			conn = strings.TrimSpace(conn)
			if conn == "" || count <= 0 {
				return cognition.Values{"granted": float64(0), "waitMs": float64(0), "usedToday": float64(0), "resumeAt": ""}, "", nil
			}
			var j JetStreamFor
			if js != nil {
				j = js()
			}
			if j == nil {
				return cognition.Values{"granted": count, "waitMs": float64(0), "usedToday": float64(0), "resumeAt": ""}, "", nil
			}
			s, err := j(x.Context(), x.Principal.TenantID)
			if err != nil {
				return nil, "", err
			}
			kv, err := Open(x.Context(), s, x.Principal.TenantID)
			if err != nil {
				return nil, "", err
			}
			g, err := Take(x.Context(), kv, conn, int(count), Limits{Daily: int(daily), PerSecond: per}, time.Now())
			if err != nil {
				return nil, "", err
			}
			resume := ""
			if g.Granted == 0 {
				resume = g.ResumeAt.Format(time.RFC3339)
			}
			return cognition.Values{"granted": float64(g.Granted), "waitMs": float64(g.Wait), "usedToday": float64(g.UsedToday), "resumeAt": resume}, "", nil
		},
	})
}
