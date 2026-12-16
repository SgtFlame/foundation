// Package notifications is one place every app sends what a person must
// see (forge 26e-1, documentation/Notifications.md): a mention, a review
// waiting, mail, an agent's question. A notification is a record of the
// tenant's notification entity type, which only its recipient reads,
// marks read or dismisses; apps send them with Notify (the notify.send
// node), deduplicated by a key so a retried job notifies once.
package notifications

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/records/entities"
)

var log = logging.In("notifications")

// Entity is the notifications' entity type.
const Entity = "notification"

// Action is what sending a notification needs: notification.create, held
// by apps in their tenant with no grant.
const Action = "notification.create"

//go:embed notification.json
var entityJSON []byte

// EntityJSON is the entity type as defined, which Ensure imports.
func EntityJSON() json.RawMessage { return entityJSON }

// Deps are the records' (notifications are records).
type Deps = data.Deps

// Notification is one to send.
type Notification struct {
	// Recipients are user ids; one record is made per recipient.
	Recipients []string `json:"recipients"`
	App        string   `json:"app,omitempty"`
	Kind       string   `json:"kind,omitempty"`
	Title      string   `json:"title"`
	Body       string   `json:"body,omitempty"`
	Link       string   `json:"link,omitempty"`
	// Key makes a notification unique for its recipient
	// (<app>:<subject>:<kind>): sent again with the same key, nothing new
	// is made. Empty never deduplicates.
	Key string `json:"key,omitempty"`
	// Subject is the record it is about, when there is one: a recipient
	// who may not read it is not notified (forge 26e).
	Subject *Subject `json:"subject,omitempty"`
	// Scope is what a person sets a push level for (forge 68l-1), such as
	// nexusSpace:<id>: their browsers get it at that scope's level.
	Scope string `json:"scope,omitempty"`
	// Action is one button the recipient may press (forge 49c-2), such as
	// Done on a step given to them: a command of the sending app, sent as
	// the recipient, so it decides as for anything they send.
	Action *Button `json:"action,omitempty"`
}

// Button is a notification's action: a command of the app that sent it.
type Button struct {
	Title   string          `json:"title"`
	Command string          `json:"command"`
	Target  string          `json:"target,omitempty"`
	Args    json.RawMessage `json:"args,omitempty"`
}

// Subject is a record a notification is about.
type Subject struct {
	Entity string `json:"entity"`
	ID     string `json:"id"`
}

// mayRead says whether the person may read the subject: record.read on
// its entity type and its read rule.
func mayRead(as features.ServiceArgs, d Deps, s *Subject) bool {
	if s == nil || s.Entity == "" || s.ID == "" {
		return true
	}
	ctx := as.Context()
	p := authz.MarkGuest(ctx, as.Principal)
	as.Principal = p
	if authz.Check(ctx, p, "record.read", records.Resource(p, s.Entity)).Err("record.read", s.Entity) != nil {
		return false
	}
	r, _, err := data.Get(as, d, s.Entity, s.ID)
	return err == nil && r != nil
}

// ensured are the tenants whose entity type is published, by the
// projections they were read from (so a test's fresh server is asked
// again), a cache of the projection.
var ensured sync.Map

// ensuring holds a lock per tenant while Ensure runs in this process.
var ensuring sync.Map

type ensuredKey struct {
	store  any
	tenant uint64
}

