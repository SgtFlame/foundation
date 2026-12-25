package infra

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/live/liveclient"
	"github.com/coder/websocket"
)

// fakeServe answers the sign-in, the tenant switch, connections.list and
// connection.create/update as serve would, keeping its connections in
// memory and recording every command it is sent.
type fakeServe struct {
	mu          sync.Mutex
	connections []map[string]any
	commands    []map[string]any
	tenant      string
}

func (f *fakeServe) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/identity/login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "foundation_access", Value: "x", Path: "/api"})
		_, _ = w.Write([]byte(`{}`))
	})
	mux.HandleFunc("/api/v1/identity/switch-tenant", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ TenantID string }
		_ = json.NewDecoder(r.Body).Decode(&b)
		f.mu.Lock()
		f.tenant = b.TenantID
		f.mu.Unlock()
		_, _ = w.Write([]byte(`{}`))
	})
	mux.HandleFunc("/api/v1/live", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept: %v", err)
			return
		}
		ctx := context.Background()
		for {
			_, msg, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var in map[string]any
			_ = json.Unmarshal(msg, &in)
			var out any
			f.mu.Lock()
			switch in["type"] {
			case "subscribe":
				typ, _ := in["params"].(map[string]any)["type"].(string)
				var list []map[string]any
				for _, c := range f.connections {
					if c["type"] == typ {
						list = append(list, c)
					}
				}
				out = map[string]any{"type": "snapshot", "sub": in["sub"], "data": map[string]any{"connections": list}}
			case "command":
				f.commands = append(f.commands, in)
				args, _ := in["args"].(map[string]any)
				target, _ := in["target"].(string)
				switch in["command"] {
				case "connection.create":
					target = "c1"
					f.connections = append(f.connections, map[string]any{"id": target, "name": args["name"], "type": args["type"], "owner": args["owner"], "settings": args["settings"]})
				case "connection.enable":
					for _, c := range f.connections {
						if c["id"] == target {
							c["status"] = "ok"
						}
					}
				case "connection.update":
					for _, c := range f.connections {
						if c["id"] == target {
							s := c["settings"].(map[string]any)
							for k, v := range args["settings"].(map[string]any) {
								s[k] = v
							}
						}
					}
				}
				out = map[string]any{"type": "ack", "id": in["id"], "target": target}
			}
			f.mu.Unlock()
			if out != nil {
				raw, _ := json.Marshal(out)
				_ = conn.Write(ctx, websocket.MessageText, raw)
			}
		}
	})
	return mux
}

func TestConnect(t *testing.T) {
	f := &fakeServe{}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	run := func(a ConnectArgs) ConnectResult {
		t.Helper()
		lc := liveclient.New(srv.URL, "tony", "pw")
		defer lc.Close()
		r, err := Connect(ctx, lc, a)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	settings := map[string]any{"tenantId": "t", "clientId": "a", "subscriptionId": "s", "location": "westus2"}

	// Without secrets nothing can be made.
	lc := liveclient.New(srv.URL, "tony", "pw")
	if _, err := Connect(ctx, lc, ConnectArgs{Type: "infra.azure", Name: "Azure", Settings: settings}); err == nil || !strings.Contains(err.Error(), "needs its secrets") {
		t.Fatalf("want a refusal without secrets, got %v", err)
	}
	lc.Close()

	r := run(ConnectArgs{Type: "infra.azure", Name: "Azure", Settings: settings, Secrets: map[string]string{"clientSecret": "s3cret"}})
	if !r.Created || r.ID != "c1" {
		t.Fatalf("first run: %+v", r)
	}
	if f.tenant != "3" {
		t.Fatalf("the connection must be made in the root tenant, switched to %q", f.tenant)
	}
	if got := f.commands[0]["args"].(map[string]any)["owner"]; got != "tenant" {
		t.Fatalf("owner %v, want tenant", got)
	}

	// The same settings, no secrets: nothing sent.
	if r := run(ConnectArgs{Type: "infra.azure", Name: "Azure", Settings: settings}); r.Created || r.Updated || r.ID != "c1" {
		t.Fatalf("second run: %+v", r)
	}
	if len(f.commands) != 1 {
		t.Fatalf("the second run sent %d commands", len(f.commands)-1)
	}

	// A changed setting is sent alone.
	changed := map[string]any{"tenantId": "t", "clientId": "a", "subscriptionId": "s", "location": "eastus"}
	if r := run(ConnectArgs{Type: "infra.azure", Name: "Azure", Settings: changed}); !r.Updated {
		t.Fatalf("third run: %+v", r)
	}
	last := f.commands[len(f.commands)-1]
	if last["command"] != "connection.update" || last["target"] != "c1" {
		t.Fatalf("third run sent %v", last)
	}
	if s := last["args"].(map[string]any)["settings"].(map[string]any); len(s) != 1 || s["location"] != "eastus" {
		t.Fatalf("third run's settings %v", s)
	}
	if _, ok := last["args"].(map[string]any)["secrets"]; ok {
		t.Fatal("no secrets were given, none should be sent")
	}

	// One that failed to sign in is tried again though nothing changed, once.
	f.mu.Lock()
	f.connections[0]["status"] = "error"
	f.mu.Unlock()
	if r := run(ConnectArgs{Type: "infra.azure", Name: "Azure", Settings: changed}); !r.Updated {
		t.Fatalf("a failed connection: %+v", r)
	}
	if last := f.commands[len(f.commands)-1]; last["command"] != "connection.enable" || last["target"] != "c1" {
		t.Fatalf("a failed connection sent %v", last)
	}
	if r := run(ConnectArgs{Type: "infra.azure", Name: "Azure", Settings: changed}); r.Updated {
		t.Fatalf("a working connection: %+v", r)
	}

	// Lookups.
	lc = liveclient.New(srv.URL, "tony", "pw")
	defer lc.Close()
	if id, err := FindConnection(ctx, lc, "infra.azure", "Azure"); err != nil || id != "c1" {
		t.Fatalf("find: %q %v", id, err)
	}
	if id, err := FindConnection(ctx, lc, "infra.azure", "Other"); err != nil || id != "" {
		t.Fatalf("find other: %q %v", id, err)
	}
}
