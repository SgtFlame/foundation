package figures

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/monitoring/figures/figurestest"
)

type check struct{}

var must check

func (check) True(t *testing.T, ok bool, said ...any) {
	t.Helper()
	if !ok {
		t.Fatal(append([]any{"not so"}, said...)...)
	}
}

func (check) Equal(t *testing.T, want, got any, said ...any) {
	t.Helper()
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("want %v, got %v %v", want, got, said)
	}
}

func (check) NoError(t *testing.T, err error, said ...any) {
	t.Helper()
	if err != nil {
		t.Fatal(append([]any{err}, said...)...)
	}
}

// answer gives series for an expression between two times, nil for none.
type answer func(expr string, from, to, step int64) []Series

// fakeStore speaks as much of the store's API as is read here.
func fakeStore(t *testing.T, a answer) (*Store, *httptest.Server) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		num := func(k string) int64 {
			n, _ := strconv.ParseInt(strings.TrimSuffix(r.Form.Get(k), "s"), 10, 64)
			return n
		}
		from, to, step := num("start"), num("end"), num("step")
		if r.URL.Path == "/api/v1/query" {
			from, to, step = num("time"), num("time"), 1
		}
		var result []map[string]any
		for _, one := range a(r.Form.Get("query"), from, to, step) {
			var values [][2]any
			for _, p := range one.Points {
				values = append(values, [2]any{p[0], strconv.FormatFloat(p[1], 'g', -1, 64)})
			}
			result = append(result, map[string]any{"metric": one.Labels, "values": values})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"result": result}})
	}))
	t.Cleanup(s.Close)
	return NewStore(logging.Target{URL: s.URL}), s
}

func line(from, to, step int64, labels map[string]string, v func(at int64) (float64, bool)) Series {
	s := Series{Labels: labels}
	for at := from; at <= to; at += step {
		if x, ok := v(at); ok {
			s.Points = append(s.Points, Point{float64(at), x})
		}
	}
	return s
}

func always(v float64) func(int64) (float64, bool) {
	return func(int64) (float64, bool) { return v, true }
}

func find(h Health, id string) *Service {
	for i := range h.Services {
		if h.Services[i].ID == id {
			return &h.Services[i]
		}
	}
	return nil
}

func TestWindows(t *testing.T) {
	now := time.Unix(1766430007, 0)
	w, ok := WindowOf("", now)
	must.True(t, ok)
	must.Equal(t, 240, int(w.To.Sub(w.From)/w.Step))
	must.True(t, w.Live)
	must.Equal(t, int64(0), w.To.Unix()%15)
	w, ok = WindowOf("1766400000-1766403600", now)
	must.True(t, ok)
	must.True(t, !(w.Live))
	must.True(t, int(w.To.Sub(w.From)/w.Step) < MaxPoints)
	for _, no := range []string{"2h", "5-4", "1766400000-1766400001", "1766400000-1996400001", "1h;drop"} {
		_, ok = WindowOf(no, now)
		must.True(t, !ok, no)
	}
}

func TestFillMatchesAsItIs(t *testing.T) {
	w := Window{From: time.Unix(0, 0), To: time.Unix(3600, 0), Step: 15 * time.Second}
	must.Equal(t, `rate(x{machine=~"a\\.b\"\\|c",tenant=~".*"}[60s]) / 3600s`,
		Fill(`rate(x{machine=~"$machine",tenant=~"$tenant"}[$every]) / $range`, w, map[string]string{"machine": `a.b"|c`, "tenant": "-"}))
}

func TestSay(t *testing.T) {
	for _, c := range []struct {
		v    float64
		unit string
		want string
	}{{1234, Count, "1,234"}, {12900, Count, "12.9K"}, {0.03, Count, "<0.1"}, {0, Count, "0"}, {2.44, Rate, "2.4/s"}, {0.32, Seconds, "320 ms"}, {1.24, Seconds, "1.2 s"},
		{3 * 3600, Seconds, "3 hours"}, {1.5 * (1 << 30), Bytes, "1.5 GB"}, {0.0123, Share, "1.2%"}, {0.87, Share, "87%"}, {1234.5, Dollars, "$1,234.50"}, {0.001, Dollars, "<$0.01"}} {
		must.Equal(t, c.want, Say(c.v, c.unit))
	}
	must.Equal(t, "40 days", Lasted(40*24*time.Hour))
	must.Equal(t, "1 minute", Lasted(70*time.Second))
}

