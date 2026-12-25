// Package natsmon watches NATS, which carries every change in Axiom
// (forge 72b-1, documentation/Monitoring.md): its servers, and every
// tenant's streams with who is behind on them, in words people know. One
// process at a time reads the servers every 15 seconds, sends the figures
// to the monitoring store and keeps the whole table in the bucket mon_nats,
// from which the query monitoring.nats answers.
package natsmon

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/metrics"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

var log = logging.In("nats")

var (
	serverMemory   = metrics.Read("axiom_nats_server_memory_bytes", "Memory of each NATS server.", "server")
	serverCPU      = metrics.Read("axiom_nats_server_cpu_percent", "Processor use of each NATS server, 100 being one processor.", "server")
	serverUptime   = metrics.Read("axiom_nats_server_uptime_seconds", "How long each NATS server has run.", "server")
	serverConns    = metrics.Read("axiom_nats_server_connections", "Connections to each NATS server.", "server")
	serverSubs     = metrics.Read("axiom_nats_server_subscriptions", "Subscriptions on each NATS server.", "server")
	serverMessages = metrics.Read("axiom_nats_server_messages_total", "Messages through each NATS server (type: in, out).", "server", "type")
	serverBytes    = metrics.Read("axiom_nats_server_bytes_total", "Bytes through each NATS server (type: in, out).", "server", "type")
	serverSlow     = metrics.Read("axiom_nats_server_slow_consumers_total", "Connections each NATS server cut because they did not keep up.", "server")
	serverStored   = metrics.Read("axiom_nats_server_stored_bytes", "What each NATS server's streams take (type: disk, memory, disk_limit).", "server", "type")
	serverRequests = metrics.Read("axiom_nats_server_requests_total", "Requests to JetStream on each NATS server (outcome: ok, error).", "server", "outcome")

	accountConns    = metrics.Read("axiom_nats_account_connections", "Connections of each NATS account; T<id> is a tenant's.", "account")
	accountSubs     = metrics.Read("axiom_nats_account_subscriptions", "Subscriptions of each NATS account.", "account")
	accountMessages = metrics.Read("axiom_nats_account_messages_total", "Messages of each NATS account (type: in, out).", "account", "type")
	accountBytes    = metrics.Read("axiom_nats_account_bytes_total", "Bytes of each NATS account (type: in, out).", "account", "type")
	accountSlow     = metrics.Read("axiom_nats_account_slow_consumers_total", "Connections of each NATS account cut because they did not keep up.", "account")

	streamMessages = metrics.Read("axiom_nats_stream_messages", "Messages kept in each tenant's streams, by what they hold (type: events, projections, jobs, connectors, activity, files, push, control, state).", "tenant", "type")
	streamBytes    = metrics.Read("axiom_nats_stream_bytes", "Size of each tenant's streams, by what they hold.", "tenant", "type")
	streamIn       = metrics.Read("axiom_nats_stream_in_total", "Messages that came into each tenant's streams, by what they hold, counted from when the reading process took over.", "tenant", "type")

	consumerPending     = metrics.Read("axiom_nats_consumer_pending", "Messages that a consumer has yet to be given (type: projector, follower, queue, trigger, consumer); only while it is behind.", "tenant", "type", "consumer")
	consumerAckPending  = metrics.Read("axiom_nats_consumer_ack_pending", "Messages that a consumer was given and has not finished; only while it is behind.", "tenant", "type", "consumer")
	consumerRedelivered = metrics.Read("axiom_nats_consumer_redelivered", "Messages that a consumer had to be given again and has not finished; only while it is behind.", "tenant", "type", "consumer")
	consumerOldest      = metrics.Read("axiom_nats_consumer_oldest_seconds", "How long the oldest message that a consumer has not finished has waited; only while it is behind.", "tenant", "type", "consumer")
	oldestPending       = metrics.Read("axiom_nats_oldest_pending_seconds", "How long the oldest message that any of a tenant's projectors, followers, queues or triggers has not finished has waited; 0 when all are up to date.", "tenant")
)

// Every is how often the servers are read.
const Every = metrics.Every

const (
	// leaseKey is the work in ctl_leases.
	leaseKey = "nats-figures"
	// slowAfter and manyPending say when a consumer is behind rather than
	// at work: everything waits for a moment.
	slowAfter   = 5 * time.Second
	manyPending = 100
	// marks is how many readings of a stream's end are remembered.
	marks = 240
)

// Deps are what watching needs.
type Deps struct {
	Source Source
	// Control is the control account's JetStream, for the lease and table.
	Control jetstream.JetStream
	// Process names this process.
	Process string
	// Send stores a gzipped batch of figures (nil: the table alone is kept).
	Send func(ctx context.Context, zipped []byte) (int, string, error)
	// System and Services are the connections on which NATS tells of what
	// happens, when there are any.
	System, Services *nats.Conn
}

