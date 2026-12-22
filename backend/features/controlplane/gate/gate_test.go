package gate

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/controlplane/natsauth"
	"github.com/SgtFlame/foundation/backend/features/logging"
	measure "github.com/SgtFlame/foundation/backend/features/metrics"
	"github.com/nats-io/nats.go"
)

// database keeps what the gate sends on.
type database struct {
	mu   sync.Mutex
	urls []string
	body []string
	head http.Header
}

func (d *database) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	d.mu.Lock()
	d.urls, d.body, d.head = append(d.urls, r.URL.String()), append(d.body, string(raw)), r.Header.Clone()
	d.mu.Unlock()
	_, _ = io.WriteString(w, "answer")
}

func (d *database) last() (string, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.urls) == 0 {
		return "", ""
	}
	return d.urls[len(d.urls)-1], d.body[len(d.body)-1]
}

func init() { alive = 200 * time.Millisecond }

type world struct {
	ns   *natsauth.TestServer
	g    *Gate
	db   *database
	stop func() // stops the gate
	via  *Transport
	mu   sync.Mutex
	at   time.Time
}

func (w *world) now() time.Time { w.mu.Lock(); defer w.mu.Unlock(); return w.at }

// start runs a gate, as its own user, on a server with accounts.
func start(t *testing.T) *world {
	t.Helper()
	w := &world{ns: natsauth.StartTestSecure(t), db: &database{}, at: time.Now(), via: &Transport{}}
	db := httptest.NewServer(w.db)
	t.Cleanup(db.Close)
	u, _ := url.Parse(db.URL)
	w.g = &Gate{Logs: u, Metrics: u, Now: w.now}
	w.run(t)
	w.via.Use(w.conn(t, natsauth.Control, "serve-monitor", natsauth.Everything))
	return w
}

func (w *world) run(t *testing.T) {
	t.Helper()
	nc := w.conn(t, natsauth.Control, "axiomd-gate", Permissions)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.g.Serve(ctx, nc) }()
	w.stop = sync.OnceFunc(func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
		nc.Close()
	})
	t.Cleanup(w.stop)
	time.Sleep(50 * time.Millisecond) // subscribed
	_ = nc.Flush()
}