func TestEveryoneSharesOneReading(t *testing.T) {
	s, _ := fakeStore(t, func(_ string, from, to, step int64) []Series {
		time.Sleep(50 * time.Millisecond)
		return []Series{line(from, to, step, nil, always(1))}
	})
	var wg sync.WaitGroup
	now := time.Unix(1766430000, 0)
	for range 20 {
		wg.Go(func() {
			got, err := s.Range(t.Context(), "up", now.Add(-time.Hour), now, time.Minute)
			must.NoError(t, err)
			must.Equal(t, 61, len(got[0].Points))
		})
	}
	wg.Wait()
	must.Equal(t, 1, s.Reads)
	// One who leaves takes nothing from the others
	gone, leave := context.WithCancel(t.Context())
	leave()
	_, err := s.Range(gone, "down", now.Add(-time.Hour), now, time.Minute)
	must.True(t, errors.Is(err, context.Canceled), err)
	got, err := s.Range(t.Context(), "down", now.Add(-time.Hour), now, time.Minute)
	must.NoError(t, err)
	must.Equal(t, 1, len(got))
	must.Equal(t, 2, s.Reads)
	_, err = s.Range(t.Context(), "x", now.Add(-time.Hour), now, time.Second)
	must.True(t, err != nil && strings.Contains(err.Error(), "1000 points"), err)
}

func TestARefusedExpressionSaysWhere(t *testing.T) {
	_, err := parse(400, []byte(`{"status":"error","error":"error when executing query=\"sum(up)) by (x)\" on the time range (start=1, end=2, step=3): unparsed data left: \") by (x)\""}`), "sum(up)) by (x)")
	var p *Problem
	must.True(t, errors.As(err, &p), err)
	must.Equal(t, 7, *p.Position)
	must.Equal(t, `cannot read the expression: unparsed data left: ") by (x)"`, p.Message)
}

// healthy answers as a server and its NATS that are well.
func healthy(expr string, from, to, step int64) []Series {
	switch {
	case strings.HasPrefix(expr, `max(last_over_time(axiom_process_start_seconds[1m]))`):
		return []Series{line(from, to, step, map[string]string{"instance": "serve-1"}, always(1.7e9)), line(from, to, step, map[string]string{"instance": "serve-2"}, always(1.7e9))}
	case strings.HasPrefix(expr, `max(last_over_time(axiom_nats_server_uptime_seconds[1m]))`):
		return []Series{line(from, to, step, map[string]string{"server": "nats-1"}, always(1000))}
	case expr == `sum(rate(axiom_nats_server_messages_total[1m]))`:
		return []Series{line(from, to, step, nil, always(1234.5))}
	}
	return nil
}