// Ensure makes sure the tenant's notification entity type is published,
// importing and publishing it as the tenant's service principal the first
// time. Every process may do this at once: the commands' ids make the
// streams drop the copies.
func Ensure(ctx context.Context, d Deps, tenant uint64) error {
	key := ensuredKey{d.Projections, tenant}
	if _, ok := ensured.Load(key); ok {
		return nil
	}
	// One at a time in this process; other processes settle by the
	// commands' ids and by checking again after a refusal
	mu, _ := ensuring.LoadOrStore(key, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	if _, ok := ensured.Load(key); ok {
		return nil
	}
	args := features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipal(tenant)}
	var last string
	want := fieldIDs(entityJSON)
	for try := 0; try < 5; try++ {
		if v, ok, err := d.Projections.Get(ctx, tenant, entities.PublishedProjector, "entity."+Entity); err == nil && ok && v.Value != nil && hasFields(v.Value, want) {
			ensured.Store(key, true)
			return nil
		}
		if try > 0 {
			select {
			case <-ctx.Done():
				return log.Wrap(ctx.Err())
			case <-time.After(time.Duration(100*try) * time.Millisecond):
			}
		}
		var draft entities.Draft
		v, ok, err := d.Projections.Get(ctx, tenant, entities.DraftProjector, "entity."+Entity)
		if err != nil {
			return log.Wrap(err)
		}
		if !ok || v.Value == nil || !hasFields(v.Value, want) {
			// Missing, or made before a field was added (forge 49c-2's
			// action): the type as defined, as a whole new draft
			var e map[string]any
			_ = json.Unmarshal(entityJSON, &e)
			raw, _ := json.Marshal(map[string]any{"entity": e})
			res := d.Bus.Execute(bus.Request{ServiceArgs: args, ID: "notifications-entity-import-" + strconv.Itoa(len(want)), Type: "entity.import", Target: Entity, Args: raw})
			if res.Common.Code >= 300 {
				last = res.Common.Message
				continue
			}
			if v, err = d.Projections.WaitFor(ctx, tenant, entities.DraftProjector, "entity."+Entity, res.Seq, 5*time.Second); err != nil {
				return log.Wrap(err)
			}
		}
		_ = json.Unmarshal(v.Value, &draft)
		if draft.Published > 0 && draft.PublishedRev == draft.Rev {
			continue // published: the projection follows
		}
		raw, _ := json.Marshal(map[string]any{"rev": draft.Rev})
		res := d.Bus.Execute(bus.Request{ServiceArgs: args, ID: "notifications-entity-publish-" + strconv.Itoa(draft.Rev), Type: "entity.publish", Target: Entity, Args: raw})
		if res.Common.Code >= 300 {
			last = res.Common.Message // another caller moved it: look again
			continue
		}
		if _, err := d.Projections.WaitFor(ctx, tenant, entities.PublishedProjector, "entity."+Entity, res.Seq, 5*time.Second); err != nil {
			return log.Wrap(err)
		}
	}
	if v, ok, err := d.Projections.Get(ctx, tenant, entities.PublishedProjector, "entity."+Entity); err == nil && ok && v.Value != nil && hasFields(v.Value, want) {
		ensured.Store(key, true)
		return nil
	}
	return log.Code("notifications_unavailable").Errorf("cannot publish the notification entity type: %s", last)
}

// fieldIDs are the ids of an entity type's fields, in a definition or a
// projection's value.
func fieldIDs(raw []byte) []string {
	var e struct {
		Fields json.RawMessage `json:"fields"`
		Entity *struct {
			Fields json.RawMessage `json:"fields"`
		} `json:"entity"`
	}
	_ = json.Unmarshal(raw, &e)
	fs := e.Fields
	if len(fs) == 0 && e.Entity != nil {
		fs = e.Entity.Fields
	}
	ids := []string{}
	var list []struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(fs, &list) == nil {
		for _, f := range list {
			ids = append(ids, f.ID)
		}
		return ids
	}
	var byID map[string]json.RawMessage
	if json.Unmarshal(fs, &byID) == nil {
		for id := range byID {
			ids = append(ids, id)
		}
	}
	return ids
}

// hasFields says whether an entity type's projected value has every field.
func hasFields(raw []byte, want []string) bool {
	have := map[string]bool{}
	for _, id := range fieldIDs(raw) {
		have[id] = true
	}
	for _, id := range want {
		if !have[id] {
			return false
		}
	}
	return true
}

