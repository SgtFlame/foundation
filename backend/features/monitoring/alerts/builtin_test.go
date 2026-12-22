package alerts

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/monitoring/figures"
	"github.com/SgtFlame/foundation/backend/features/monitoring/figures/figurestest"
)

func builtins(t *testing.T) map[string]Rule {
	t.Helper()
	all, err := Builtins()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Rule{}
	for _, b := range all {
		raw, _ := json.Marshal(b.Values)
		var r Rule
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatal(b.Name, err)
		}
		r.ID, r.Builtin = BuiltinRecord(b.Name), b.Name
		out[b.Name] = r
	}
	return out
}

func TestBuiltinsAreWhole(t *testing.T) {
	all := builtins(t)
	for name, r := range all {
		if r.Title == "" || r.Advice == "" || r.Unit == "" || (r.Expr == "") != (r.Kind == "own") {
			t.Errorf("%s lacks something: %+v", name, r)
		}
		// Requests end as ok, 4xx or 5xx (rest.Metrics), never failed
		if strings.Contains(r.Expr, "axiom_request_total") && strings.Contains(r.Expr, `"failed"`) {
			t.Errorf("%s asks for an outcome requests do not have", name)
		}
	}
	// The Health page's limits are these rules'
	for name, limit := range figures.RuleLimits() {
		if r, ok := all[name]; !ok || r.Limit != limit {
			t.Errorf("Health takes %s as %v, the rule says %v (there: %v)", name, limit, r.Limit, ok)
		}
	}
}

// TestBuiltinsOverARealStore asks a real VictoriaMetrics (VMETRICS_BIN
// names its program) every rule, over a made-up week.
func TestBuiltinsOverARealStore(t *testing.T) {
	bin := os.Getenv("VMETRICS_BIN")
	if bin == "" {
		t.Skip("VMETRICS_BIN names no VictoriaMetrics")
	}
	const addr = "127.0.0.1:18429"
	cmd := exec.Command(bin, "-httpListenAddr="+addr, "-storageDataPath="+t.TempDir(), "-retentionPeriod=60d")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	base := "http://" + addr
	for range 200 {
		if r, err := http.Get(base + "/health"); err == nil && r.StatusCode == 200 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	now := time.Now().Truncate(Every)
	demo := &figurestest.Demo{Now: now}
	if err := demo.Fill(base); err != nil {
		t.Fatal(err)
	}
	flush := func() { _, _ = http.Post(base+"/internal/force_flush", "", nil) }
	flush()
	e := &Engine{Deps: Deps{Figures: figures.NewStore(logging.Target{URL: base})}}
	open := func(to time.Time) (out, nothing []string) {
		for name, r := range builtins(t) {
			if r.Kind != "metric" {
				continue
			}
			from, things, err := e.figures(t.Context(), r, to)
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			if len(things) == 0 {
				nothing = append(nothing, name)
			}
			for _, one := range things {
				if s := r.play(one.points, false, from, to, Every); len(s) > 0 && s[len(s)-1].closed.IsZero() {
					t.Log(name, one.labels, one.points[len(one.points)-1])
					out = append(out, name)
				}
			}
		}
		slices.Sort(out)
		slices.Sort(nothing)
		return slices.Compact(out), nothing
	}
	got, nothing := open(now)
	equal(t, []string{}, got, "alerts while all is well")
	// These have nothing to say then, by how they are written
	equal(t, []string{"failures", "signins"}, nothing, "rules without figures")
	demo.Broken = map[string]bool{"vault": true, "behind": true}
	for at := now.Add(figures.Tick); !at.After(now.Add(8 * time.Minute)); at = at.Add(figures.Tick) {
		if err := demo.Send(base, at); err != nil {
			t.Fatal(err)
		}
	}
	flush()
	got, _ = open(now.Add(8 * time.Minute))
	equal(t, []string{"unit", "waiting"}, got, "alerts with Vault stopped and a stream behind")
	// Then nothing is heard from any machine
	got, _ = open(now.Add(12 * time.Minute))
	if !slices.Contains(got, "silent") {
		t.Fatalf("nothing tells that the machines are silent: %v", got)
	}
}
