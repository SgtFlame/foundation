package alerts

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/monitoring/figures"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

const refused = "query live.presence failed: guests see presence only in the Nexus app's records"

func TestFilterEnd(t *testing.T) {
	for expr, want := range map[string]string{
		`level:=error | stats count() n`:                   `level:=error `,
		`a !b:in(x:=y | fields b) | stats count() n`:       `a !b:in(x:=y | fields b) `,
		`"a | (b" 'c\'|' ` + "`d|`" + ` | stats count() n`: `"a | (b" 'c\'|' ` + "`d|`" + ` `,
		`level:=error`: `level:=error`,
	} {
		if got := expr[:filterEnd(expr)]; got != want {
			t.Errorf("%s: got %q, want %q", expr, got, want)
		}
	}
}

// An alert about an error says what the log says and what that means, not
// its code alone (forge 099-043).
func TestALogAlertSaysWhatTheLogSays(t *testing.T) {
	f := setup(t)
	away := false
	logs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		metric := map[string]string{"error.code": "not_for_guests", "error.domain": "live"}
		if q := r.FormValue("query"); strings.Contains(q, "by (_msg)") {
			if away || !strings.Contains(q, `"error.code":="not_for_guests" "error.domain":="live"`) {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			metric = map[string]string{"_msg": refused}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"result": []any{map[string]any{"metric": metric, "value": []any{f.at.Unix(), "1"}}}}})
	}))
	t.Cleanup(logs.Close)
	st := figures.NewStore(logging.Target{URL: logs.URL})
	f.e.Deps.Logs = func() *figures.Store { return st }
	f.change(EntityContact, "a", map[string]any{"alerts": "all"})
	rule := builtins(t)["newError"]
	f.put(EntityRule, "new", map[string]any{"title": rule.Title, "enabled": true, "kind": "log", "expr": rule.Expr, "when": "above", "limit": 0, "unit": "count", "severity": "soon", "advice": rule.Advice})
	f.run(Every)
	a := f.alerts()[0]
	equal(t, refused, a.Detail, "the alert's detail")
	res, err := data.Find(rootArgs(context.Background()), f.d, data.Query{Entity: "notification"})
	if err != nil || len(res.Records) != 1 {
		t.Fatal(res, err)
	}
	var title, body string
	_ = json.Unmarshal(res.Records[0]["title"], &title)
	_ = json.Unmarshal(res.Records[0]["body"], &body)
	equal(t, "An error never seen before: "+refused, title, "the notification")
	equal(t, "logged as not_for_guests, live. "+rule.Advice, body, "its body")
	for _, m := range f.mails {
		if !strings.Contains(m.Body, "The log says: "+refused) || !strings.Contains(m.Body, rule.Advice) {
			t.Fatal(m.Body)
		}
	}
	equal(t, 1, len(f.mails), "mails")

	// Without an answer the alert still opens
	away = true
	f.put(EntityRule, "other", map[string]any{"title": "Other", "enabled": true, "kind": "log", "expr": rule.Expr + " ", "when": "above", "limit": 0, "unit": "count", "severity": "soon"})
	f.run(2 * Every)
	equal(t, 2, len(f.alerts()), "alerts")
}

// TestDetailOverARealStore asks a real VictoriaLogs (VLOGS_BIN names its
// program) what the built-in rule finds and what its records say.
func TestDetailOverARealStore(t *testing.T) {
	bin := os.Getenv("VLOGS_BIN")
	if bin == "" {
		t.Skip("VLOGS_BIN names no VictoriaLogs")
	}
	const addr = "127.0.0.1:19428"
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
	now := time.Now()
	var rows strings.Builder
	add := func(ago time.Duration, code, msg string) {
		raw, _ := json.Marshal(map[string]string{"_time": now.Add(-ago).UTC().Format(time.RFC3339Nano), "_msg": msg, "level": "error", "error.code": code, "error.domain": "live"})
		fmt.Fprintln(&rows, string(raw))
	}
	add(time.Minute, "not_for_guests", refused)
	add(time.Minute, "known", "seen before")
	add(48*time.Hour, "known", "seen before")
	resp, err := http.Post(base+"/insert/jsonline?_stream_fields=level", "application/stream+json", strings.NewReader(rows.String()))
	if err != nil || resp.StatusCode != 200 {
		t.Fatal(resp, err)
	}
	_, _ = http.Post(base+"/internal/force_flush", "", nil)
	st := figures.NewStore(logging.Target{URL: base})
	e := &Engine{Deps: Deps{Logs: func() *figures.Store { return st }}}
	r := builtins(t)["newError"]
	_, things, err := e.figures(t.Context(), r, now.Add(time.Second))
	if err != nil || len(things) != 1 {
		t.Fatal(things, err)
	}
	equal(t, refused, e.detail(t.Context(), r, things[0].labels, now.Add(time.Second)), "what the log says")
}
