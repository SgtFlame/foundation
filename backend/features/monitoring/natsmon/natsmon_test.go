package natsmon

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/controlplane/natsauth"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/live/project"
	"github.com/SgtFlame/foundation/backend/features/metrics"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/nats-io/nkeys"
)

func init() { ctl.LeaseTTL = 3 * time.Second }

func must[T any](t *testing.T, v T, err error) T {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("not in time: %s", what)
}

func TestDescribe(t *testing.T) {
	for _, c := range []struct {
		stream, about string
		tenant        uint64
		kind, title   string
	}{
		{"EVT_7_def", "Every change in the area def", 7, KindEvents, "Definitions"},
		{"EVT_7_app_tasks2", "", 7, KindEvents, "App tasks2"},
		{"KV_PRJ_7_records_record", "Records", 7, KindProjections, "Records"},
		{"KV_PRJ_7_records_index", "Kept beside a projection: records.index", 7, KindProjections, "records.index"},
		{"JOBS_7", "", 7, KindJobs, "Jobs"},
		{"CX_7", "", 7, KindConnectors, "Connector events"},
		{"KV_cx_ledger_7", "What outside services accepted, by key (forge 07c)", 7, KindConnectors, "What outside services accepted, by key"},
		{"KV_cx_leases", "Leases on connector event sources: <tenant>.<connection> (forge 07c)", 0, KindConnectors, "Leases on connector event sources"},
		{"ACT_7", "", 7, KindActivity, "Recent activity"},
		{"OBJ_FILES_7", "", 7, KindFiles, "Files"},
		{"KV_presence_7", "Who is in each object", 7, KindState, "Who is in each object"},
		{"CTL", "What daemons were asked and how it went", 0, KindControl, "What daemons were asked and how it went"},
		{"KV_ctl_desired", "", 0, KindControl, "ctl_desired"},
		{"PUSH", "", 0, KindPush, "Pushes to browsers"},
	} {
		tenant, kind, title := Describe(c.stream, c.about)
		if tenant != c.tenant || kind != c.kind || title != c.title {
			t.Errorf("%s: %d %s %q, want %d %s %q", c.stream, tenant, kind, title, c.tenant, c.kind, c.title)
		}
	}
	for name, want := range map[string]string{"prj_records_record": "projector records.record", "fol_assignments_wakes": "follower assignments.wakes",
		"run_default": "queue default", "trg_mail_onMessage": "trigger mail_onMessage", "ctl_actual": "consumer ctl_actual"} {
		if kind, title := DescribeConsumer(name); kind+" "+title != want {
			t.Errorf("%s: %s %s, want %s", name, kind, title, want)
		}
	}
}