// Start watches until ctx ends.
func Start(ctx context.Context, d Deps) {
	m := &monitor{d: d, lease: ctl.NewLease(d.Control, leaseKey, d.Process)}
	go m.lease.Run(ctx)
	if d.Send != nil {
		p := &metrics.Pusher{Send: d.Send, Collect: m.collect, Only: true}
		go p.Run(ctx)
	} else {
		go func() {
			t := time.NewTicker(Every)
			defer t.Stop()
			for ctx.Err() == nil {
				m.collect(ctx, &metrics.Batch{})
				select {
				case <-ctx.Done():
				case <-t.C:
				}
			}
		}()
	}
	listen(ctx, d.System, d.Services)
}

// monitor is one process's part.
type monitor struct {
	d     Deps
	lease *ctl.Lease

	mu     sync.Mutex
	state  *state // nil while another process reads
	kv     jetstream.KeyValue
	failed bool
}

// collect reads, when this process is the one that does.
func (m *monitor) collect(ctx context.Context, b *metrics.Batch) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.lease.Held() {
		m.state = nil
		return
	}
	err := m.read(ctx, b)
	switch {
	case err == nil:
		m.failed = false
	case ctx.Err() == nil && !m.failed:
		m.failed = true
		log.Warn(ctx, "NATS's own figures cannot be read: %v", err)
	}
}

func (m *monitor) read(ctx context.Context, b *metrics.Batch) error {
	ctx, stop := context.WithTimeout(ctx, Every)
	defer stop()
	if m.kv == nil {
		kv, err := openTable(ctx, m.d.Control)
		if err != nil {
			return err
		}
		m.kv = kv
	}
	if m.state == nil {
		m.state = newState()
		// what the last reader knew: since when who was behind
		if t, err := readTable(ctx, m.kv); err == nil {
			m.state.resume(t)
		}
	}
	r, err := m.d.Source.Read(ctx)
	if err != nil {
		return err
	}
	r.name()
	at := time.Now().UTC()
	servers, streams := m.state.take(ctx, r, at)
	m.state.figures(b, r, servers, streams)
	if err := writeTable(ctx, m.kv, m.d.Process, at, servers, streams); err != nil {
		m.kv = nil // made again: a memory bucket is gone after a restart
		return err
	}
	return nil
}

// state is what the readings before this one said.
type state struct {
	at      time.Time
	servers map[string]Server
	streams map[string]*track
	in      map[sum]float64
	behind  map[who]bool
}

type sum struct {
	tenant uint64
	kind   string
}

type who struct {
	tenant     uint64
	kind, name string
}

// track is a stream's past.
type track struct {
	last  uint64
	at    time.Time
	marks []mark // when its end was first seen to have moved, the oldest first
	since map[string]time.Time
	full  bool
	seen  bool
}

type mark struct {
	at   time.Time
	last uint64
}

func newState() *state {
	return &state{servers: map[string]Server{}, streams: map[string]*track{}, in: map[sum]float64{}, behind: map[who]bool{}}
}

func (s *state) resume(t *table) {
	s.at = t.at
	for _, v := range t.servers {
		s.servers[v.Name] = v
	}
	for _, v := range t.streams {
		tr := &track{last: v.Last, at: t.at, since: map[string]time.Time{}}
		for _, c := range v.Consumers {
			if c.Since != nil {
				tr.since[c.Name] = *c.Since
			}
			if c.reported() {
				s.behind[who{v.Tenant, c.Kind, c.Name}] = true
			}
		}
		s.streams[v.Account+"/"+v.Name] = tr
	}
}

// reported is whether a consumer's figures are stored: while it is behind,
// and not while it is only at work.
func (c Consumer) reported() bool {
	return c.Behind && (c.OldestSeconds >= slowAfter.Seconds() || c.Pending >= manyPending || c.Redelivered > 0)
}

func perSecond(now, before float64, d time.Duration) float64 {
	if d <= 0 || now < before {
		return 0
	}
	return (now - before) / d.Seconds()
}

