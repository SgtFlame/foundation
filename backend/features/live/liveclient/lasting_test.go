package liveclient

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// relay answers the frames a lasting client sends as serve does: a query's
// snapshot and a change, a page's tree and a patch, and one room that
// passes each writer's updates on to the others.
type relay struct {
	mu     sync.Mutex
	in     map[*websocket.Conn]uint32 // the room's connections, by the channel each chose
	order  []*websocket.Conn
	log    [][]byte
	saved  string
	frames []map[string]any
	paths  []string // where each connection was opened
}

func (s *relay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/live") {
		_, _ = w.Write([]byte(`{}`))
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.paths = append(s.paths, r.URL.Path)
	s.mu.Unlock()
	ctx := r.Context()
	say := func(frames ...string) {
		for _, f := range frames {
			_ = conn.Write(ctx, websocket.MessageText, []byte(f))
		}
	}
	room := func(to *websocket.Conn, msg []byte) {
		_ = to.Write(ctx, websocket.MessageBinary, append(binary.BigEndian.AppendUint32(nil, s.in[to]), msg...))
	}
	for {
		typ, msg, err := conn.Read(ctx)
		if err != nil {
			return
		}
		s.mu.Lock()
		if typ == websocket.MessageBinary {
			msg = msg[4:]
			switch {
			case msg[0] == roomSync && msg[1] == syncStep1:
				for _, u := range s.log {
					room(conn, u)
				}
			case msg[0] == roomSync:
				s.log = append(s.log, msg)
				for _, c := range s.order {
					if c != conn {
						room(c, msg)
					}
				}
			case msg[0] == roomControl:
				raw, _, _ := takeBytes(msg[1:])
				var c struct{ Op, Markdown string }
				_ = json.Unmarshal(raw, &c)
				answer := map[string]string{"seeded": `{"op":"ready"}`, "save": `{"op":"saved","code":200}`}[c.Op]
				if c.Op == "save" {
					s.saved = c.Markdown
				}
				for _, to := range s.order {
					room(to, appendBytes([]byte{roomControl}, []byte(answer)))
				}
			}
			s.mu.Unlock()
			continue
		}
		var f map[string]any
		_ = json.Unmarshal(msg, &f)
		s.frames = append(s.frames, f)
		id, _ := f["sub"].(string)
		if id == "" {
			id, _ = f["session"].(string)
		}
		switch f["type"] {
		case "subscribe":
			if f["query"] == "no" {
				say(`{"type":"subError","sub":"` + id + `","code":403,"message":"not yours"}`)
				break
			}
			say(`{"type":"snapshot","sub":"`+id+`","data":[1]}`, `{"type":"change","sub":"`+id+`"}`)
		case "ui.open":
			say(`{"type":"ui.tree","session":"`+id+`"}`, `{"type":"ui.patch","session":"`+id+`"}`)
		case "collab.join":
			s.in[conn] = uint32(f["channel"].(float64))
			s.order = append(s.order, conn)
			role := `{"op":"role","ready":true}`
			if len(s.order) == 1 {
				role = `{"op":"role","writer":true,"seed":""}`
			}
			room(conn, appendBytes([]byte{roomControl}, []byte(role)))
		}
		s.mu.Unlock()
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("never: " + what)
}

// A client stays: it hears a query's and a page's changes, and two write
// in a document at once and end with the same text, which the first saves.
// A guest's frames name their tenant.
func TestLasting(t *testing.T) {
	s := &relay{in: map[*websocket.Conn]uint32{}}
	srv := httptest.NewServer(s)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a, b := New(srv.URL, "ana", "pw"), New(srv.URL, "bo@example.test", "pw")
	b.Guest, b.Tenant = true, "42"
	defer a.Close()
	defer b.Close()

	heard := make(chan string, 8)
	hear := func(ch Change) { heard <- ch.Type }
	data, stop, err := b.Watch(ctx, "some.query", nil, hear)
	if err != nil || string(data) != "[1]" || <-heard != "change" {
		t.Fatalf("watch: %s, %v", data, err)
	}
	stop()
	if _, _, err := a.Watch(ctx, "no", nil, nil); err == nil || !strings.Contains(err.Error(), "not yours") {
		t.Fatalf("a refused query: %v", err)
	}
	page, _, err := b.OpenPage(ctx, "messaging/channel", map[string]string{"id": "1"}, hear)
	if err != nil || <-heard != "ui.patch" {
		t.Fatalf("page: %v", err)
	}
	page.Close()

	saw := make(chan string, 8)
	one, err := a.JoinRoom(ctx, "9", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := one.Append(ctx, "First. "); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the first words in the room", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return len(s.log) == 1 })
	two, err := b.JoinRoom(ctx, "9", 2, func(_ uint64, text string) { saw <- text })
	if err != nil {
		t.Fatal(err)
	}
	if got := <-saw; got != "First. " {
		t.Fatalf("who came later saw %q", got)
	}
	for range 2 {
		if err := two.Append(ctx, "Second. "); err != nil {
			t.Fatal(err)
		}
	}
	if err := one.Append(ctx, "Third. "); err != nil {
		t.Fatal(err)
	}
	const all = "First. Third. Second. Second. "
	eventually(t, "both have the same text", func() bool { return one.Text() == all && two.Text() == all })
	if err := one.Save(ctx); err != nil || s.saved != all {
		t.Fatalf("saved %q, %v", s.saved, err)
	}
	if !one.Writer() || two.Writer() || two.Save(ctx) == nil {
		t.Error("only the first may save")
	}
	two.Leave()

	eventually(t, "the leaving", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.frames[len(s.frames)-1]["type"] == "collab.leave"
	})
	tenants := map[any]int{}
	for _, f := range s.frames {
		tenants[f["tenant"]]++
	}
	if tenants["42"] < 5 || tenants[nil] != 2 {
		t.Errorf("the guest's frames name the tenant, a member's none: %v", tenants)
	}
	if s.paths[0] != "/api/v1/guest/live" || s.paths[1] != "/api/v1/live" {
		t.Errorf("a guest has a live connection of their own: %v", s.paths)
	}
	// The connection's end is told once per thing held
	if _, _, err := a.Watch(ctx, "some.query", nil, hear); err != nil {
		t.Fatal(err)
	}
	<-heard
	a.Close()
	if got := <-heard; got != "closed" {
		t.Errorf("heard %q at the end", got)
	}
}

// A member's session names the global tenant for one request (forge
// 77b-3), and its other frames name none.
func TestNaming(t *testing.T) {
	s := &relay{in: map[*websocket.Conn]uint32{}}
	srv := httptest.NewServer(s)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c := New(srv.URL, "ana", "pw")
	defer c.Close()
	for _, x := range []context.Context{ctx, Naming(ctx, "2"), ctx} {
		if _, stop, err := c.Watch(x, "some.query", nil, nil); err != nil {
			t.Fatal(err)
		} else {
			stop()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var named []any
	for _, f := range s.frames {
		if f["type"] == "subscribe" {
			named = append(named, f["tenant"])
		}
	}
	if len(named) != 3 || named[0] != nil || named[1] != "2" || named[2] != nil {
		t.Fatalf("the tenants named: %v", named)
	}
}