func (w *world) conn(t *testing.T, account, name string, p natsauth.Permissions) *nats.Conn {
	t.Helper()
	nc, err := w.ns.Conn(account, name, p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	return nc
}

func (w *world) daemon(t *testing.T, key string) (*nats.Conn, ctl.Target) {
	t.Helper()
	tg, ok := ctl.TargetOfKey(key)
	if !ok {
		t.Fatal(key)
	}
	return w.conn(t, natsauth.Control, "axiomd-"+key, ctl.DaemonPermissions(tg)), tg
}

func zip(s string) []byte {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	_, _ = io.WriteString(z, s)
	_ = z.Close()
	return b.Bytes()
}

func put(t *testing.T, nc *nats.Conn, tg ctl.Target, what, body string) int {
	t.Helper()
	status, _, err := Put(context.Background(), nc, tg, what, zip(body))
	if err != nil {
		t.Fatal(err)
	}
	return status
}

// ask is a request of the server's, sent as logging and logsservice do.
func (w *world) ask(t *testing.T, method, path, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, URL+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := logging.Target{URL: URL, Via: w.via}.Do(&http.Client{Timeout: 20 * time.Second}, req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(raw)
}

func TestDaemonWritesAsItself(t *testing.T) {
	w := start(t)
	nc, me := w.daemon(t, "inst.instance_westus2_axiom_axiom_1")
	lines := `{"_time":"2026-12-22T00:00:00Z","_msg":"hi <b>","instance":"axiom","machine":"vault","source":"server","tenant.id":"1","user":"2","n":12345678901234567890}
not json
{"_time":"2026-12-22T00:00:01Z","_msg":"two","instance":"vault"}
`
	if code := put(t, nc, me, ctl.MonitorLogs, lines); code != 200 {
		t.Fatalf("a daemon's logs: %d", code)
	}
	u, body := w.db.last()
	if !strings.HasPrefix(u, PathLogs+"?") || !strings.Contains(u, "machine") {
		t.Errorf("sent to %s", u)
	}
	got := strings.Split(strings.TrimSpace(body), "\n")
	if len(got) != 2 {
		t.Fatalf("stored %d lines: %s", len(got), body)
	}
	if want := `{"_msg":"hi <b>","_time":"2026-12-22T00:00:00Z","instance":"axiom","machine":"instance_westus2_axiom_axiom_1","n":12345678901234567890,"source":"machine"}`; got[0] != want {
		t.Errorf("stored %s\nwant   %s", got[0], want)
	}
	if !strings.Contains(got[1], `"instance":"instance_westus2_axiom_axiom_1"`) {
		t.Errorf("another machine's name was kept: %s", got[1])
	}
	if code := put(t, nc, me, ctl.MonitorMetrics, "up 1\n"); code != 200 {
		t.Errorf("a daemon's metrics: %d", code)
	}
	if u, _ := w.db.last(); u != PathMetrics+"?extra_label=machine%3Dinstance_westus2_axiom_axiom_1" {
		t.Errorf("sent to %s", u)
	}
}

// What a daemon may not do is NATS's to refuse.
func TestDaemonMayNot(t *testing.T) {
	w := start(t)
	nc, _ := w.daemon(t, "inst.instance_westus2_axiom_axiom_1")
	other, _ := ctl.TargetOfKey("inst.instance_westus2_vault_vault_1")
	ctx, stop := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer stop()
	if status, _, err := Put(ctx, nc, other, ctl.MonitorLogs, zip(`{"_msg":"x"}`)); err == nil {
		t.Errorf("a daemon wrote as another machine: %d", status)
	}
	over := &Transport{}
	over.Use(nc)
	req, _ := http.NewRequestWithContext(ctx, "POST", URL+"/select/logsql/query", strings.NewReader("query=*"))
	if resp, err := over.RoundTrip(req); err == nil {
		t.Errorf("a daemon read: %s", resp.Status)
	}
	sub, _ := nc.SubscribeSync(ctl.MonitorPutPrefix + ">")
	_ = nc.Flush()
	peer, them := w.daemon(t, "inst.instance_westus2_vault_vault_1")
	put(t, peer, them, ctl.MonitorLogs, `{"_msg":"secret"}`)
	if m, err := sub.NextMsg(200 * time.Millisecond); err == nil {
		t.Errorf("a daemon heard another's logs: %s", m.Subject)
	}
	if u, body := w.db.last(); !strings.Contains(body, "secret") || strings.Contains(u, "select") {
		t.Errorf("the database was last asked %s %s", u, body)
	}
}

func TestServer(t *testing.T) {
	w := start(t)
	if code, body := w.ask(t, "POST", "/select/logsql/query", "query=*&limit=5"); code != 200 || body != "answer" {
		t.Errorf("reading logs: %d %s", code, body)
	}
	if u, body := w.db.last(); u != "/select/logsql/query" || body != "query=*&limit=5" {
		t.Errorf("asked %s %s", u, body)
	}
	if code, _ := w.ask(t, "GET", "/api/v1/query_range?query=up&step=15s", ""); code != 200 {
		t.Errorf("reading metrics: %d", code)
	}
	if u, _ := w.db.last(); u != "/api/v1/query_range?query=up&step=15s" {
		t.Errorf("asked %s", u)
	}
	rec := `{"_msg":"x","instance":"axiom","tenant.id":"1"}`
	if code, _ := w.ask(t, "POST", PathLogs+"?_stream_fields=evil", rec); code != 200 {
		t.Errorf("the server's own records: %d", code)
	}
	if u, body := w.db.last(); body != rec || strings.Contains(u, "evil") {
		t.Errorf("the server's record went to %s as %s", u, body)
	}
	for _, p := range []string{"/delete/run_task?filter=*", "/api/v1/admin/tsdb/delete_series?match[]=up", "/select/logsql/../../delete/run_task", "/metrics", "/internal/force_flush", "/select/vmui/"} {
		if code, _ := w.ask(t, "POST", p, ""); code != 404 {
			t.Errorf("%s: %d", p, code)
		}
	}
}

// Before it is connected, and while no gate runs, a request fails at once.
func TestNoGate(t *testing.T) {
	w := start(t)
	w.stop()
	for what, via := range map[string]*Transport{"no gate": w.via, "not connected": {}} {
		req, _ := http.NewRequest("GET", URL+"/api/v1/query?query=up", nil)
		at := time.Now()
		if _, err := via.RoundTrip(req); err == nil || time.Since(at) > 5*time.Second {
			t.Errorf("%s: %v after %s", what, err, time.Since(at))
		}
	}
	if (&Transport{}).Ready() || !w.via.Ready() {
		t.Error("ready is wrong")
	}
	nc, me := w.daemon(t, "host.h")
	if _, _, err := Put(context.Background(), nc, me, ctl.MonitorLogs, zip("{}")); err == nil {
		t.Error("a daemon's logs went somewhere")
	}
	w.run(t)
	if code := put(t, nc, me, ctl.MonitorLogs, `{"_msg":"x"}`); code != 200 {
		t.Errorf("once it is back: %d", code)
	}
}

// A long answer comes whole and in order; a tail comes as it is written,
// outlives silence, and ends at the database when its reader leaves.
func TestLongAnswers(t *testing.T) {
	w := start(t)
	big := bytes.Repeat([]byte("0123456789abcdef"), 5<<16) // 5 MB
	left := make(chan struct{})
	db := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/select/logsql/query" {
			_, _ = rw.Write(big)
			return
		}
		_, _ = io.WriteString(rw, "one\n")
		rw.(http.Flusher).Flush()
		time.Sleep(4 * alive) // longer than either end waits unheard
		_, _ = io.WriteString(rw, "two\n")
		rw.(http.Flusher).Flush()
		<-r.Context().Done()
		close(left)
	}))
	defer db.Close()
	*w.g.Logs = *must(url.Parse(db.URL))
	if code, body := w.ask(t, "POST", "/select/logsql/query", "query=*"); code != 200 || body != string(big) {
		t.Errorf("%d and %d bytes, want %d", code, len(body), len(big))
	}
	req, _ := http.NewRequest("POST", URL+"/select/logsql/tail", strings.NewReader("query=*"))
	resp, err := w.via.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(resp.Body)
	for _, want := range []string{"one\n", "two\n"} {
		if line, err := r.ReadString('\n'); line != want {
			t.Fatalf("read %q %v, want %q", line, err, want)
		}
	}
	_ = resp.Body.Close()
	select {
	case <-left:
	case <-time.After(3 * time.Second):
		t.Error("the tail goes on at the database after its reader left")
	}
}

