package assignments

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/live/project"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// WakeDeps are what waking standing assignments needs (forge 49f-1): the
// projections whose record and connector events it follows, the records it
// reads as the service and as each assignment's agent, and the bus it sends
// assignments.wake on as the app.
type WakeDeps struct {
	Projections *project.Projections
	Data        data.Deps
	Bus         *bus.Bus
	// Connection reads a connection; connections.Get over Projections
	// when nil.
	Connection func(ctx context.Context, tenant uint64, id string) (connections.Connection, bool, error)
}

// WakeFollower is the follower of a tenant's record changes and the durable
// consumer of its connector events that wake standing assignments.
const WakeFollower = "assignments.wakes"

// wakeConsumer is WakeFollower's consumer on CX_<tenant>.
const wakeConsumer = "asg_wakes"

// A wake is one of a standing assignment's wakes, as create normalized it.
type wake struct {
	Kind       string         `json:"kind"`
	Entity     string         `json:"entity"`
	Events     []string       `json:"events"`
	Where      map[string]any `json:"where"`
	Connection string         `json:"connection"`
	Contract   string         `json:"contract"`
	Event      string         `json:"event"`
}

// standing is a standing assignment still going, with what wakes it.
type standing struct {
	ID      string
	Agent   uint64
	AskedBy uint64
	Created time.Time
	Wakes   []wake
}

// watchers caches each tenant's standing assignments for a few seconds; an
// assignment's own change, seen by this process, drops it at once.
type watchers struct {
	mu     sync.Mutex
	byTent map[uint64]watched
}

type watched struct {
	at   time.Time
	list []standing
}

const watchedFor = 5 * time.Second

func (w *watchers) drop(tenant uint64) {
	w.mu.Lock()
	delete(w.byTent, tenant)
	w.mu.Unlock()
}

func (w *watchers) of(ctx context.Context, d WakeDeps, tenant uint64) []standing {
	w.mu.Lock()
	got, ok := w.byTent[tenant]
	w.mu.Unlock()
	if ok && time.Since(got.at) < watchedFor {
		return got.list
	}
	res, err := data.Find(tenantArgs(ctx, tenant), d.Data, data.Query{Entity: EntityAssignment, Where: map[string]json.RawMessage{"standing": json.RawMessage(`true`)}})
	if err != nil {
		return nil // the app is not installed there, or not yet
	}
	var list []standing
	for _, r := range res.Records {
		if slices.Contains([]string{"done", "failed", "cancelled"}, str(r["status"])) {
			continue
		}
		var s standing
		s.ID = str(r[data.MetaID])
		s.Agent, _ = strconv.ParseUint(str(r["agent"]), 10, 64)
		s.AskedBy, _ = strconv.ParseUint(str(r["askedBy"]), 10, 64)
		s.Created, _ = time.Parse(time.RFC3339Nano, str(r[data.MetaCreatedAt]))
		_ = json.Unmarshal(r["wakes"], &s.Wakes)
		if s.ID != "" && s.Agent != 0 && len(s.Wakes) > 0 {
			list = append(list, s)
		}
	}
	w.mu.Lock()
	if w.byTent == nil {
		w.byTent = map[uint64]watched{}
	}
	w.byTent[tenant] = watched{at: time.Now(), list: list}
	w.mu.Unlock()
	return list
}

// StartWakes wakes standing assignments on what they watch (forge 49f-1),
// in every process, sharing each tenant's follower and consumer: a change
// to a record of an entity type a record wake names (created or updated,
// matching its where, made by anyone but the assignment's own agent, and
// one that agent may read) and a connector event a connector wake names (on
// a connection its asker may use) each send assignments.wake as the app,
// with an id naming the assignment and the change, so a retry wakes once.
// Schedules need nothing here: turn.end sets a standing assignment's next
// due time as its wait's timeout. A sweep every period follows tenants made
// since.
func StartWakes(ctx context.Context, deps func() WakeDeps, tenants func() ([]uint64, error), period time.Duration) error {
	if period <= 0 {
		period = 30 * time.Second
	}
	cache := &watchers{}
	served := map[uint64]bool{}
	serve := func() {
		ids, err := tenants()
		if err != nil {
			log.Error(ctx, err, "assignments: cannot list the tenants to wake standing assignments in")
			return
		}
		for _, t := range ids {
			if t == features.GlobalTenantID || served[t] {
				continue
			}
			if err := followWakes(ctx, deps, cache, t); err != nil {
				log.Error(ctx, err, "assignments: cannot follow tenant %d for standing assignments", t)
				continue
			}
			served[t] = true
		}
	}
	serve()
	go func() {
		tick := time.NewTicker(period)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				serve()
			}
		}
	}()
	return nil
}

