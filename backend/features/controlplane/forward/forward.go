package forward

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"
)

const (
	dialFor = 5 * time.Second
	// helloFor is how long a client has to say which name it wants, and
	// waiting how many may be doing so on a port at once.
	helloFor = 5 * time.Second
	waiting  = 512
	again    = 5 * time.Second
)

// Forwarder runs a table.
type Forwarder struct {
	// File is where the table is kept; none keeps nothing.
	File string
	// Listen opens a port (tests: other addresses).
	Listen func(port int) (net.Listener, error)

	apply  sync.Mutex // one Apply at a time
	mu     sync.Mutex
	table  Table
	ports  map[int]*port
	routes map[string]*route
	closed bool
}

// port is a listener, or why there is none.
type port struct {
	number  int
	ln      net.Listener
	err     error
	waiting chan struct{} // a slot per client that has not said its name yet
}

// route is a forward as connections use it.
type route struct {
	Forward
	allow []netip.Prefix
	conns map[*link]bool
	per   map[netip.Addr]int
	last  string // what went wrong at the container last
}

// link is one connection being passed on.
type link struct {
	route *route
	from  netip.Addr
	in    net.Conn
	out   net.Conn
	ended bool
}

func (l *link) close() {
	l.ended = true
	_ = l.in.Close()
	if l.out != nil {
		_ = l.out.Close()
	}
}

func (f *Forwarder) listen(n int) (net.Listener, error) {
	if f.Listen != nil {
		return f.Listen(n)
	}
	return net.Listen("tcp", ":"+strconv.Itoa(n))
}

// Start applies the kept table.
func (f *Forwarder) Start() error {
	if f.File == "" {
		return nil
	}
	t, err := load(f.File)
	if err != nil {
		return fmt.Errorf("the kept table cannot be read: %w", err)
	}
	return f.use(t)
}

// Apply makes t what is forwarded, and keeps it. Only what differs is
// touched: a new target takes the next connections and leaves open ones
// where they are; a forward that is gone closes its connections.
func (f *Forwarder) Apply(t Table) error {
	if err := f.use(t); err != nil {
		return err
	}
	if f.File == "" {
		return nil
	}
	return keep(f.File, t)
}

func (f *Forwarder) use(t Table) error {
	if err := t.Check(); err != nil {
		return err
	}
	f.apply.Lock()
	defer f.apply.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return net.ErrClosed
	}
	if f.ports == nil {
		f.ports, f.routes = map[int]*port{}, map[string]*route{}
	}
	want, wantPorts := map[string]bool{}, map[int]bool{}
	for _, x := range t.Forwards {
		want[x.ID], wantPorts[x.Port] = true, true
		x.ServerName = Name(x.ServerName)
		allow := []netip.Prefix{}
		for _, n := range x.AllowFrom {
			p, _ := Network(n)
			allow = append(allow, p)
		}
		r := f.routes[x.ID]
		if r == nil {
			r = &route{conns: map[*link]bool{}, per: map[netip.Addr]int{}}
			f.routes[x.ID] = r
		}
		if r.Target != x.Target {
			r.last = ""
		}
		r.Forward, r.allow = x, allow
		// Who may no longer connect is not left connected
		for l := range r.conns {
			if !allowed(allow, l.from) {
				l.close()
			}
		}
	}
	for id, r := range f.routes {
		if !want[id] {
			for l := range r.conns {
				l.close()
			}
			delete(f.routes, id)
		}
	}
	for n, p := range f.ports {
		if !wantPorts[n] {
			if p.ln != nil {
				_ = p.ln.Close()
			}
			delete(f.ports, n)
		}
	}
	f.table = t
	for n := range wantPorts {
		if f.ports[n] == nil {
			f.ports[n] = &port{number: n, waiting: make(chan struct{}, waiting)}
		}
	}
	f.open()
	return nil
}

// open listens on the ports that do not yet; f.mu is held.
func (f *Forwarder) open() {
	for n, p := range f.ports {
		if p.ln != nil {
			continue
		}
		ln, err := f.listen(n)
		if err != nil {
			if p.err == nil {
				log.Warn(context.Background(), "port %d does not listen: %v", n, err)
			}
			p.err = err
			continue
		}
		p.ln, p.err = ln, nil
		go f.accept(p, ln)
	}
}

// Run tries ports that could not be opened again, until ctx ends; then it
// closes everything.
func (f *Forwarder) Run(ctx context.Context) {
	tick := time.NewTicker(again)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			f.Close()
			return
		case <-tick.C:
			f.mu.Lock()
			if !f.closed {
				f.open()
			}
			f.mu.Unlock()
		}
	}
}

// Close ends every listener and connection.
func (f *Forwarder) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	for _, p := range f.ports {
		if p.ln != nil {
			_ = p.ln.Close()
		}
	}
	for _, r := range f.routes {
		for l := range r.conns {
			l.close()
		}
	}
}

// States is how each forward of the table does, in its order.
func (f *Forwarder) States() []State {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []State{}
	for _, x := range f.table.Forwards {
		r, p := f.routes[x.ID], f.ports[x.Port]
		s := State{ID: x.ID, State: Listening, Message: r.last, Connections: len(r.conns)}
		if p.ln == nil {
			s.State, s.Message = Failed, why(x.Port, p.err)
		} else if x.Target == "" {
			s.Message = "its container has no address now"
		}
		out = append(out, s)
	}
	return out
}

func why(n int, err error) string {
	switch {
	case errors.Is(err, syscall.EADDRINUSE):
		return fmt.Sprintf("port %d is already used by another program on this machine", n)
	case errors.Is(err, syscall.EACCES):
		return fmt.Sprintf("the forwarder may not open port %d", n)
	case err != nil:
		return err.Error()
	}
	return ""
}

