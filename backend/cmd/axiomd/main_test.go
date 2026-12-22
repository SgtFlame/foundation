package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/agent"
	"github.com/SgtFlame/foundation/backend/features/controlplane/collect"
	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/controlplane/daemon"
	"github.com/SgtFlame/foundation/backend/features/controlplane/gate"
	"github.com/SgtFlame/foundation/backend/features/controlplane/natsauth"
)

// A daemon's figures reach the store through the gate as its own machine's
// (forge 72a-2), and what could not be sent when it stops is on disk.
func TestMonitor(t *testing.T) {
	ns := natsauth.StartTestSecure(t)
	var mu sync.Mutex
	var got, asked string
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		got, asked = string(raw), r.URL.String()
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer store.Close()
	u, _ := url.Parse(store.URL)
	gnc, err := ns.Conn(natsauth.Control, "axiomd-gate", gate.Permissions)
	if err != nil {
		t.Fatal(err)
	}
	defer gnc.Close()
	gctx, stopGate := context.WithCancel(context.Background())
	defer stopGate()

	tg, _ := ctl.TargetOfKey("inst.instance_x_vault_vault_1")
	creds, _ := ns.CredsFile(natsauth.Control, "axiomd-"+tg.Key(), ctl.DaemonPermissions(tg), time.Hour)
	c := daemon.Config{Target: tg.Key(), NatsURLs: []string{ns.URL}, Creds: creds, State: t.TempDir(), ShipMetrics: true}
	_, a := agent.New(c)
	m := &collect.Machine{Host: true, Root: "testdata-none", Health: a.Health,
		Run: func(context.Context, string, ...string) (string, error) { return "", nil }}
	for _, away := range []bool{true, false} {
		if !away {
			go func() { _ = (&gate.Gate{Metrics: u}).Serve(gctx, gnc) }()
			time.Sleep(200 * time.Millisecond)
		}
		ctx, stop := context.WithCancel(context.Background())
		wait, err := monitor(ctx, c, m.Collect)
		if err != nil {
			t.Fatal(err)
		}
		sent := func() bool { mu.Lock(); defer mu.Unlock(); return got != "" }
		for deadline := time.Now().Add(10 * time.Second); !away && !sent() && time.Now().Before(deadline); {
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(500 * time.Millisecond)
		stop()
		wait()
		kept, _ := filepath.Glob(filepath.Join(c.State, "metrics", "*.gz"))
		if away != (len(kept) > 0) {
			t.Errorf("gate away %v: %d batches on disk", away, len(kept))
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(got, "axiom_units_failed 0 ") || !strings.Contains(asked, "extra_label=machine%3Dinstance_x_vault_vault_1") {
		t.Errorf("%s\n%s", asked, got)
	}
	if _, err := os.Stat(filepath.Join(c.State, "journal.cursor")); err == nil {
		t.Error("it shipped logs, which it was not asked to")
	}
}
