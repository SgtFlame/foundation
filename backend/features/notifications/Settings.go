package notifications

import (
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/config"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// SectionID is the notifications section (forge 26e): how long read
// notifications are kept, and the kinds a person does not want.
const SectionID = "notifications"

// Settings is the notifications section's value.
type Settings struct {
	// KeepDays is how long a read notification is kept before it is
	// purged (0 keeps them).
	KeepDays int `json:"keepDays"`
	// Muted are the kinds a person is not notified of: a kind (mention)
	// or an app's kind (nexus:mention).
	Muted []string `json:"muted"`
}

// Defaults are the section's defaults.
var Defaults = Settings{KeepDays: 30, Muted: []string{}}

const schema = `{
  "type": "object",
  "properties": {
    "keepDays": {"type": "integer", "title": "Keep read notifications (days)", "description": "How long a notification is kept after it is read; older read ones are purged. 0 keeps them.", "min": 0, "max": 3650},
    "muted": {"type": "array", "title": "Kinds I am not notified of", "description": "A kind such as mention or review, or an app's kind such as nexus:mention: notifications of these kinds are not sent to you.", "items": {"type": "string"}}
  }
}`

// ContributeSettings registers the notifications section.
func ContributeSettings(reg *extensions.Registry) {
	defaults, _ := json.Marshal(Defaults)
	config.Sections.Register(reg, config.Section{
		Descriptor:  extensions.Descriptor{ID: SectionID, Order: 765, Source: source},
		Title:       "Notifications",
		Description: "How long read notifications are kept, and the kinds you are not notified of.",
		Category:    []string{"Applications", "Notifications"},
		Scopes:      []string{"app", "tenant", "user"},
		Schema:      json.RawMessage(schema),
		Defaults:    defaults,
	})
}

// settingsFor reads the section as a principal sees it; set by SetSettings.
var settingsFor func(args features.ServiceArgs) Settings

// SetSettings sets how the notifications section is read, as a principal
// sees it (serve.go: config.Read over the config service). Without it the
// defaults hold.
func SetSettings(read func(args features.ServiceArgs) Settings) { settingsFor = read }

func readSettings(args features.ServiceArgs) Settings {
	if settingsFor == nil {
		return Defaults
	}
	return settingsFor(args)
}

// person is a recipient's principal in args' tenant, for reading their
// settings and checking what they may read.
func person(args features.ServiceArgs, user string) (features.ServiceArgs, bool) {
	id, err := strconv.ParseUint(user, 10, 64)
	if err != nil || id == 0 {
		return args, false
	}
	p := features.Principal{Kind: features.PrincipalUser, UserID: id, TenantID: args.Principal.TenantID}
	return features.ServiceArgs{Ctx: args.Ctx, Principal: p, Meta: args.Meta}, true
}

// muted says whether the recipient turned off notifications of n's kind.
func muted(s Settings, n Notification) bool {
	if n.Kind == "" {
		return false
	}
	for _, m := range s.Muted {
		m = strings.TrimSpace(m)
		if m == n.Kind || (n.App != "" && m == n.App+":"+n.Kind) {
			return true
		}
	}
	return false
}

// purged are the recipients whose read notifications this process purged
// lately (a cache: purging again is harmless).
var purged sync.Map

// purgeEvery is how often one recipient's read notifications are looked
// at again.
var purgeEvery = time.Hour

// now is the clock purging reads (a test moves it).
var now = time.Now

// Purge deletes up to 50 of a recipient's read notifications older than
// keepDays, as the tenant's service principal. Every process may purge at
// once: deleting a deleted record changes nothing.
func Purge(args features.ServiceArgs, d Deps, user string, keepDays int) int {
	if keepDays <= 0 || d.Bus == nil || d.Projections == nil {
		return 0
	}
	ctx := args.Context()
	as := features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipal(args.Principal.TenantID), Meta: args.Meta}
	who, _ := json.Marshal(user)
	res, err := data.Find(as, d, data.Query{Entity: Entity, Where: map[string]json.RawMessage{"recipient": who, "read": json.RawMessage("true")},
		Sort: []data.Sort{{Field: "created"}}, Limit: 50})
	if err != nil {
		log.Warn(ctx, "purging notifications: %v", err)
		return 0
	}
	cut := now().Add(-time.Duration(keepDays) * 24 * time.Hour)
	n := 0
	for _, r := range res.Records {
		var id, created string
		_ = json.Unmarshal(r[data.MetaID], &id)
		_ = json.Unmarshal(r["created"], &created)
		at, err := time.Parse(time.RFC3339Nano, created)
		if err != nil || !at.Before(cut) {
			continue
		}
		raw, _ := json.Marshal(map[string]any{"entity": Entity})
		out := d.Bus.Execute(bus.Request{ServiceArgs: as, ID: "notification-purge-" + id, Type: "record.delete", Target: id, Args: raw})
		if out.Common.Code < 300 {
			n++
		}
	}
	return n
}

// purgeLater purges a recipient's old read notifications at most once an
// hour per process.
func purgeLater(args features.ServiceArgs, d Deps, user string, keepDays int) {
	key := struct {
		store  any
		tenant uint64
		user   string
	}{d.Projections, args.Principal.TenantID, user}
	if t, ok := purged.Load(key); ok && time.Since(t.(time.Time)) < purgeEvery {
		return
	}
	purged.Store(key, time.Now())
	Purge(args, d, user, keepDays)
}
