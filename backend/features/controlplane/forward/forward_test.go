package forward_test

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/forward"
)

// container answers each line with its name and the line.
func container(t *testing.T, name string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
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
			go func() {
				defer c.Close()
				for r := bufio.NewReader(c); ; {
					l, err := r.ReadString('\n')
					if err != nil {
						fmt.Fprint(c, name+" bye")
						return
					}
					fmt.Fprint(c, name+" "+l)
				}
			}()
		}
	}()
	return ln.Addr().String()
}

// host is a forwarder whose ports are on the loopback, wherever free.
type host struct {
	*forward.Forwarder
	mu   sync.Mutex
	at   map[int]string
	used map[int]bool // ports another program has
	made map[int]int
}

func newHost(t *testing.T, file string) *host {
	h := &host{at: map[int]string{}, used: map[int]bool{}, made: map[int]int{}}
	h.Forwarder = &forward.Forwarder{File: file, Listen: func(n int) (net.Listener, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.used[n] {
			return nil, &net.OpError{Op: "listen", Err: os.NewSyscallError("bind", syscall.EADDRINUSE)}
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err == nil {
			h.at[n], h.made[n] = ln.Addr().String(), h.made[n]+1
		}
		return ln, err
	}}
	t.Cleanup(h.Close)
	return h
}

func (h *host) addr(n int) string { h.mu.Lock(); defer h.mu.Unlock(); return h.at[n] }

func (h *host) dial(t *testing.T, n int) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", h.addr(n))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	return c
}

func say(c net.Conn, line string) (string, error) {
	if _, err := fmt.Fprintln(c, line); err != nil {
		return "", err
	}
	s, err := bufio.NewReader(c).ReadString('\n')
	return strings.TrimSpace(s), err
}

func says(t *testing.T, c net.Conn, line, want string) {
	t.Helper()
	if got, err := say(c, line); err != nil || got != want {
		t.Fatalf("%q gave %q %v, want %q", line, got, err, want)
	}
}

func closed(t *testing.T, c net.Conn) {
	t.Helper()
	if _, err := c.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("still open: %v", err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

func tcp(id string, port int, target string) forward.Forward {
	return forward.Forward{ID: id, Port: port, Mode: forward.TCP, Target: target}
}

func apply(t *testing.T, h *host, fs ...forward.Forward) {
	t.Helper()
	if err := h.Apply(forward.Table{Forwards: fs}); err != nil {
		t.Fatal(err)
	}
}

// Ten forwards change while connections run through each: only the changed
// ones are touched.
func TestChangesTouchOnlyWhatChanged(t *testing.T) {
	a, b, h := container(t, "a"), container(t, "b"), newHost(t, "")
	fs := []forward.Forward{}
	for i := range 10 {
		fs = append(fs, tcp(fmt.Sprint("f", i), 1000+i, a))
	}
	apply(t, h, fs...)
	open := []net.Conn{}
	for i := range 10 {
		c := h.dial(t, 1000+i)
		says(t, c, "one", "a one")
		open = append(open, c)
	}
	fs[3].Target = b // another container
	began := time.Now()
	apply(t, h, append(fs[:7:7], fs[8:]...)...) // and f7 is gone
	says(t, h.dial(t, 1003), "new", "b new")
	if d := time.Since(began); d > time.Second {
		t.Fatalf("the new target took %s", d)
	}
	for i, c := range open {
		if i == 7 {
			closed(t, c)
			continue
		}
		says(t, c, "two", "a two") // f3's too stays where it was
	}
	if _, err := net.DialTimeout("tcp", h.addr(1007), time.Second); err == nil {
		t.Fatal("the removed forward still listens")
	}
	for n, made := range h.made {
		if made != 1 {
			t.Fatalf("port %d was opened %d times", n, made)
		}
	}
	for _, s := range h.States() {
		if want := map[string]int{"f3": 2}[s.ID]; s.State != forward.Listening || s.Connections != max(want, 1) {
			t.Fatalf("%+v", s)
		}
	}
}

// Two names on one port reach two containers, undecrypted; a name nobody
// has, none, something else than TLS and a client that says nothing do not.
func TestTLSByName(t *testing.T) {
	cert := selfSigned(t)
	box := func(name string) string {
		ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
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
				go func() { defer c.Close(); fmt.Fprint(c, name) }()
			}
		}()
		return ln.Addr().String()
	}
	h := newHost(t, "")
	named := func(id, name, target string) forward.Forward {
		return forward.Forward{ID: id, Port: 993, Mode: forward.TLSName, ServerName: name, Target: target, MaxConnections: 1}
	}
	apply(t, h, named("1", "mail.one.test", box("one")), named("2", "Mail.Two.Test.", box("two")))
	get := func(name string) (string, error) {
		c, err := tls.Dial("tcp", h.addr(993), &tls.Config{ServerName: name, InsecureSkipVerify: true})
		if err != nil {
			return "", err
		}
		defer c.Close()
		b, err := io.ReadAll(c)
		return string(b), err
	}
	silent := h.dial(t, 993) // says nothing, and holds nobody's slot
	half := h.dial(t, 993)
	_, _ = half.Write([]byte{22, 3, 1, 2, 0, 1})
	for name, want := range map[string]string{"mail.one.test": "one", "MAIL.two.test": "two"} {
		if got, err := get(name); err != nil || got != want {
			t.Fatalf("%s gave %q %v", name, got, err)
		}
	}
	for _, name := range []string{"mail.three.test", ""} {
		if got, err := get(name); err == nil {
			t.Fatalf("%q reached %q", name, got)
		}
	}
	plain := h.dial(t, 993)
	fmt.Fprint(plain, "GET / HTTP/1.1\r\n\r\n")
	closed(t, plain)
	closed(t, silent)
	closed(t, half)
}