func must(u *url.URL, err error) *url.URL {
	if err != nil {
		panic(err)
	}
	return u
}

func TestTooMuch(t *testing.T) {
	w := start(t)
	nc, me := w.daemon(t, "host.h")
	if code := put(t, nc, me, ctl.MonitorMetrics, strings.Repeat("x", MaxBody+1)); code != 413 {
		t.Errorf("a body over the limit: %d", code)
	}
	raw := func(nc *nats.Conn, tg ctl.Target, n int) string {
		m, err := nc.Request(tg.MonitorPut(ctl.MonitorMetrics), bytes.Repeat([]byte("x"), n), 10*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		return m.Header.Get(hStatus)
	}
	const big = 7 << 20
	for i := range 4 {
		if code := raw(nc, me, big); code != "200" {
			t.Fatalf("body %d: %s", i, code)
		}
	}
	if code := raw(nc, me, big); code != "429" {
		t.Errorf("a fifth at once: %s", code)
	}
	other, them := w.daemon(t, "host.other")
	if code := raw(other, them, 5); code != "200" {
		t.Errorf("another machine meanwhile: %s", code)
	}
	w.mu.Lock()
	w.at = w.at.Add(2 * time.Second)
	w.mu.Unlock()
	if code := raw(nc, me, big); code != "200" {
		t.Errorf("two seconds later: %s", code)
	}
}

var reading = measure.Read("axiom_gate_test", "A figure of this test.")

// The real databases behind the gate, when VICTORIA_BIN names a folder
// holding victoria-logs-prod and victoria-metrics-prod.
func TestRealDatabases(t *testing.T) {
	bin := os.Getenv("VICTORIA_BIN")
	if bin == "" {
		t.Skip("VICTORIA_BIN is not set")
	}
	w := start(t)
	run := func(name, addr string) *url.URL {
		cmd := exec.Command(bin+"/"+name, "-httpListenAddr="+addr, "-storageDataPath="+t.TempDir(), "-retentionPeriod=30d")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		u, _ := url.Parse("http://" + addr)
		for range 100 {
			if resp, err := http.Get(u.String() + "/health"); err == nil {
				resp.Body.Close()
				return u
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("%s did not start", name)
		return nil
	}
	w.g.Logs, w.g.Metrics = run("victoria-logs-prod", "127.0.0.1:19428"), run("victoria-metrics-prod", "127.0.0.1:18428")
	nc, me := w.daemon(t, "inst.instance_westus2_vault_vault_1")
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if code := put(t, nc, me, ctl.MonitorLogs, `{"_time":"`+now+`","_msg":"sealed","app":"vault","level":"error","instance":"vault"}`+"\n"); code != 200 {
		t.Errorf("logs: %d", code)
	}
	if code := put(t, nc, me, ctl.MonitorMetrics, `axiom_machine_up{machine="nats"} 1`+"\n"); code != 204 {
		t.Errorf("metrics: %d", code)
	}
	var logs, metrics string
	for deadline := time.Now().Add(45 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		_, logs = w.ask(t, "POST", "/select/logsql/query", "query="+url.QueryEscape(`machine:=instance_westus2_vault_vault_1`))
		_, metrics = w.ask(t, "GET", "/api/v1/series?match[]=axiom_machine_up", "")
		if logs != "" && strings.Contains(metrics, "axiom_machine_up") {
			break
		}
	}
	var rec map[string]string
	if json.Unmarshal(bytes.TrimSpace([]byte(logs)), &rec) != nil || rec["_msg"] != "sealed" || rec["instance"] != "vault" || rec["source"] != "machine" {
		t.Errorf("read back %q", logs)
	}
	// What axiomd measured while the gate was away arrives with its own
	// times (forge 72a-2)
	var away atomic.Bool
	away.Store(true)
	seq := 0.0
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	begun := time.Now()
	go (&measure.Pusher{Every: 500 * time.Millisecond, Retry: 100 * time.Millisecond, Dir: t.TempDir(),
		Collect: func(_ context.Context, b *measure.Batch) { seq++; b.Put(reading, seq) },
		Send: func(ctx context.Context, zipped []byte) (int, string, error) {
			if away.Load() {
				return 0, "", errors.New("away")
			}
			return Put(ctx, nc, me, ctl.MonitorMetrics, zipped)
		}}).Run(ctx)
	time.Sleep(4 * time.Second)
	back := time.Now()
	away.Store(false)
	var got string
	for deadline := time.Now().Add(45 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		_, got = w.ask(t, "GET", "/api/v1/query?query="+url.QueryEscape("axiom_gate_test[2m]"), "")
		if strings.Contains(got, `"values"`) {
			break
		}
	}
	var answer struct {
		Data struct{ Result []struct{ Values [][2]any } }
	}
	_ = json.Unmarshal([]byte(got), &answer)
	early := 0
	if len(answer.Data.Result) == 1 {
		for _, v := range answer.Data.Result[0].Values {
			if at, _ := v[0].(float64); at >= float64(begun.Unix())-1 && at < float64(back.UnixMilli())/1000 {
				early++
			}
		}
	}
	if early < 7 {
		t.Errorf("%d samples from the time the gate was away: %s", early, got)
	}
	if !strings.Contains(metrics, `"machine":"instance_westus2_vault_vault_1"`) || strings.Contains(metrics, `"nats"`) {
		t.Errorf("the series is %s", metrics)
	}
}