func (s *state) take(ctx context.Context, r *Reading, at time.Time) ([]Server, []Stream) {
	servers := make([]Server, 0, len(r.Servers))
	for _, v := range r.Servers {
		x := v.Stats
		o := Server{Name: v.Name, Start: x.Start, Memory: x.Mem, CPU: x.CPU, Connections: x.Connections, Subscriptions: x.NumSubs,
			In: x.Received.Msgs, Out: x.Sent.Msgs, InBytes: x.Received.Bytes, OutBytes: x.Sent.Bytes, SlowConsumers: x.SlowConsumers}
		if js := x.JetStream; js != nil {
			if js.Stats != nil {
				o.Stored, o.Requests, o.Errors = js.Stats.Store, js.Stats.API.Total, js.Stats.API.Errors
			}
			if js.Config != nil {
				o.StoreLimit = js.Config.MaxStore
			}
		}
		if old, ok := s.servers[v.Name]; ok && old.Start.Equal(o.Start) {
			o.InPerSecond, o.OutPerSecond = perSecond(float64(o.In), float64(old.In), at.Sub(s.at)), perSecond(float64(o.Out), float64(old.Out), at.Sub(s.at))
		}
		s.servers[v.Name] = o
		servers = append(servers, o)
	}
	streams := make([]Stream, 0, len(r.Streams))
	for _, v := range r.Streams {
		key := v.Account + "/" + v.Name
		t, known := s.streams[key]
		if !known {
			t = &track{last: v.State.LastSeq, at: at, since: map[string]time.Time{}}
			s.streams[key] = t
		}
		o := t.stream(v, at)
		if known && v.State.LastSeq > t.last {
			o.PerSecond = perSecond(float64(v.State.LastSeq), float64(t.last), at.Sub(t.at))
			s.in[sum{o.Tenant, o.Kind}] += float64(v.State.LastSeq - t.last)
		}
		t.last, t.at, t.seen = v.State.LastSeq, at, true
		if full := v.Config != nil && v.Config.Discard == server.DiscardNew && v.Config.MaxBytes > 0 && float64(o.Bytes) > 0.9*float64(v.Config.MaxBytes); full != t.full {
			t.full = full
			if full {
				log.With("stream", o.Name).With("account", o.Account).Warn(ctx, "the stream %s (%s) is nearly full: %d of %d bytes; then it takes nothing more", o.Name, o.Title, o.Bytes, o.MaxBytes)
			}
		}
		streams = append(streams, o)
	}
	for key, t := range s.streams {
		if !t.seen {
			delete(s.streams, key)
		}
		t.seen = false
	}
	s.at = at
	return servers, streams
}

// stream is what a reading says of one stream.
func (t *track) stream(v StreamReading, at time.Time) Stream {
	about := ""
	o := Stream{Account: v.Account, Name: v.Name, Messages: v.State.Msgs, Bytes: v.State.Bytes, Last: v.State.LastSeq, LastAt: v.State.LastTime, Consumers: []Consumer{}}
	if v.Config != nil {
		about = v.Config.Description
		o.MaxBytes = max(v.Config.MaxBytes, 0)
	}
	if v.Cluster != nil {
		o.Server = v.Cluster.Leader
	}
	o.Tenant, o.Kind, o.Title = Describe(v.Name, about)
	if n := len(t.marks); n == 0 || t.marks[n-1].last != v.State.LastSeq {
		if t.marks = append(t.marks, mark{at, v.State.LastSeq}); n >= marks {
			t.marks = t.marks[1:]
		}
	}
	names := map[string]bool{}
	for _, c := range v.Consumer {
		if c.Config == nil || c.Config.Durable == "" {
			o.Readers++
			continue
		}
		x := Consumer{Name: c.Name, About: c.Config.Description, Pending: c.NumPending, AckPending: c.NumAckPending, Redelivered: c.NumRedelivered}
		x.Kind, x.Title = DescribeConsumer(c.Name)
		names[c.Name] = true
		// One that takes a message at a time is behind on the one it has;
		// one that takes many is only at work on those.
		waiting, next := c.NumPending > 0, c.Delivered.Stream+1
		if c.Config.MaxAckPending == 1 {
			waiting, next = waiting || c.NumAckPending > 0, c.AckFloor.Stream+1
		}
		if x.Behind = waiting; waiting {
			since, ok := t.since[c.Name]
			if !ok {
				since = at
				t.since[c.Name] = at
			}
			// Not older than the message that waits; which the consumer's
			// filter may have made a later one than next, hence both.
			if came := t.came(next, v.State); came.After(since) {
				since = came
			}
			x.Since, x.OldestSeconds = &since, max(at.Sub(since).Seconds(), 0)
			o.Behind = o.Behind || x.reported()
		} else {
			delete(t.since, c.Name)
		}
		o.Consumers = append(o.Consumers, x)
	}
	for n := range t.since {
		if !names[n] {
			delete(t.since, n)
		}
	}
	return o
}

// came is when the message seq came, as well as the readings tell; zero
// when they do not.
func (t *track) came(seq uint64, s server.StreamState) time.Time {
	switch {
	case seq >= s.LastSeq:
		return s.LastTime
	case seq <= s.FirstSeq:
		return s.FirstTime
	}
	for i, m := range t.marks {
		if m.last >= seq {
			if i == 0 {
				return time.Time{}
			}
			return t.marks[i-1].at // at the earliest
		}
	}
	return time.Time{}
}

