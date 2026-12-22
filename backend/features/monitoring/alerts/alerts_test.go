package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/live/project"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/monitoring/figures"
	"github.com/SgtFlame/foundation/backend/features/notifications"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/records/entities"
)

// store is a stand-in for the stores: a figure for each machine at a time.
type store struct {
	*httptest.Server
	mu     sync.Mutex
	figure map[string]func(at int64) (float64, bool)
	fails  bool
	refuse string
}

func newStore(t *testing.T) *store {
	s := &store{figure: map[string]func(int64) (float64, bool){}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.fails {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if s.refuse != "" {
			w.WriteHeader(422)
			_, _ = fmt.Fprintf(w, `{"status":"error","error":%q}`, s.refuse)
			return
		}
		n := func(k string) int64 {
			v, _ := strconv.ParseInt(strings.TrimSuffix(r.FormValue(k), "s"), 10, 64)
			return v
		}
		out := []any{}
		for machine, f := range s.figure {
			values := [][2]any{}
			for at := n("start"); at <= n("end"); at += n("step") {
				if v, ok := f(at); ok {
					values = append(values, [2]any{at, strconv.FormatFloat(v, 'f', -1, 64)})
				}
			}
			out = append(out, map[string]any{"metric": map[string]string{"machine": machine}, "values": values})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"result": out}})
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *store) set(machine string, f func(int64) (float64, bool)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.figure[machine] = f
}

func from(at time.Time, v float64) func(int64) (float64, bool) {
	return func(t int64) (float64, bool) {
		if t >= at.Unix() {
			return v, true
		}
		return 0, true
	}
}

type fixture struct {
	t     *testing.T
	d     data.Deps
	store *store
	e     *Engine
	mu    sync.Mutex
	mails map[string]Message // by id and address, as a mail server keeps them once
	bad   map[string]bool
	at    time.Time
}

