package mailfront

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// guard counts who is connected and what they sent, all listeners together.
type guard struct {
	l     Limits
	mu    sync.Mutex
	all   int
	open  map[netip.Addr]int
	hour  time.Time
	mails map[netip.Addr]int
}

func newGuard(l Limits) *guard {
	return &guard{l: l, open: map[netip.Addr]int{}, mails: map[netip.Addr]int{}}
}

func (g *guard) enter(a netip.Addr) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.all >= g.l.Connections || g.open[a] >= g.l.PerAddress {
		return false
	}
	g.all++
	g.open[a]++
	return true
}

func (g *guard) leave(a netip.Addr) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.all--
	if g.open[a]--; g.open[a] <= 0 {
		delete(g.open, a)
	}
}

// mail counts a message from an address, and says whether it may send it.
func (g *guard) mail(a netip.Addr) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if now := time.Now(); now.Sub(g.hour) >= time.Hour {
		g.hour, g.mails = now, map[netip.Addr]int{}
	}
	g.mails[a]++
	return g.mails[a] <= g.l.MessagesPerHour
}

// guarded are the connections let in, with the address each is really from.
type guarded struct {
	net.Listener
	in   chan net.Conn
	fail chan error
}

func (g *guard) listen(ctx context.Context, l net.Listener, proxies []netip.Prefix) net.Listener {
	out := &guarded{Listener: l, in: make(chan net.Conn), fail: make(chan error, 1)}
	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	go func() {
		defer stop()
		for {
			c, err := l.Accept()
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() || errors.Is(err, syscall.EMFILE) {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			if err != nil {
				out.fail <- err
				return
			}
			go func() {
				from := ip(c)
				for _, p := range proxies {
					if !p.Contains(from) {
						continue
					}
					real, err := proxied(c)
					if err != nil {
						_ = c.Close()
						return
					}
					c = named{c, real}
					break
				}
				a := ip(c)
				if !g.enter(a) {
					_ = c.Close()
					return
				}
				gone := sync.OnceFunc(func() { g.leave(a) })
				select {
				case out.in <- counted{c, gone}:
				case <-ctx.Done():
					gone()
					_ = c.Close()
				}
			}()
		}
	}()
	return out
}

func (l *guarded) Accept() (net.Conn, error) {
	select {
	case c := <-l.in:
		return c, nil
	case err := <-l.fail:
		l.fail <- err
		return nil, err
	}
}

type named struct {
	net.Conn
	from net.Addr
}

func (c named) RemoteAddr() net.Addr { return c.from }

type counted struct {
	net.Conn
	gone func()
}

func (c counted) Close() error { c.gone(); return c.Conn.Close() }

// proxied reads the PROXY protocol's first line, byte by byte so that what
// follows it stays, and gives whom the connection is for.
func proxied(c net.Conn) (net.Addr, error) {
	bad := errors.New("not a PROXY header")
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	defer func() { _ = c.SetReadDeadline(time.Time{}) }()
	line, b := []byte{}, make([]byte, 1)
	for !bytes.HasSuffix(line, []byte("\r\n")) {
		if len(line) > 107 {
			return nil, bad
		}
		if _, err := c.Read(b); err != nil {
			return nil, err
		}
		line = append(line, b[0])
	}
	f := strings.Fields(string(line))
	if len(f) != 6 || f[0] != "PROXY" || f[1] != "TCP4" && f[1] != "TCP6" {
		return nil, bad
	}
	a, err := netip.ParseAddr(f[2])
	port, perr := strconv.ParseUint(f[4], 10, 16)
	if err != nil || perr != nil {
		return nil, bad
	}
	return net.TCPAddrFromAddrPort(netip.AddrPortFrom(a, uint16(port))), nil
}