func followWakes(ctx context.Context, deps func() WakeDeps, cache *watchers, tenant uint64) error {
	d := deps()
	err := d.Projections.FollowNew(ctx, tenant, live.AreaRecords, WakeFollower, "Wakes standing assignments when records they watch change.",
		[]string{fmt.Sprintf("evt.%d.rec.>", tenant)}, func(e live.Event) error {
			wakeOnRecord(ctx, deps(), cache, tenant, e)
			return nil
		})
	if err != nil {
		return err
	}
	js, err := d.Projections.JetStreamFor(ctx, tenant)
	if err != nil {
		return err
	}
	stream, err := connectors.EventStream(ctx, js, tenant)
	if err != nil {
		return err
	}
	cons, err := stream.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
		Durable: wakeConsumer, Description: "Wakes standing assignments when a connector event they watch arrives.", FilterSubject: fmt.Sprintf("cx.event.%d.>", tenant),
		AckPolicy: jetstream.AckExplicitPolicy, DeliverPolicy: jetstream.DeliverNewPolicy, AckWait: 30 * time.Second,
	})
	if err != nil {
		return err
	}
	cc, err := cons.Consume(func(m jetstream.Msg) {
		var e live.Event
		if json.Unmarshal(m.Data(), &e) == nil {
			var seq uint64
			if meta, err := m.Metadata(); err == nil {
				seq = meta.Sequence.Stream
			}
			wakeOnConnector(ctx, deps(), cache, tenant, e, m.Headers().Get(connectors.HeaderEventContract), seq)
		}
		_ = m.Ack()
	})
	if err != nil {
		return err
	}
	go func() { <-ctx.Done(); cc.Stop() }()
	return nil
}

// recordEvent is what a record event is to a record wake: created,
// updated (items added or removed too), or nothing.
func recordEvent(t string) string {
	switch t {
	case data.EventCreated:
		return "created"
	case data.EventUpdated, data.EventAdded, data.EventRemoved:
		return "updated"
	}
	return ""
}

func wakeOnRecord(ctx context.Context, d WakeDeps, cache *watchers, tenant uint64, e live.Event) {
	entity, id := e.Target.Type, e.Target.ID
	if strings.HasPrefix(entity, "asg") {
		if entity == EntityAssignment {
			cache.drop(tenant)
		}
		return
	}
	ev := recordEvent(e.Type)
	if ev == "" {
		return
	}
	for _, s := range cache.of(ctx, d, tenant) {
		if e.AgentID != 0 && e.AgentID == s.Agent || e.Time.Before(s.Created) {
			continue // its own agent's change, or one from before it was given
		}
		for _, w := range s.Wakes {
			if w.Kind != "record" || w.Entity != entity || !slices.Contains(w.Events, ev) {
				continue
			}
			// what its agent may read: the type, and the record by its rules
			args := features.ServiceArgs{Ctx: ctx, Principal: features.AgentPrincipal(tenant, s.Agent, s.AskedBy)}
			if !authz.Check(ctx, args.Principal, "record.read", records.Resource(args.Principal, entity)).Allowed {
				break
			}
			r, _, err := data.Get(args, d.Data, entity, id)
			if err != nil || r == nil || !matches(r, w.Where) {
				break
			}
			sendWake(ctx, d, tenant, s.ID, fmt.Sprintf("asgwake-%s-%s-%s-%s", s.ID, entity, id, e.CommandID),
				"record", fmt.Sprintf("%s %s was %s", entity, id, ev), entity+"/"+id)
			break
		}
	}
}

// matches says whether a record holds every value where names.
func matches(r data.Record, where map[string]any) bool {
	for field, want := range where {
		var got any
		if raw, ok := r[field]; ok {
			_ = json.Unmarshal(raw, &got)
		}
		w, _ := json.Marshal(want)
		var norm any
		_ = json.Unmarshal(w, &norm)
		if !reflect.DeepEqual(got, norm) {
			return false
		}
	}
	return true
}

// sameContract says whether an event's contract (id@version) is the one a
// wake names, with or without its version.
func sameContract(event, wake string) bool {
	if strings.Contains(wake, "@") {
		return event == wake
	}
	id, _, _ := strings.Cut(event, "@")
	return id == wake
}

func wakeOnConnector(ctx context.Context, d WakeDeps, cache *watchers, tenant uint64, e live.Event, contract string, seq uint64) {
	connection := e.Target.ID
	for _, s := range cache.of(ctx, d, tenant) {
		if e.Time.Before(s.Created) {
			continue
		}
		for _, w := range s.Wakes {
			if w.Kind != "connector" || w.Connection != connection || w.Event != e.Type || !sameContract(contract, w.Contract) {
				continue
			}
			// on a connection its asker may use
			get := d.Connection
			if get == nil {
				get = func(ctx context.Context, tenant uint64, id string) (connections.Connection, bool, error) {
					return connections.Get(ctx, d.Projections, tenant, id)
				}
			}
			c, ok, err := get(ctx, tenant, connection)
			if err != nil || !ok {
				break
			}
			asker := features.ServiceArgs{Ctx: ctx, Principal: features.Principal{Kind: features.PrincipalUser, UserID: s.AskedBy, TenantID: tenant}}
			if connections.CheckAccess(asker, c, "use") != nil {
				break
			}
			payload := string(e.Data)
			if len(payload) > 1500 {
				payload = payload[:1500] + "…"
			}
			sendWake(ctx, d, tenant, s.ID, fmt.Sprintf("asgwake-%s-cx%d", s.ID, seq),
				"connector", fmt.Sprintf("%s on connection %s: %s", e.Type, connection, payload), connection+"/"+e.Type)
			break
		}
	}
}

func sendWake(ctx context.Context, d WakeDeps, tenant uint64, assignment, id, source, what, ref string) {
	raw, _ := json.Marshal(map[string]string{"source": source, "what": what, "ref": ref})
	res := d.Bus.Execute(bus.Request{ServiceArgs: features.ServiceArgs{Ctx: ctx, Principal: features.AppPrincipal(tenant, AppID)},
		ID: id, Type: AppID + ".wake", Target: assignment, Args: raw})
	if res.Common.Code >= 300 {
		log.Debug(ctx, "assignments: wake %s of %s refused: %s", id, assignment, res.Common.Message)
	}
}