func TestProxyHeader(t *testing.T) {
	h := newHost(t, "")
	f := tcp("smtp", 25, container(t, "a"))
	f.ProxyHeader = true
	apply(t, h, f)
	c := h.dial(t, 25)
	from, to := c.LocalAddr().(*net.TCPAddr).Port, c.RemoteAddr().(*net.TCPAddr).Port
	r := bufio.NewReader(c)
	fmt.Fprintln(c, "hi")
	first, _ := r.ReadString('\n')
	if want := fmt.Sprintf("a PROXY TCP4 127.0.0.1 127.0.0.1 %d %d\r\n", from, to); first != want {
		t.Fatalf("%q, want %q", first, want)
	}
	if next, _ := r.ReadString('\n'); next != "a hi\n" {
		t.Fatalf("%q", next)
	}
	// One side done is told to the other, which still answers
	_ = c.(*net.TCPConn).CloseWrite()
	if rest, err := io.ReadAll(r); err != nil || string(rest) != "a bye" {
		t.Fatalf("%q %v", rest, err)
	}
	eventually(t, "the connection is still counted", func() bool { return h.States()[0].Connections == 0 })
}

func TestWhoMayConnect(t *testing.T) {
	h := newHost(t, "")
	f := tcp("db", 5432, container(t, "a"))
	f.MaxPerAddress = 2
	apply(t, h, f)
	one, two := h.dial(t, 5432), h.dial(t, 5432)
	says(t, one, "x", "a x")
	says(t, two, "x", "a x")
	closed(t, h.dial(t, 5432))
	_ = two.Close()
	eventually(t, "a closed connection still counts", func() bool { return h.States()[0].Connections == 1 })
	says(t, h.dial(t, 5432), "x", "a x")
	f.AllowFrom = []string{"10.99.0.0/24"} // not us any more
	apply(t, h, f)
	closed(t, one)
	closed(t, h.dial(t, 5432))
	f.AllowFrom = []string{"10.99.0.0/24", "127.0.0.1"}
	apply(t, h, f)
	says(t, h.dial(t, 5432), "x", "a x")
}