// TestEveryoneSaysWhatTheyAre: whoever makes a stream, bucket or lasting
// consumer describes it there, or the people who watch NATS see a code name.
func TestEveryoneSaysWhatTheyAre(t *testing.T) {
	files := token.NewFileSet()
	found := 0
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			typ, ok := lit.Type.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if pkg, ok := typ.X.(*ast.Ident); !ok || pkg.Name != "jetstream" {
				return true
			}
			has := map[string]bool{}
			for _, e := range lit.Elts {
				if kv, ok := e.(*ast.KeyValueExpr); ok {
					if k, ok := kv.Key.(*ast.Ident); ok {
						has[k.Name] = true
					}
				}
			}
			switch typ.Sel.Name {
			case "ConsumerConfig":
				if !has["Durable"] {
					return true
				}
			case "StreamConfig", "KeyValueConfig", "ObjectStoreConfig":
			default:
				return true
			}
			found++
			if !has["Description"] {
				t.Errorf("%s: this %s has no Description: say in a few words what it holds or does", files.Position(lit.Pos()), typ.Sel.Name)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found < 40 {
		t.Fatalf("only %d streams, buckets and consumers were found: this test looks in the wrong place", found)
	}
}

// store is the monitoring store: what was sent, with how often.
type store struct {
	mu    sync.Mutex
	text  strings.Builder
	last  map[string]string
	sends int
}

func (s *store) send(_ context.Context, zipped []byte) (int, string, error) {
	z, err := gzip.NewReader(bytes.NewReader(zipped))
	if err != nil {
		return 0, "", err
	}
	raw, err := io.ReadAll(z)
	if err != nil {
		return 0, "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sends++
	s.text.Write(raw)
	return 204, "", nil
}

// series are a batch's samples by name with labels.
func series(b *metrics.Batch) map[string]float64 {
	out := map[string]float64{}
	for _, l := range strings.Split(strings.TrimSpace(string(b.Text(time.Unix(0, 0)))), "\n") {
		i := strings.LastIndex(l, "}")
		f := strings.Fields(l[i+1:])
		if len(f) < 2 {
			continue
		}
		var v float64
		_, _ = fmt.Sscan(f[len(f)-2], &v)
		out[l[:i+1]] = v
	}
	return out
}

// world is a deployment with three tenants' accounts.
type world struct {
	t        *testing.T
	s        *natsauth.TestServer
	sys      *nats.Conn
	control  jetstream.JetStream
	projects *project.Projections
}

func deployment(t *testing.T) *world {
	s := natsauth.StartTestSecure(t)
	w := &world{t: t, s: s, sys: s.System()}
	for _, id := range []uint64{5, 6, 7} {
		a := must(t, w.tenant(id), nil)
		if err := natsauth.Push(w.sys, a); err != nil {
			t.Fatal(err)
		}
	}
	nc, err := s.Conn(natsauth.Control, "serve-ctl", natsauth.Everything)
	if err != nil {
		t.Fatal(err)
	}
	w.control = must(t, func() jetstream.JetStream { js, _ := jetstream.New(nc); return js }(), nil)
	srv := s.Serve()
	acc := natsd.NewPerTenant(natsd.Options{URL: s.URL}, natsauth.Minter(s.D, nil, "serve"))
	t.Cleanup(acc.Close)
	w.projects = project.New(srv.JS(), extensions.NewRegistry())
	w.projects.SetAccounts(acc)
	t.Cleanup(w.projects.Close)
	return w
}

func (w *world) tenant(id uint64) *natsauth.Account {
	a, err := w.s.D.AddTenant(id, natsauth.Limits{})
	if err != nil {
		w.t.Fatal(err)
	}
	return a
}

func (w *world) publish(tenant uint64, n int) {
	js, err := w.projects.JetStreamFor(context.Background(), tenant)
	if err != nil {
		w.t.Fatal(err)
	}
	raw, _ := json.Marshal(live.Event{Type: "created"})
	for range n {
		if _, err := js.Publish(context.Background(), fmt.Sprintf("evt.%d.rec.crmDeal.x.created", tenant), raw); err != nil {
			w.t.Fatal(err)
		}
	}
}

func find(streams []Stream, tenant uint64, name string) (Stream, bool) {
	for _, s := range streams {
		if s.Tenant == tenant && s.Name == name {
			return s, true
		}
	}
	return Stream{}, false
}

func TestStreamByStream(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	w := deployment(t)
	hold := make(chan struct{})
	for _, id := range []uint64{5, 6, 7} {
		if err := w.projects.Follow(ctx, id, live.AreaRecords, "crm.deals", "Counts deals.", []string{live.StreamSubjects(id, live.AreaRecords)}, func(live.Event) error {
			if id == 6 {
				<-hold
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	w.publish(5, 3)
	w.publish(6, 4)

	st := newState()
	at := time.Now()
	read := func(after time.Duration) ([]Stream, map[string]float64) {
		t.Helper()
		r, err := System{w.sys}.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		at = at.Add(after)
		servers, streams := st.take(ctx, r, at)
		var b metrics.Batch
		st.figures(&b, r, servers, streams)
		if len(servers) != 1 || servers[0].Connections == 0 || servers[0].In == 0 {
			t.Fatalf("servers %+v", servers)
		}
		return streams, series(&b)
	}
	const pending = `axiom_nats_consumer_pending{tenant="6",type="follower",consumer="fol_crm_deals"}`
	const oldest = `axiom_nats_consumer_oldest_seconds{tenant="6",type="follower",consumer="fol_crm_deals"}`

	var streams []Stream
	until(t, "tenant 5's follower is done", func() bool {
		streams, _ = read(0)
		s, _ := find(streams, 5, "EVT_5_rec")
		return len(s.Consumers) == 1 && !s.Consumers[0].Behind
	})
	five, _ := find(streams, 5, "EVT_5_rec")
	if five.Messages != 3 || five.Account != "T5" || five.Title != "Records" || five.Kind != KindEvents || five.Behind ||
		five.Consumers[0].Title != "crm.deals" || five.Consumers[0].About != "Counts deals." || five.Consumers[0].Kind != ConsumerFollower {
		t.Fatalf("tenant 5: %+v", five)
	}
	// the stopped follower of tenant 6 falls behind, and further
	w.publish(6, 2)
	streams, got := read(20 * time.Second)
	six, _ := find(streams, 6, "EVT_6_rec")
	if c := six.Consumers[0]; !six.Behind || c.Pending != 5 || c.AckPending != 1 || c.OldestSeconds < 15 {
		t.Fatalf("tenant 6: %+v", six)
	}
	if got[pending] != 5 || got[oldest] < 15 || got[`axiom_nats_oldest_pending_seconds{tenant="6"}`] < 15 ||
		got[`axiom_nats_oldest_pending_seconds{tenant="5"}`] != 0 || got[`axiom_nats_stream_in_total{tenant="6",type="events"}`] != 2 ||
		got[`axiom_nats_stream_messages{tenant="6",type="events"}`] != 6 {
		t.Fatalf("figures %v", got)
	}
	if six.PerSecond < 0.09 || six.PerSecond > 0.11 {
		t.Fatalf("2 in 20 seconds is %v a second", six.PerSecond)
	}
	before := got[oldest]
	if _, got = read(15 * time.Second); got[oldest] < before+14 {
		t.Fatalf("the wait went from %v to %v", before, got[oldest])
	}
	for k := range got {
		if strings.Contains(k, "consumer_") && !strings.Contains(k, `tenant="6"`) {
			t.Errorf("%s is stored of one that is not behind", k)
		}
	}
	// caught up: one zero, then nothing
	close(hold)
	until(t, "tenant 6's follower is done", func() bool {
		r, err := System{w.sys}.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range r.Streams {
			if s.Name == "EVT_6_rec" {
				return s.Consumer[0].NumPending == 0 && s.Consumer[0].NumAckPending == 0
			}
		}
		return false
	})
	if _, got = read(15 * time.Second); len(got) == 0 {
		t.Fatal("no figures")
	}
	if v, ok := got[pending]; !ok || v != 0 {
		t.Fatalf("caught up: %v %v", v, ok)
	}
	if _, got = read(15 * time.Second); got[`axiom_nats_oldest_pending_seconds{tenant="6"}`] != 0 {
		t.Fatal("still behind")
	}
	if _, ok := got[pending]; ok {
		t.Fatal("a consumer that is not behind is stored again")
	}
	for _, name := range []string{"T5", "T6", "T7"} {
		if _, ok := got[`axiom_nats_account_connections{account="`+name+`"}`]; !ok {
			t.Errorf("no figures of the account %s", name)
		}
	}
}

// TestNotTheSystemAccount: any other user is refused, not taken for a
// server without streams.
// A server without a name reports its id, another at each start: its
// figures keep one name all the same (forge 099-046).
func TestServersKeepTheirNames(t *testing.T) {
	names := func(all ...string) string {
		r := &Reading{}
		for _, n := range all {
			r.Servers = append(r.Servers, ServerReading{Name: n})
		}
		r.name()
		out := []string{}
		for _, s := range r.Servers {
			out = append(out, s.Name)
		}
		return strings.Join(out, " ")
	}
	id := func() string {
		kp, err := nkeys.CreateServer()
		if err != nil {
			t.Fatal(err)
		}
		key, _ := kp.PublicKey()
		return key
	}
	for _, c := range [][2]string{
		{names(id()), "nats"},
		{names(id()), "nats"},
		{names("n1-nats"), "n1-nats"},
		{names(id(), id()), "nats nats-2"},
		{names("nats", id()), "nats-2 nats"},
	} {
		if c[0] != c[1] {
			t.Errorf("servers are called %q, want %q", c[0], c[1])
		}
	}

	// What a real server says of itself, before and after a restart
	for range 2 {
		s, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, NoLog: true, NoSigs: true})
		if err != nil {
			t.Fatal(err)
		}
		s.Start()
		if !s.ReadyForConnections(10 * time.Second) {
			t.Fatal("NATS did not start")
		}
		r, err := Embedded{s}.Read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		was := r.Servers[0].Name
		r.name()
		if was != s.ID() || r.Servers[0].Name != "nats" {
			t.Errorf("the server %s said it is %q and is called %q", s.ID(), was, r.Servers[0].Name)
		}
		s.Shutdown()
	}
}

func TestNotTheSystemAccount(t *testing.T) {
	s := natsauth.StartTestSecure(t)
	nc := must(t, func() *nats.Conn { c, _ := s.Conn(natsauth.App, "somebody", natsauth.Everything); return c }(), nil)
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if _, err := (System{nc}).Read(ctx); err == nil {
		t.Fatal("a user of another account read the servers")
	}
}

// TestOneReads: of two processes one reads; when it stops the other goes
// on, knowing since when who was behind, and nothing kept holds a sign-in.
func TestOneReads(t *testing.T) {
	w := deployment(t)
	hold := make(chan struct{})
	defer close(hold)
	if err := w.projects.Follow(context.Background(), 5, live.AreaRecords, "crm.deals", "Counts deals.", []string{live.StreamSubjects(5, live.AreaRecords)}, func(live.Event) error { <-hold; return nil }); err != nil {
		t.Fatal(err)
	}
	w.publish(5, 2)
	var all sync.WaitGroup
	defer all.Wait()
	begin := func(name string) (*monitor, context.CancelFunc, *store) {
		ctx, stop := context.WithCancel(context.Background())
		st := &store{}
		m := &monitor{d: Deps{Source: System{w.sys}, Control: w.control, Process: name}, lease: ctl.NewLease(w.control, leaseKey, name)}
		all.Add(2)
		go func() { defer all.Done(); m.lease.Run(ctx) }()
		p := &metrics.Pusher{Send: st.send, Collect: m.collect, Only: true, Every: 100 * time.Millisecond}
		go func() { defer all.Done(); p.Run(ctx) }()
		return m, stop, st
	}
	table := func() *table {
		kv, err := w.control.KeyValue(context.Background(), Bucket)
		if err != nil {
			return nil
		}
		tb, _ := readTable(context.Background(), kv)
		return tb
	}
	_, stopA, a := begin("a")
	defer stopA()
	until(t, "a reads", func() bool { tb := table(); return tb != nil && tb.collector == "a" && len(tb.streams) > 0 })
	_, stopB, b := begin("b")
	defer stopB()
	time.Sleep(ctl.LeaseTTL / 2)
	if tb := table(); tb.collector != "a" || b.sends != 0 {
		t.Fatalf("%s reads, and b sent %d", tb.collector, b.sends)
	}
	s, _ := find(table().streams, 5, "EVT_5_rec")
	since := *s.Consumers[0].Since
	stopA()
	until(t, "b goes on", func() bool { return table().collector == "b" })
	s, _ = find(table().streams, 5, "EVT_5_rec")
	if d := s.Consumers[0].Since.Sub(since); d < -time.Second || d > time.Second {
		t.Fatalf("b thinks it waits since %v later", d)
	}
	until(t, "b sends", func() bool { b.mu.Lock(); defer b.mu.Unlock(); return b.sends > 0 })

	kv := must(t, func() jetstream.KeyValue { k, _ := w.control.KeyValue(context.Background(), Bucket); return k }(), nil)
	keys, _ := kv.Keys(context.Background())
	kept := ""
	for _, k := range keys {
		if e, err := kv.Get(context.Background(), k); err == nil {
			kept += string(e.Value())
		}
	}
	a.mu.Lock()
	b.mu.Lock()
	kept += a.text.String() + b.text.String()
	a.mu.Unlock()
	b.mu.Unlock()
	if !strings.Contains(kept, "fol_crm_deals") {
		t.Fatal("nothing was kept")
	}
	for _, secret := range []string{"eyJ", `"jwt"`, "nkey"} {
		if strings.Contains(kept, secret) {
			t.Errorf("what is kept holds %s", secret)
		}
	}
}

// TestManyTenants: fifty tenants at rest stay under the plan's 2,000
// series, whatever their number of streams.
func TestManyTenants(t *testing.T) {
	now := time.Now()
	r := &Reading{Servers: []ServerReading{{"n1", server.ServerStats{Start: now, JetStream: &server.JetStreamVarz{Stats: &server.JetStreamStats{}, Config: &server.JetStreamConfig{}}}}}}
	for id := range 50 {
		account := fmt.Sprintf("T%d", id+10)
		r.Accounts = append(r.Accounts, &server.AccountStat{Name: account, Conns: 1})
		add := func(name string, consumers ...string) {
			d := server.StreamDetail{Name: name, Config: &server.StreamConfig{Name: name}, State: server.StreamState{Msgs: 9, LastSeq: 9, LastTime: now}}
			for _, c := range consumers {
				d.Consumer = append(d.Consumer, &server.ConsumerInfo{Name: c, Config: &server.ConsumerConfig{Durable: c, MaxAckPending: 1}, AckFloor: server.SequenceInfo{Stream: 9}})
			}
			r.Streams = append(r.Streams, StreamReading{account, d})
		}
		add(fmt.Sprintf("EVT_%d_def", id+10), "prj_a", "prj_b", "fol_c", "fol_d")
		add(fmt.Sprintf("EVT_%d_rec", id+10), "prj_e", "trg_f")
		add(fmt.Sprintf("JOBS_%d", id+10), "run_default")
		add(fmt.Sprintf("CX_%d", id+10), "trg_g")
		add(fmt.Sprintf("ACT_%d", id+10))
		add(fmt.Sprintf("KV_presence_%d", id+10))
		for p := range 60 {
			add(fmt.Sprintf("KV_PRJ_%d_p%d", id+10, p))
		}
	}
	s := newState()
	servers, streams := s.take(context.Background(), r, now)
	var b metrics.Batch
	s.figures(&b, r, servers, streams)
	if n := len(series(&b)); n != b.Len() || n > 2000 || n < 1000 {
		t.Fatalf("%d series in %d samples", n, b.Len())
	}
	names := map[uint64]string{12: "Acme"}
	got := choose(&table{at: now, streams: streams}, Params{Search: "acme definitions"}, names)
	if got.Count != 1 || got.Streams[0].Name != "EVT_12_def" || got.Streams[0].TenantName != "Acme" {
		t.Fatalf("%+v", got)
	}
	if got = choose(&table{at: now, streams: streams}, Params{Kind: KindProjections}, names); got.Count != 3000 || len(got.Streams) != 200 || len(got.Totals) != 1 || got.Totals[0].Messages != 27000 {
		t.Fatalf("%d of %d, %+v", len(got.Streams), got.Count, got.Totals)
	}
}