func TestHealth(t *testing.T) {
	now := time.Unix(1766430000, 0)
	at := func(a answer) Health {
		s, _ := fakeStore(t, func(expr string, from, to, step int64) []Series {
			if got := a(expr, from, to, step); got != nil {
				return got
			}
			return healthy(expr, from, to, step)
		})
		return Deps{Store: s}.health(t.Context(), now)
	}
	h := at(func(string, int64, int64, int64) []Series { return nil })
	must.Equal(t, Fine, h.State)
	must.Equal(t, "Everything is fine", h.Title)
	must.Equal(t, 3, len(h.Services), "what was never heard from is left out")
	must.Equal(t, "1,234 messages/s", find(h, "nats").RateText)
	must.Equal(t, "nats", h.Bus.ID)
	must.Equal(t, 1, len(h.Nodes))

	// Behind for the last ten minutes
	h = at(func(expr string, from, to, step int64) []Series {
		if strings.HasPrefix(expr, `max(last_over_time(axiom_nats_oldest_pending_seconds`) {
			return []Series{line(from, to, step, nil, func(at int64) (float64, bool) {
				if at > now.Unix()-600 {
					return 660, true
				}
				return 1, true
			})}
		}
		return nil
	})
	must.Equal(t, Slow, h.State)
	must.Equal(t, "Background work: attention", h.Title)
	must.Equal(t, "The oldest unhandled event has waited 11 minutes", h.Problems[0].Why)
	must.Equal(t, "for 10 minutes", h.Problems[0].Lasted)
	must.Equal(t, now.Unix()-570, *h.Problems[0].Since)

	// One of two servers went silent, and NATS is down: worst first
	h = at(func(expr string, from, to, step int64) []Series {
		if strings.HasPrefix(expr, `max(last_over_time(axiom_process_start_seconds[1m]))`) {
			return []Series{line(from, to, step, map[string]string{"instance": "serve-1"}, always(1)), line(from, to, step, map[string]string{"instance": "serve-2"}, func(at int64) (float64, bool) { return 1, at < now.Unix()-120 })}
		}
		if strings.Contains(expr, `axiom_up{unit=~"nats-server`) {
			return []Series{line(from, to, step, map[string]string{"machine": "n", "unit": "nats-server"}, always(0))}
		}
		return nil
	})
	must.Equal(t, Down, h.State)
	must.Equal(t, "2 parts need attention", h.Title)
	must.Equal(t, []string{"nats", "axiom"}, []string{h.Problems[0].ID, h.Problems[1].ID})
	must.Equal(t, "for over an hour", h.Problems[0].Lasted)
	must.True(t, h.Problems[0].Since == nil)
	must.Equal(t, "serve-2: nothing has been heard from it", h.Problems[1].Why)

	// All silent, for longer than the hour looked at: said, not dropped
	h = at(func(expr string, from, to, step int64) []Series {
		if strings.HasPrefix(expr, `max(max_over_time(timestamp(max(last_over_time(axiom_vault`) || strings.HasPrefix(expr, `max(max_over_time(timestamp(last_over_time(axiom_vault`) {
			return []Series{line(to, to, 1, nil, always(float64(now.Unix()-3*86400)))}
		}
		return nil
	})
	must.Equal(t, NoNews, h.State)
	must.Equal(t, "for 3 days", find(h, "vault").Lasted)
	must.True(t, "success" != h.Tone)
}

func TestTheStoreAway(t *testing.T) {
	s, srv := fakeStore(t, healthy)
	srv.Close()
	d := Deps{Store: s}
	h := d.health(t.Context(), time.Now())
	must.Equal(t, NoNews, h.State)
	must.True(t, strings.Contains(fmt.Sprint(h.Text), "does not answer"), h.Text)
	w, _ := WindowOf("1h", time.Now())
	r := d.over(t.Context(), RangeParams{Panels: []Panel{{Key: "a", Expr: "up"}}}, w)
	must.Equal(t, storeAway, r.Away)
	must.True(t, len(r.Panels) == 1)
	must.Equal(t, noStore, Deps{}.over(t.Context(), RangeParams{}, w).Away)
	must.Equal(t, NoNews, Deps{}.health(t.Context(), time.Now()).State)
}