// setup has the infrastructure app's alert types in the root tenant, one
// rule over the stand-in's figures, and a main and a backup contact.
func setup(t *testing.T) *fixture {
	reg := extensions.NewRegistry()
	var ed entities.Deps
	var d data.Deps
	entities.Contribute(reg, func() entities.Deps { return ed })
	data.Contribute(reg, func() data.Deps { return d })
	notifications.ContributeAccess(reg)
	notifications.Contribute(reg, func() notifications.Deps { return d })
	p := project.New(natsd.StartTest(t).JS(), reg)
	t.Cleanup(p.Close)
	b := bus.New(p)
	d = data.Deps{Projections: p, Bus: b}
	ed = entities.Deps{Projections: p, OnPublish: func(args features.ServiceArgs) error { return data.Follow(args, d) }}
	ctx := context.Background()
	for _, name := range []string{EntityRule, EntityAlert, EntityQuiet, EntityContact} {
		raw, err := os.ReadFile("../../controlplane/infra/entities/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		res := b.Execute(bus.Request{ServiceArgs: rootArgs(ctx), ID: "import-" + name, Type: "entity.import", Target: name, Args: json.RawMessage(`{"entity":` + string(raw) + `}`)})
		if res.Common.Code < 300 {
			res = b.Execute(bus.Request{ServiceArgs: rootArgs(ctx), ID: "publish-" + name, Type: "entity.publish", Target: name, Args: json.RawMessage(`{"rev":1}`)})
		}
		if res.Common.Code >= 300 {
			t.Fatalf("%s: %s", name, reason(res))
		}
	}
	for _, name := range []string{EntityRule, EntityAlert, EntityQuiet, EntityContact} {
		for tries := 0; ; tries++ { // until the published type can be read
			if _, err := data.Find(rootArgs(ctx), d, data.Query{Entity: name}); err == nil {
				break
			} else if tries == 100 {
				t.Fatal(name, err)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	f := &fixture{t: t, d: d, store: newStore(t), mails: map[string]Message{}, bad: map[string]bool{}, at: time.Now().Truncate(time.Minute)}
	f.e = f.engine()
	f.put(EntityRule, "hot", map[string]any{"title": "A machine is hot", "enabled": true, "kind": "metric", "expr": "heat", "when": "above", "limit": 80, "unit": "count", "holdSeconds": 120, "closeSeconds": 300, "severity": "urgent", "advice": "Open a window."})
	f.put(EntityContact, "a", map[string]any{"name": "Ana", "email": "ana@example.com", "order": "main", "alerts": "urgent", "enabled": true})
	f.put(EntityContact, "b", map[string]any{"name": "Bo", "email": "bo@example.com", "order": "backup", "alerts": "urgent", "after": 15, "enabled": true})
	return f
}

func (f *fixture) engine() *Engine {
	return &Engine{Deps: Deps{
		Records: f.d, Figures: figures.NewStore(logging.Target{URL: f.store.URL}), Address: "https://axiom.example.com",
		Names:      func(context.Context) figures.Names { return figures.Names{Machines: map[string]string{"m1": "Main"}} },
		Recipients: func(context.Context) []string { return []string{"7"} },
		Mail: func(_ context.Context, m Message) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.bad[m.To] {
				return errors.New("refused")
			}
			f.mails[m.ID+" "+m.To] = m
			return nil
		},
	}}
}

func (f *fixture) put(entity, id string, values map[string]any) {
	f.t.Helper()
	if err := create(context.Background(), f.d, entity, id, "put-"+id, values); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) change(entity, id string, set map[string]any) {
	f.t.Helper()
	if err := update(context.Background(), f.d, entity, id, strconv.FormatUint(features.NewTSID(), 10), set); err != nil {
		f.t.Fatal(err)
	}
}

// run looks every 30 seconds for a while.
func (f *fixture) run(d time.Duration, engines ...*Engine) {
	f.t.Helper()
	if len(engines) == 0 {
		engines = []*Engine{f.e}
	}
	for end := f.at.Add(d); f.at.Before(end); {
		f.at = f.at.Add(Every)
		var wg sync.WaitGroup
		for _, e := range engines {
			wg.Go(func() {
				if err := e.Look(context.Background(), f.at); err != nil {
					f.t.Error(err)
				}
			})
		}
		wg.Wait()
	}
}

func (f *fixture) alerts() []alert {
	f.t.Helper()
	if err := f.d.Projections.Settle(context.Background(), features.RootTenantID, "records.record"); err != nil {
		f.t.Fatal(err)
	}
	all, err := read[alert](context.Background(), f.d, data.Query{Entity: EntityAlert, Sort: []data.Sort{{Field: "openedAt"}}})
	if err != nil {
		f.t.Fatal(err)
	}
	return all
}

// to are the subjects mailed to an address, in order.
func (f *fixture) to(address string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for _, m := range f.mails {
		if m.To == address {
			out = append(out, m.Subject)
		}
	}
	slices.Sort(out)
	return out
}

func (f *fixture) notified() []string {
	f.t.Helper()
	res, err := data.Find(rootArgs(context.Background()), f.d, data.Query{Entity: "notification"})
	if err != nil {
		f.t.Fatal(err)
	}
	out := []string{}
	for _, r := range res.Records {
		var s string
		_ = json.Unmarshal(r["title"], &s)
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

func equal(t *testing.T, want, got any, said string) {
	t.Helper()
	if fmt.Sprint(want) != fmt.Sprint(got) {
		t.Fatalf("%s: got %v, want %v", said, got, want)
	}
}

func TestAnAlertOpensTellsAndCloses(t *testing.T) {
	f := setup(t)
	hot := f.at.Add(time.Minute)
	f.store.set("m1", from(hot, 91))
	f.store.set("m2", from(hot, 10))
	f.run(2 * time.Minute)
	equal(t, 0, len(f.alerts()), "before it lasted two minutes")
	f.run(2 * time.Minute)
	all := f.alerts()
	equal(t, 1, len(all), "alerts")
	a := all[0]
	equal(t, "open Main urgent 91", a.State+" "+a.Subject+" "+a.Severity+" "+a.ValueText, "the alert")
	equal(t, hot.UTC(), a.Since.UTC(), "since")
	equal(t, []string{"Axiom: Urgent: A machine is hot: Main"}, f.to("ana@example.com"), "the main contact")
	equal(t, 0, len(f.to("bo@example.com")), "the backup, before their time")
	equal(t, []string{"Urgent: A machine is hot: Main"}, f.notified(), "notifications")
	for _, m := range f.mails {
		for _, want := range []string{"Open a window.", "https://axiom.example.com/workbench?app=monitoringapp&route=/alert/" + a.ID, "It was 91"} {
			if !strings.Contains(m.Body, want) {
				t.Fatalf("the mail lacks %q:\n%s", want, m.Body)
			}
		}
	}
	// It wavers: still the one alert
	cool := f.at
	f.store.set("m1", func(at int64) (float64, bool) {
		if at < hot.Unix() || at > cool.Unix() && (at-cool.Unix())%240 >= 120 {
			return 0, true
		}
		return 90, true
	})
	f.run(8 * time.Minute)
	equal(t, 1, len(f.alerts()), "alerts while it wavers")
	equal(t, "open", f.alerts()[0].State, "while it wavers")
	well := f.at
	f.store.set("m1", func(at int64) (float64, bool) { return map[bool]float64{true: 90}[at < well.Unix()], true })
	f.run(6 * time.Minute)
	equal(t, "closed well", f.alerts()[0].State+" "+f.alerts()[0].Ending, "once all was well for five minutes")
	equal(t, []string{"Axiom: Over: A machine is hot: Main", "Axiom: Urgent: A machine is hot: Main"}, f.to("ana@example.com"), "the main contact, at the end")
	equal(t, 0, len(f.to("bo@example.com")), "the backup, never told")
	f.run(10 * time.Minute)
	equal(t, 1, len(f.alerts()), "nothing opens after")
	// And once more, as another alert
	f.store.set("m1", from(f.at, 85))
	f.run(4 * time.Minute)
	equal(t, 2, f.alerts()[1].Number, "the second time")
}

func TestShortOrMissingOpensNothing(t *testing.T) {
	f := setup(t)
	start := f.at.Unix()
	f.store.set("m1", func(at int64) (float64, bool) { return 95, at%180 < 90 }) // 90 seconds of every three minutes
	f.store.set("m2", func(at int64) (float64, bool) { return map[bool]float64{true: 95}[(at-start+24000)%240 < 90], true })
	f.run(15 * time.Minute)
	equal(t, 0, len(f.alerts()), "alerts")
}

func TestTwoProcessesAreOneVoice(t *testing.T) {
	f := setup(t)
	other := f.engine()
	f.store.set("m1", from(f.at, 91))
	f.run(4*time.Minute, f.e, other)
	equal(t, 1, len(f.alerts()), "alerts")
	equal(t, 1, len(f.to("ana@example.com")), "mails")
	equal(t, 1, len(f.notified()), "notifications")
	// Neither looks for five minutes; it closes in that time
	well := f.at.Add(30 * time.Second)
	f.store.set("m1", func(at int64) (float64, bool) { return map[bool]float64{true: 91}[at < well.Unix()], true })
	f.at = f.at.Add(6 * time.Minute)
	f.run(30*time.Second, other)
	equal(t, "closed", f.alerts()[0].State, "after a pause in looking")
	equal(t, 2, len(f.to("ana@example.com")), "mails after")
}

func TestTheBackupAndReminders(t *testing.T) {
	f := setup(t)
	f.store.set("m1", from(f.at, 91))
	f.run(3 * time.Minute)
	f.run(13 * time.Minute)
	equal(t, 0, len(f.to("bo@example.com")), "the backup, before 15 minutes")
	f.run(2 * time.Minute)
	equal(t, []string{"Axiom: Still open: A machine is hot: Main"}, f.to("bo@example.com"), "the backup")
	equal(t, 1, len(f.to("ana@example.com")), "the main contact meanwhile")
	f.run(3 * time.Hour)
	equal(t, 3, len(f.to("ana@example.com")), "the main contact: told, and reminded twice")
	equal(t, 3, len(f.to("bo@example.com")), "the backup: their turn, and reminded twice")
}

func TestSeenKeepsItQuiet(t *testing.T) {
	f := setup(t)
	f.store.set("m1", from(f.at, 91))
	f.run(3 * time.Minute)
	f.change(EntityAlert, f.alerts()[0].ID, map[string]any{"state": "seen"})
	f.run(2 * time.Hour)
	equal(t, 0, len(f.to("bo@example.com")), "the backup")
	equal(t, 1, len(f.to("ana@example.com")), "the main contact")
}

func TestTheBackupAtOnceWhenTheMainIsRefused(t *testing.T) {
	f := setup(t)
	f.bad["ana@example.com"] = true
	f.store.set("m1", from(f.at, 91))
	f.run(3 * time.Minute)
	equal(t, 1, len(f.to("bo@example.com")), "the backup")
	f.run(25 * time.Minute)
	equal(t, 1, len(f.to("bo@example.com")), "the backup, once")
	if a := f.alerts()[0]; !strings.Contains(a.MailProblem, "Ana") {
		t.Fatalf("nothing says that the mail to Ana failed: %q", a.MailProblem)
	}
}

func TestNoMailIsTriedAgain(t *testing.T) {
	f := setup(t)
	f.bad["ana@example.com"], f.bad["bo@example.com"] = true, true
	f.store.set("m1", from(f.at, 91))
	f.run(4 * time.Minute)
	f.mu.Lock()
	clear(f.bad)
	f.mu.Unlock()
	f.run(time.Minute)
	equal(t, 1, len(f.to("ana@example.com")), "the main contact, once mail works")
	equal(t, "", f.alerts()[0].MailProblem, "the problem is over")
	equal(t, 1, len(f.notified()), "notifications, however often mail was tried")
}

func TestQuietTimes(t *testing.T) {
	f := setup(t)
	f.put(EntityQuiet, "q", map[string]any{"reason": "Moving it", "machine": "m1", "until": f.at.Add(10 * time.Minute).UTC()})
	f.store.set("m1", from(f.at, 91))
	f.store.set("m2", from(f.at, 91))
	f.run(5 * time.Minute)
	equal(t, 2, len(f.alerts()), "alerts open in a quiet time")
	equal(t, []string{"Axiom: Urgent: A machine is hot: m2"}, f.to("ana@example.com"), "about the other one")
	for _, a := range f.alerts() {
		if a.Labels["machine"] == "m1" {
			equal(t, "Moving it", a.HeldBack, "why nobody was told")
		}
	}
	f.run(6 * time.Minute)
	equal(t, 2, len(f.to("ana@example.com")), "told when the quiet time ended")
	// A planned pause covers everything
	pause := "A planned pause"
	f.e.Deps.Pause = func(context.Context, time.Time) string { return pause }
	f.store.set("m3", from(f.at, 91))
	f.run(4 * time.Minute)
	equal(t, 2, len(f.to("ana@example.com")), "in the pause")
	pause = ""
	f.run(30 * time.Second)
	equal(t, 3, len(f.to("ana@example.com")), "after the pause")
}

func TestRaisedToUrgent(t *testing.T) {
	f := setup(t)
	f.change(EntityRule, "hot", map[string]any{"severity": "soon", "urgentLimit": 93})
	f.store.set("m1", from(f.at, 91))
	f.run(4 * time.Minute)
	equal(t, 0, len(f.to("ana@example.com")), "a mail for what can wait")
	equal(t, []string{"A machine is hot: Main"}, f.notified(), "notifications")
	f.store.set("m1", from(f.at.Add(-10*time.Minute), 95))
	f.run(time.Minute)
	equal(t, 1, len(f.to("ana@example.com")), "a mail once it is urgent")
	equal(t, "urgent", f.alerts()[0].Severity, "severity")
}

func TestTheWatchingItself(t *testing.T) {
	f := setup(t)
	f.put(EntityRule, "builtin_unread", map[string]any{"title": "The watching itself does not work", "enabled": true, "kind": "own", "severity": "urgent", "builtin": "unread"})
	f.store.mu.Lock()
	f.store.fails = true
	f.store.mu.Unlock()
	f.run(time.Minute)
	equal(t, 0, len(f.alerts()), "after two failures")
	f.run(30 * time.Second)
	equal(t, "The store of figures", f.alerts()[0].Subject, "after three")
	f.store.mu.Lock()
	f.store.fails = false
	f.store.mu.Unlock()
	f.run(30 * time.Second)
	equal(t, "closed", f.alerts()[0].State, "once it answers")
	f.store.mu.Lock()
	f.store.refuse = "cannot parse"
	f.store.mu.Unlock()
	f.run(90 * time.Second)
	equal(t, "A machine is hot", f.alerts()[1].Subject, "a rule that cannot be read")
	r, err := read[Rule](context.Background(), f.d, data.Query{Entity: EntityRule, Where: map[string]json.RawMessage{"title": json.RawMessage(`"A machine is hot"`)}})
	if err != nil || r[0].Problem == "" {
		t.Fatalf("the rule does not say why: %+v %v", r, err)
	}
}

func TestARuleTurnedOff(t *testing.T) {
	f := setup(t)
	f.store.set("m1", from(f.at, 91))
	f.run(4 * time.Minute)
	f.change(EntityRule, "hot", map[string]any{"enabled": false})
	f.run(time.Minute)
	equal(t, "closed off", f.alerts()[0].State+" "+f.alerts()[0].Ending, "the alert")
	equal(t, 1, len(f.to("ana@example.com")), "no mail about it")
	f.at = f.at.Add(91 * 24 * time.Hour)
	f.run(30 * time.Second)
	equal(t, 0, len(f.alerts()), "alerts after 90 days")
}

func TestSeed(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	rules, err := Builtins()
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Seed(ctx, f.d, rules); err != nil {
			t.Fatal(err)
		}
	}
	get := func(name string) (r struct {
		Rule
		Changed bool `json:"builtinChanged"`
	}) {
		if err := f.d.Projections.Settle(ctx, features.RootTenantID, "records.record"); err != nil {
			t.Fatal(err)
		}
		rec, _, err := data.Get(rootArgs(ctx), f.d, EntityRule, BuiltinRecord(name))
		if err != nil || rec == nil {
			t.Fatal(name, err)
		}
		raw, _ := json.Marshal(rec)
		_ = json.Unmarshal(raw, &r)
		return r
	}
	equal(t, 0.85, get("disk").Limit, "as shipped")
	f.change(EntityRule, BuiltinRecord("disk"), map[string]any{"limit": 0.7})
	f.change(EntityRule, BuiltinRecord("memory"), map[string]any{"enabled": false})
	next := []Builtin{}
	for _, r := range rules {
		v := map[string]any{}
		for k, x := range r.Values {
			v[k] = x
		}
		if r.Name == "disk" || r.Name == "memory" {
			v["limit"] = 0.8
		}
		next = append(next, Builtin{r.Name, v})
	}
	if err := Seed(ctx, f.d, next); err != nil {
		t.Fatal(err)
	}
	d, m := get("disk"), get("memory")
	equal(t, "0.7 true", fmt.Sprint(d.Limit, d.Changed), "one somebody changed keeps theirs")
	equal(t, "0.8 false false", fmt.Sprint(m.Limit, m.Changed, m.Enabled), "one turned off follows the release, and stays off")
	equal(t, 0.7, Limits(ctx, f.d)["disk"], "the pages' limit")
}

func TestPreview(t *testing.T) {
	st := newStore(t)
	now := time.Now().Truncate(time.Hour)
	at := now.Add(-5 * time.Hour).Unix()
	st.set("m1", func(t int64) (float64, bool) {
		in := t-at >= 0 && t-at < 1800 || t-at >= 7200 && t-at < 7260 || t > now.Unix()-900
		return map[bool]float64{true: 95, false: 10}[in], true
	})
	d := Deps{Figures: figures.NewStore(logging.Target{URL: st.URL}), Names: func(context.Context) figures.Names { return figures.Names{Machines: map[string]string{"m1": "Main"}} }}
	p := d.preview(context.Background(), previewParams{Expr: "heat", Limit: 80, Hold: 300, Close: 300}, now)
	equal(t, "It would have opened 2 times", p.Text, "how often")
	if p.Would[0].Subject != "Main" || p.Would[0].To == nil || p.Would[1].To != nil || p.Would[0].Worst != "95" {
		t.Fatalf("%+v", p.Would)
	}
	st.refuse = "nonsense"
	if p := d.preview(context.Background(), previewParams{Expr: "heat("}, now); p.Problem == nil {
		t.Fatalf("%+v", p)
	}
}