// RecordID is a notification's record id: from its recipient and key, so
// the same key makes one record, else new each time.
func RecordID(recipient, key string) string {
	if key == "" {
		return strconv.FormatUint(features.NewTSID(), 10)
	}
	sum := sha256.Sum256([]byte(recipient + "\x00" + key))
	return "n" + hex.EncodeToString(sum[:])[:24]
}

// Notify sends n to each recipient as args' principal, which needs
// notification.create in its tenant. The records are made by the tenant's
// service principal, since no one but the recipient may touch them.
// Returns the record ids, one per recipient, made now or before.
func Notify(args features.ServiceArgs, d Deps, n Notification) ([]string, *features.ServiceResponse) {
	ctx := args.Context()
	p := args.Principal
	if err := authz.Check(ctx, p, Action, authz.Tenant(p)).Err(Action, authz.Tenant(p)); err != nil {
		return nil, args.Fail(authz.Status, err)
	}
	if strings.TrimSpace(n.Title) == "" {
		return nil, args.Fail(http.StatusBadRequest, log.Code("bad_notification").New("a notification needs a title"))
	}
	if d.Bus == nil || d.Projections == nil {
		return nil, args.Fail(http.StatusServiceUnavailable, log.Code("notifications_unavailable").New("there are no notifications"))
	}
	if err := Ensure(ctx, d, p.TenantID); err != nil {
		return nil, args.Fail(http.StatusServiceUnavailable, err)
	}
	if n.App == "" && p.Kind == features.PrincipalApp {
		n.App = p.App
	}
	if a := n.Action; a != nil {
		if strings.TrimSpace(a.Title) == "" || n.App == "" || !strings.HasPrefix(a.Command, n.App+".") {
			return nil, args.Fail(http.StatusBadRequest, log.Code("bad_notification").New("a notification's action is a titled command of the app that sends it"))
		}
	}
	as := features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipal(p.TenantID), Meta: args.Meta}
	ids := []string{}
	seen := map[string]bool{}
	// what goes to the recipients' browsers (forge 68l-1): every
	// notification made now or before, since a push not sent before is
	// sent now and one sent is not sent again
	out := Push{Tenant: p.TenantID, App: n.App, Kind: n.Kind, Scope: n.Scope, Title: n.Title, Body: n.Body, Link: n.Link, Key: n.Key}
	defer func() { pushOn(ctx, out) }()
	for _, to := range n.Recipients {
		to = strings.TrimSpace(to)
		if to == "" || to == "0" || seen[to] {
			continue
		}
		seen[to] = true
		if them, ok := person(args, to); ok {
			if muted(readSettings(them), n) || !mayRead(them, d, n.Subject) {
				continue // turned off, or not theirs to see
			}
			purgeLater(args, d, to, readSettings(args).KeepDays)
		} else if n.Subject != nil {
			continue
		}
		id := RecordID(to, n.Key)
		key := data.Key(Entity, id)
		if v, ok, _ := d.Projections.Get(ctx, p.TenantID, data.Projector, key); ok && v.Value != nil {
			ids = append(ids, id) // sent before
			out.To = append(out.To, PushTarget{User: to, Record: id})
			continue
		}
		values := map[string]any{"recipient": to, "app": n.App, "kind": n.Kind, "title": n.Title, "body": n.Body, "link": n.Link, "key": n.Key, "read": false}
		if n.Action != nil {
			values["action"] = n.Action
		}
		raw, _ := json.Marshal(map[string]any{"entity": Entity, "values": values})
		res := d.Bus.Execute(bus.Request{ServiceArgs: as, ID: "notify-" + id, Type: "record.create", Target: id, Args: raw})
		if res.Common.Code >= 300 {
			// Made meanwhile by another process: the same notification
			if v, ok, _ := d.Projections.Get(ctx, p.TenantID, data.Projector, key); ok && v.Value != nil {
				ids = append(ids, id)
				out.To = append(out.To, PushTarget{User: to, Record: id})
				continue
			}
			return ids, &res.Common
		}
		ids = append(ids, id)
		out.To = append(out.To, PushTarget{User: to, Record: id})
	}
	return ids, nil
}
