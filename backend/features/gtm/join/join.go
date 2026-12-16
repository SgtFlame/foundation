// Package gtmjoin joins the Nexus spaces' invites to go to market (forge
// 68u-1): the consent topics a join page asks about are the gtm app's
// gtmTopic records, and a join that came from a landing page's visitor or
// ticked topics is handed to the gtm app as one gtmJoin record, made by the
// app's join.record command keyed by the space membership, so joining
// again makes nothing twice. The app's trigger then makes or matches the
// CRM contact, keeps the touch and records the consents, as blueprints.
package gtmjoin

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/nexus/invites"
	nexuspublic "github.com/SgtFlame/foundation/backend/features/nexus/public"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

var log = logging.In("gtm").Tags("join")

// The gtm app's records and command.
const (
	App         = "gtm"
	EntityTopic = "gtmTopic"
	Command     = "gtm.join.record"
)

func str(r data.Record, field string) string {
	var s string
	_ = json.Unmarshal(r[field], &s)
	return s
}

// Topics reads the consent topics ids name, as the tenant's service, in
// the order given, leaving out retired and missing ones; none when the gtm
// app is not installed.
func Topics(ctx context.Context, d data.Deps, tenant uint64, ids []string) []nexuspublic.Topic {
	if d.Projections == nil {
		return nil
	}
	args := features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipal(tenant)}
	var out []nexuspublic.Topic
	for _, id := range ids {
		r, _, err := data.Get(args, d, EntityTopic, id)
		if err != nil || len(r) == 0 || str(r, "status") == "retired" {
			continue
		}
		text := strings.TrimSpace(str(r, "shown"))
		if text == "" {
			text = strings.TrimSpace(str(r, "description"))
		}
		out = append(out, nexuspublic.Topic{ID: id, Name: str(r, "name"), Text: text})
	}
	return out
}

// Args are the join.record command's arguments.
func Args(j nexuspublic.Joined) map[string]any {
	consents := j.Consents
	if consents == nil {
		consents = []string{}
	}
	topics := j.Topics
	if topics == nil {
		topics = []string{}
	}
	return map[string]any{"email": j.Email, "name": j.Name, "user": strconv.FormatUint(j.User, 10), "space": j.Space, "spaceName": j.SpaceName,
		"invite": j.Invite, "visitor": j.Visitor, "page": j.Page, "status": j.Status, "member": j.Member, "topics": topics, "consents": consents}
}

// Record hands a join to the gtm app: join.record as the app, at the
// membership's id. A join already recorded, or a tenant without the app,
// is left as it is.
func Record(ctx context.Context, b *bus.Bus, j nexuspublic.Joined) {
	if b == nil {
		return
	}
	raw, _ := json.Marshal(Args(j))
	res := b.Execute(bus.Request{ServiceArgs: features.ServiceArgs{Ctx: ctx, Principal: features.AppPrincipal(j.Tenant, App)},
		ID: "gtmjoin-" + j.Membership, Type: Command, Target: j.Membership, Args: raw})
	if res.Common.Code >= 300 && res.Common.Code != 409 {
		log.Debug(ctx, "the join was not handed to go to market: %s", res.Common.Message)
	}
}

// EntityInvite is the Nexus invites join links are read from.
const EntityInvite = "nexusInvite"

// Links gives the join links of the open invites ids name, as the tenant's
// service (forge 68u-1): only an open invite, not revoked, not expired
// and not used up lets a landing page link to it, on the first guest
// host; none without a guest host.
func Links(ctx context.Context, d data.Deps, tenant uint64, hosts []string, ids []string, now time.Time) map[string]string {
	out := map[string]string{}
	if d.Projections == nil || len(hosts) == 0 {
		return out
	}
	args := features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipal(tenant)}
	for _, id := range ids {
		if _, done := out[id]; done || id == "" {
			continue
		}
		r, _, err := data.Get(args, d, EntityInvite, id)
		if err != nil || len(r) == 0 || str(r, "kind") != "open" {
			continue
		}
		var revoked bool
		var uses, max float64
		_ = json.Unmarshal(r["revoked"], &revoked)
		_ = json.Unmarshal(r["uses"], &uses)
		_ = json.Unmarshal(r["maxUses"], &max)
		if revoked || (max > 0 && uses >= max) {
			continue
		}
		if at, err := time.Parse(time.RFC3339, str(r, "expiresAt")); err == nil && now.After(at) {
			continue
		}
		token := str(r, "token")
		if !strings.HasPrefix(token, "i"+strconv.FormatUint(tenant, 10)+"_") {
			continue
		}
		out[id] = invites.JoinURL(hosts, token)
	}
	return out
}