// TestRealStore asks a real VictoriaMetrics (VMETRICS_BIN names its
// program) every expression the health page has, over a made-up week.
func TestRealStore(t *testing.T) {
	bin := os.Getenv("VMETRICS_BIN")
	if bin == "" {
		t.Skip("VMETRICS_BIN names no VictoriaMetrics")
	}
	const addr = "127.0.0.1:18428"
	cmd := exec.Command(bin, "-httpListenAddr="+addr, "-storageDataPath="+t.TempDir(), "-retentionPeriod=60d")
	must.NoError(t, cmd.Start())
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	base := "http://" + addr
	up := func() bool { r, err := http.Get(base + "/health"); return err == nil && r.StatusCode == 200 }
	for range 200 {
		if up() {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	now := time.Now().Truncate(Tick)
	demo := &figurestest.Demo{Now: now}
	must.NoError(t, demo.Fill(base))
	_, _ = http.Post(base+"/internal/force_flush", "", nil)

	d := Deps{Store: NewStore(logging.Target{URL: base}), Names: func(context.Context) Names {
		return Names{Machines: map[string]string{figurestest.Host: "westus2-main-1"}}
	}}
	h := d.health(t.Context(), now)
	said := func() string { raw, _ := json.MarshalIndent(h, "", " "); return string(raw) }
	must.Equal(t, Fine, h.State, said())
	must.Equal(t, len(services), len(h.Services), said())
	must.Equal(t, 3, len(h.Gauges))
	must.True(t, regexp.MustCompile(`full in about 4\d days`).MatchString(h.Gauges[2].Caption), h.Gauges[2].Caption)
	for _, s := range h.Services {
		must.True(t, s.RateText != "" || s.Detail != "", s.ID)
	}
	for _, s := range services { // each expression is one the store takes
		for _, e := range append([]string{s.beat, s.up, s.rate, s.detail}, func() (all []string) {
			for _, r := range s.rules {
				all = append(all, r.expr)
			}
			return
		}()...) {
			if e != "" {
				_, err := d.Store.Now(t.Context(), e, now)
				must.NoError(t, err, e)
			}
		}
	}
	w, _ := WindowOf("1d", now)
	r := d.over(t.Context(), RangeParams{Panels: []Panel{{Key: "cpu", Expr: `sum(rate(axiom_machine_cpu_seconds_total{type!="idle",machine=~"$machine"}[$every])) by (machine)`, Legend: "{machine}"}, {Key: "bad", Expr: `sum(up)) x`}}, Vars: map[string]string{"machine": figurestest.Host}}, w)
	must.Equal(t, "", r.Away)
	must.Equal(t, "westus2-main-1", r.Panels["cpu"].Series[0].Label)
	must.True(t, len(r.Panels["cpu"].Series[0].Points) > 280)
	must.True(t, r.Panels["bad"].Problem != nil)
	must.True(t, r.Panels["bad"].Problem.Position != nil)
	must.Equal(t, 1, len(r.Marks))
	must.True(t, strings.Contains(fmt.Sprint(r.Marks[0].Label), "Release v0.3.9"), r.Marks[0].Label)
	tab := d.table(t.Context(), TableParams{Columns: []Column{{Key: "count", Expr: `sum(increase(axiom_command_total[$range])) by (command)`}, {Key: "slowest", Expr: `histogram_quantile(0.95, sum(increase(axiom_command_seconds_bucket[$range])) by (command, vmrange))`, Unit: Seconds}}}, []string{"command"}, w)
	must.Equal(t, 9, len(tab.Rows), fmt.Sprint(tab))
	must.Equal(t, "record.update", tab.Rows[0]["name"])
	must.True(t, strings.Contains(fmt.Sprint(tab.Rows[0]["slowest"]), "ms"), tab.Rows[0]["slowest"])

	demo.Broken = map[string]bool{"vault": true, "behind": true, "silent:postgres": true}
	for at := now.Add(Tick); at.Before(now.Add(4 * time.Minute)); at = at.Add(Tick) {
		must.NoError(t, demo.Send(base, at))
	}
	_, _ = http.Post(base+"/internal/force_flush", "", nil)
	h = d.health(t.Context(), now.Add(4*time.Minute-Tick))
	must.Equal(t, Down, h.State, said())
	must.Equal(t, Down, find(h, "vault").State)
	must.Equal(t, NoNews, find(h, "postgres").State)
	must.Equal(t, Slow, find(h, "work").State)
}

// Only the root tenant's operators may read: every query asks infra.read,
// which controlplane's TestRootTenant refuses everybody else.
func TestReadingIsTheOperators(t *testing.T) {
	reg := extensions.NewRegistry()
	Contribute(reg, func() Deps { return Deps{} })
	all := live.Queries.All(reg)
	if len(all) != 3 {
		t.Fatalf("%d queries, not 3", len(all))
	}
	for _, q := range all {
		if q.Action != "infra.read" {
			t.Errorf("%s asks %q", q.ID, q.Action)
		}
	}
}
