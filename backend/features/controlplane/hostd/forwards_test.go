package hostd

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/forward"
	"github.com/SgtFlame/foundation/backend/features/controlplane/lxd/lxdtest"
)

// answering is a container's service at a loopback address, on a port
// every container has the same; it says its name to who connects.
func answering(t *testing.T, address string, port int, name string) int {
	t.Helper()
	ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", address, port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			fmt.Fprintln(c, name)
			go func() { _, _ = bufio.NewReader(c).ReadString('\n'); _ = c.Close() }()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

// says is who answers at an address, "" for nobody.
func says(address string) string {
	c, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		return ""
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(time.Second))
	l, _ := bufio.NewReader(c).ReadString('\n')
	return strings.TrimSpace(l)
}

// TestForwards (forge 23g-2): a record's change reaches the forwarder
// within a second, also while a container is being made; an instance with
// another address after a restart is found again; what is wrong is said in
// the host's facts.
func TestForwards(t *testing.T) {
	e := setup(t)
	target := answering(t, "127.0.0.2", 0, "one")
	answering(t, "127.0.0.3", target, "two")

	at := map[int]string{}
	fw := &forward.Forwarder{Listen: func(n int) (net.Listener, error) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err == nil {
			at[n] = ln.Addr().String()
		}
		return ln, err
	}}
	defer fw.Close()
	socket := filepath.Join(t.TempDir(), "f.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h := &Host{LXD: e.lxd.Client(), KVM: func() bool { return false }, Forwards: &Forwards{LXD: e.lxd.Client(), Socket: socket, Every: 100 * time.Millisecond}}
	d := h.Daemon(e.cfg)
	h.Forwards.Changed = d.Tell // and the heartbeat's own pace: facts must not wait for it
	if err := d.Connect(nil); err != nil {
		t.Fatal(err)
	}
	defer d.Control().NC.Close()
	go func() { _ = d.Run(ctx) }()
	go h.Forwards.Run(ctx)

	insts := []Instance{{ID: "i1", Name: "one", Profile: "p1", Kind: "container"}, {ID: "i2", Name: "two", Profile: "p1", Kind: "container"}}
	desire := func(insts []Instance, forwards ...Forward) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"instances": insts, "profiles": map[string]Profile{"p1": {ID: "p1", Name: "serve", Kind: "container"}}, "forwards": forwards})
		if _, err := e.ctl.PutDesired(ctx, e.host, raw); err != nil {
			t.Fatal(err)
		}
		e.send(t, fmt.Sprintf("r%d", time.Now().UnixNano()), "reconcile", nil)
	}
	reported := func(id string) ForwardState {
		raw, _, _ := e.ctl.Facts(ctx, e.host)
		var f struct{ Forwards map[string]ForwardState }
		_ = json.Unmarshal(raw, &f)
		return f.Forwards[id]
	}
	to := func(id string, port int, instance string) Forward {
		return Forward{Forward: forward.Forward{ID: id, Port: port, Mode: forward.TCP}, Instance: instance, TargetPort: target}
	}

	e.desire(t, insts...) // so the tokens may be minted
	desire(insts, to("a", 993, "i1"))
	until(t, "a missing forwarder is said", func() bool {
		return reported("a").State == forward.Failed && strings.Contains(reported("a").Message, "axiomd-forward")
	})
	go func() { _ = fw.Serve(ctx, socket) }()
	until(t, "the containers are made", func() bool { return len(e.lxd.Instances()) == 2 })
	until(t, "a container without an address is said", func() bool {
		return reported("a").State == forward.Listening && reported("a").Message == "one has no address yet"
	})
	e.lxd.SetAddress("one", "127.0.0.2")
	e.lxd.SetAddress("two", "127.0.0.3")
	until(t, "the port goes to the container", func() bool { return says(at[993]) == "one" && reported("a").Message == "" })

	// A container that takes long to make holds no port's change up
	e.lxd.Set(func(s *lxdtest.Server) { s.SlowCreate = 4 * time.Second })
	slow := append(insts, Instance{ID: "i3", Name: "three", Profile: "p1", Kind: "container"})
	e.desire(t, slow...)
	desire(slow, to("a", 993, "i1"))
	until(t, "the third is being made", func() bool { return len(e.lxd.Instances()) == 3 })
	began := time.Now()
	desire(slow, to("a", 993, "i2"), to("b", 993, "i1"), to("c", 995, "i9"))
	until(t, "the port goes to the other container", func() bool { return says(at[993]) == "two" })
	if took := time.Since(began); took > time.Second {
		t.Fatalf("a change took %s", took)
	}
	until(t, "the rest is said", func() bool {
		return strings.Contains(reported("b").Message, "port 993 is already forward a") && reported("b").State == forward.Failed &&
			reported("c").Message == "its container is not on this machine"
	})

	// Another address after a restart
	answering(t, "127.0.0.4", target, "two again")
	e.lxd.SetAddress("two", "127.0.0.4")
	until(t, "the new address is found", func() bool { return says(at[993]) == "two again" })

	desire(slow)
	until(t, "a removed forward is closed", func() bool { return says(at[993]) == "" })
}

// TestForwardsWhileNATSIsAway: what changed meanwhile is applied when the
// connection is back.
func TestForwardsWhileNATSIsAway(t *testing.T) {
	e := setup(t)
	fw := &forward.Forwarder{Listen: func(int) (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:0") }}
	defer fw.Close()
	socket := filepath.Join(t.TempDir(), "f.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = fw.Serve(ctx, socket) }()
	h := &Host{LXD: e.lxd.Client(), KVM: func() bool { return false }, Forwards: &Forwards{LXD: e.lxd.Client(), Socket: socket}}
	d := h.Daemon(e.cfg)
	if err := d.Connect(nil); err != nil {
		t.Fatal(err)
	}
	defer d.Control().NC.Close()
	go func() { _ = d.Run(ctx) }()
	until(t, "the daemon runs", func() bool { _, up, _ := e.ctl.Health(ctx, e.host); return up })
	raw, _ := json.Marshal(map[string]any{"forwards": []Forward{{Forward: forward.Forward{ID: "a", Port: 993, Mode: forward.TCP}, Instance: "i1", TargetPort: 993}}})
	if _, err := e.ctl.PutDesired(ctx, e.host, raw); err != nil { // and nobody tells it
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if len(fw.States()) != 0 {
		t.Fatal("applied without being told")
	}
	if err := d.Control().NC.ForceReconnect(); err != nil {
		t.Fatal(err)
	}
	until(t, "it is applied after reconnecting", func() bool { return len(fw.States()) == 1 })
}