func TestWhatFails(t *testing.T) {
	h := newHost(t, "")
	h.used[443] = true
	gone, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = gone.Close()
	apply(t, h, tcp("web", 443, container(t, "a")), tcp("down", 995, gone.Addr().String()), tcp("none", 110, ""))
	closed(t, h.dial(t, 995))
	closed(t, h.dial(t, 110))
	eventually(t, "the container's silence is not told", func() bool { return strings.Contains(h.States()[1].Message, "did not answer") })
	s := h.States()
	if s[0].State != forward.Failed || !strings.Contains(s[0].Message, "already used") || s[1].State != forward.Listening || !strings.Contains(s[2].Message, "no address") {
		t.Fatalf("%+v", s)
	}
	// Free again, it is opened with the next change, or by Run
	h.mu.Lock()
	h.used[443] = false
	h.mu.Unlock()
	apply(t, h, tcp("web", 443, container(t, "a")))
	says(t, h.dial(t, 443), "x", "a x")
}

func TestCheck(t *testing.T) {
	name := func(id, n string) forward.Forward {
		return forward.Forward{ID: id, Port: 993, Mode: forward.TLSName, ServerName: n}
	}
	for want, fs := range map[string][]forward.Forward{
		"":                      {tcp("a", 1, "10.0.0.1:1"), tcp("b", 2, ""), name("c", "x.test"), name("d", "y.test")},
		"already forward a":     {tcp("a", 1, ""), tcp("b", 1, "")},
		"already forward c":     {name("c", "x.test"), tcp("b", 993, "")},
		"already forward b":     {tcp("b", 993, ""), name("c", "x.test")},
		"is already forward c":  {name("c", "x.test"), name("d", "X.test.")},
		"is not a port":         {tcp("a", 70000, "")},
		"id of its own":         {tcp("a", 1, ""), tcp("a", 2, "")},
		"not an address":        {tcp("a", 1, "container:993")},
		"no mode":               {{ID: "a", Port: 1, Mode: "udp"}},
		"needs the server name": {name("a", " ")},
		"is not a network":      {{ID: "a", Port: 1, Mode: forward.TCP, AllowFrom: []string{"vpn"}}},
	} {
		err := forward.Table{Forwards: fs}.Check()
		if (want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	h := newHost(t, "")
	apply(t, h, tcp("a", 1, container(t, "a")))
	if err := h.Apply(forward.Table{Forwards: []forward.Forward{tcp("a", 1, ""), tcp("b", 1, "")}}); err == nil {
		t.Fatal("a wrong table was applied")
	}
	says(t, h.dial(t, 1), "x", "a x") // the one before goes on
}

// The table comes over the socket and is there after a restart, when
// nobody hands it one.
func TestSocketAndRestart(t *testing.T) {
	dir := t.TempDir()
	file, socket := filepath.Join(dir, "forwards.json"), filepath.Join(dir, "s")
	ctx, stop := context.WithCancel(context.Background())
	first := newHost(t, file)
	served := make(chan error, 1)
	go func() { served <- first.Serve(ctx, socket) }()
	table := forward.Table{Forwards: []forward.Forward{tcp("a", 25, container(t, "a"))}}
	eventually(t, "no socket", func() bool { _, err := os.Stat(socket); return err == nil })
	if i, _ := os.Stat(socket); i.Mode().Perm() != 0o600 {
		t.Fatalf("anyone may set the table: %v", i.Mode())
	}
	if s, err := forward.Set(ctx, socket, table); err != nil || len(s) != 1 || s[0].State != forward.Listening {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := forward.Set(ctx, socket, forward.Table{Forwards: []forward.Forward{{ID: "x"}}}); err == nil {
		t.Fatal("a wrong table was taken")
	}
	says(t, first.dial(t, 25), "x", "a x")
	stop()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	first.Close()

	next := newHost(t, file)
	if err := next.Start(); err != nil {
		t.Fatal(err)
	}
	says(t, next.dial(t, 25), "x", "a x")
}