func tenantLabel(t uint64) string {
	if t == 0 {
		return ""
	}
	return strconv.FormatUint(t, 10)
}

func (s *state) figures(b *metrics.Batch, r *Reading, servers []Server, streams []Stream) {
	for i, v := range servers {
		b.Put(serverMemory, float64(v.Memory), v.Name)
		b.Put(serverCPU, v.CPU, v.Name)
		b.Put(serverUptime, s.at.Sub(v.Start).Seconds(), v.Name)
		b.Put(serverConns, float64(v.Connections), v.Name)
		b.Put(serverSubs, float64(v.Subscriptions), v.Name)
		b.Put(serverMessages, float64(v.In), v.Name, "in")
		b.Put(serverMessages, float64(v.Out), v.Name, "out")
		b.Put(serverBytes, float64(v.InBytes), v.Name, "in")
		b.Put(serverBytes, float64(v.OutBytes), v.Name, "out")
		b.Put(serverSlow, float64(v.SlowConsumers), v.Name)
		b.Put(serverStored, float64(v.Stored), v.Name, "disk")
		if js := r.Servers[i].Stats.JetStream; js != nil && js.Stats != nil {
			b.Put(serverStored, float64(js.Stats.Memory), v.Name, "memory")
		}
		b.Put(serverStored, float64(v.StoreLimit), v.Name, "disk_limit")
		b.Put(serverRequests, float64(v.Requests-min(v.Errors, v.Requests)), v.Name, "ok")
		b.Put(serverRequests, float64(v.Errors), v.Name, "error")
	}
	accounts := map[string]*server.AccountStat{}
	for _, a := range r.Accounts {
		name := a.Name
		if name == "" {
			name = a.Account
		}
		t := accounts[name]
		if t == nil {
			t = &server.AccountStat{}
			accounts[name] = t
		}
		t.Conns += a.Conns
		t.NumSubs += a.NumSubs
		t.Received.Msgs += a.Received.Msgs
		t.Received.Bytes += a.Received.Bytes
		t.Sent.Msgs += a.Sent.Msgs
		t.Sent.Bytes += a.Sent.Bytes
		t.SlowConsumers += a.SlowConsumers
	}
	for name, a := range accounts {
		b.Put(accountConns, float64(a.Conns), name)
		b.Put(accountSubs, float64(a.NumSubs), name)
		b.Put(accountMessages, float64(a.Received.Msgs), name, "in")
		b.Put(accountMessages, float64(a.Sent.Msgs), name, "out")
		b.Put(accountBytes, float64(a.Received.Bytes), name, "in")
		b.Put(accountBytes, float64(a.Sent.Bytes), name, "out")
		b.Put(accountSlow, float64(a.SlowConsumers), name)
	}

	type totals struct{ messages, bytes float64 }
	by, oldest, behind := map[sum]totals{}, map[uint64]float64{}, map[who]bool{}
	for _, v := range streams {
		k := sum{v.Tenant, v.Kind}
		t := by[k]
		t.messages += float64(v.Messages)
		t.bytes += float64(v.Bytes)
		by[k] = t
		oldest[v.Tenant] = max(oldest[v.Tenant], 0)
		for _, c := range v.Consumers {
			if !c.reported() {
				continue
			}
			w := who{v.Tenant, c.Kind, c.Name}
			if behind[w] {
				continue // the same name on two streams: the first
			}
			behind[w] = true
			oldest[v.Tenant] = max(oldest[v.Tenant], c.OldestSeconds)
			s.consumer(b, w, c)
		}
	}
	for w := range s.behind {
		if !behind[w] { // it caught up: one zero, so a graph ends there
			s.consumer(b, w, Consumer{})
		}
	}
	s.behind = behind
	for k, t := range by {
		b.Put(streamMessages, t.messages, tenantLabel(k.tenant), k.kind)
		b.Put(streamBytes, t.bytes, tenantLabel(k.tenant), k.kind)
		b.Put(streamIn, s.in[k], tenantLabel(k.tenant), k.kind)
	}
	for t, age := range oldest {
		b.Put(oldestPending, age, tenantLabel(t))
	}
}

func (s *state) consumer(b *metrics.Batch, w who, c Consumer) {
	t := tenantLabel(w.tenant)
	b.Put(consumerPending, float64(c.Pending), t, w.kind, w.name)
	b.Put(consumerAckPending, float64(c.AckPending), t, w.kind, w.name)
	b.Put(consumerRedelivered, float64(c.Redelivered), t, w.kind, w.name)
	b.Put(consumerOldest, c.OldestSeconds, t, w.kind, w.name)
}