func (f *Forwarder) accept(p *port, ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(50 * time.Millisecond) // such as no file handles left
			continue
		}
		go f.serve(p, c)
	}
}

func allowed(list []netip.Prefix, a netip.Addr) bool {
	return len(list) == 0 || slices.ContainsFunc(list, func(p netip.Prefix) bool { return p.Contains(a) })
}

// on are the port's routes: the one of a TCP port, or those by name.
func (f *Forwarder) on(n int) []*route {
	out := []*route{}
	for _, r := range f.routes {
		if r.Port == n {
			out = append(out, r)
		}
	}
	return out
}

func (f *Forwarder) serve(p *port, c net.Conn) {
	remote, err := netip.ParseAddrPort(c.RemoteAddr().String())
	if err != nil {
		_ = c.Close()
		return
	}
	from := remote.Addr().Unmap().WithZone("")
	// Whom no forward of the port lets in is not listened to
	id, mode, may := "", "", false
	f.mu.Lock()
	for _, r := range f.on(p.number) {
		id, mode, may = r.ID, r.Mode, may || allowed(r.allow, from)
	}
	f.mu.Unlock()
	if !may {
		_ = c.Close()
		return
	}
	read := []byte(nil)
	if mode == TLSName {
		id = ""
		select {
		case p.waiting <- struct{}{}:
		default:
			_ = c.Close()
			return
		}
		var name string
		name, read = hello(c)
		<-p.waiting
		f.mu.Lock()
		for _, r := range f.on(p.number) {
			if name != "" && r.Mode == TLSName && r.ServerName == name {
				id = r.ID
			}
		}
		f.mu.Unlock()
	}
	l, target, header := f.take(id, from, c)
	if l == nil {
		_ = c.Close()
		return
	}
	defer f.leave(l)
	out, err := net.DialTimeout("tcp", target, dialFor)
	f.mu.Lock()
	if err != nil {
		l.route.last = "its container did not answer: " + reason(err)
		f.mu.Unlock()
		return
	}
	if l.route.Target == target {
		l.route.last = ""
	}
	if l.out = out; l.ended { // closed while it was dialled
		_ = out.Close()
		f.mu.Unlock()
		return
	}
	f.mu.Unlock()
	if header {
		read = append([]byte(proxyHeader(c)), read...)
	}
	if len(read) > 0 {
		if _, err := out.Write(read); err != nil {
			return
		}
	}
	pass(c, out)
}

func reason(err error) string {
	var oe *net.OpError
	if errors.As(err, &oe) {
		return oe.Err.Error()
	}
	return err.Error()
}

// take counts a connection to a forward, or refuses it.
func (f *Forwarder) take(id string, from netip.Addr, c net.Conn) (l *link, target string, header bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.routes[id]
	if r == nil || f.closed || r.Target == "" || !allowed(r.allow, from) || len(r.conns) >= or(r.MaxConnections, DefaultConnections) || r.per[from] >= or(r.MaxPerAddress, DefaultPerAddress) {
		return nil, "", false
	}
	l = &link{route: r, from: from, in: c}
	r.conns[l] = true
	r.per[from]++
	return l, r.Target, r.ProxyHeader
}

func or(n, def int) int {
	if n == 0 {
		return def
	}
	return n
}

func (f *Forwarder) leave(l *link) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l.close()
	delete(l.route.conns, l)
	if l.route.per[l.from]--; l.route.per[l.from] <= 0 {
		delete(l.route.per, l.from)
	}
}

// pass copies both ways until both ends are done; one that is done is told
// to the other, which may still answer.
func pass(a, b net.Conn) {
	var wg sync.WaitGroup
	one := func(to, from net.Conn) {
		_, err := io.Copy(to, from)
		if w, ok := to.(interface{ CloseWrite() error }); ok && err == nil {
			_ = w.CloseWrite()
			return
		}
		_ = to.Close()
		_ = from.Close()
	}
	wg.Go(func() { one(b, a) })
	wg.Go(func() { one(a, b) })
	wg.Wait()
}

// proxyHeader is the PROXY protocol's first version for a connection.
func proxyHeader(c net.Conn) string {
	src, _ := netip.ParseAddrPort(c.RemoteAddr().String())
	dst, _ := netip.ParseAddrPort(c.LocalAddr().String())
	s, d, family := src.Addr().Unmap().WithZone(""), dst.Addr().Unmap().WithZone(""), "TCP4"
	if !s.Is4() {
		family = "TCP6"
	}
	return fmt.Sprintf("PROXY %s %s %s %d %d\r\n", family, s, d, src.Port(), dst.Port())
}

var errRead = errors.New("read")

// recorder gives a TLS server the client's bytes and keeps them, and sends
// nothing back.
type recorder struct {
	net.Conn
	read []byte
}

func (r *recorder) Read(b []byte) (int, error) {
	n, err := r.Conn.Read(b)
	r.read = append(r.read, b[:n]...)
	return n, err
}
func (r *recorder) Write(b []byte) (int, error) { return len(b), nil }

// hello reads a TLS client's first message: the name it asks for, and the
// bytes read, which its server must still get.
func hello(c net.Conn) (name string, read []byte) {
	_ = c.SetReadDeadline(time.Now().Add(helloFor))
	r := &recorder{Conn: c}
	_ = tls.Server(r, &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		name = Name(h.ServerName)
		return nil, errRead
	}}).Handshake()
	_ = c.SetReadDeadline(time.Time{})
	return name, r.read
}
