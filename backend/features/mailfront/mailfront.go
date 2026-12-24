// Package mailfront is the mail server that faces the internet (axiomd
// mail, forge 23h, documentation/MailService.md): it receives mail on port
// 25, and people's phones and mail programs read and send through it over
// IMAP, POP3 and SMTP submission. It runs in a container of its own and
// keeps nothing: what arrives, and every password, goes to Axiom over NATS
// (wire), which decides.
//
// On port 25 it takes mail only for addresses Axiom says are here, asked
// before a message is sent, and never sends anything on: there is no way
// from that port to a session that sends.
package mailfront

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/mailfront/wire"
	"github.com/emersion/go-smtp"
)

var log = logging.In("mail").Tags("front")

// MaxMessage is the largest message taken: 25 MB.
const MaxMessage = 25 << 20

// Axiom is what decides, wire.Client but in tests.
type Axiom interface {
	Recipient(ctx context.Context, address string) error
	Open(ctx context.Context, o wire.Opening) (net.Conn, error)
	Deliver(ctx context.Context, e wire.Envelope, raw []byte) error
}

// Options configure a Server.
type Options struct {
	// Host is its name, which its certificate is for.
	Host  string
	Axiom Axiom
	// TLS has its certificate (Certificate).
	TLS *tls.Config
	// Resolver looks up the records senders are checked by.
	Resolver Resolver
	// Blocklist is a DNS blocklist, such as zen.spamhaus.org: mail from an
	// address on it goes to Junk. Empty asks none.
	Blocklist string
	// ProxyFrom are the addresses that say, by the PROXY protocol, whom they
	// connect for: the host that forwards the ports. They always must.
	ProxyFrom []netip.Prefix
	// Limits; zero values take defaults.
	Limits Limits
}

// Limits hold off whoever asks too much.
type Limits struct {
	Connections     int           // at once, all together (1000)
	PerAddress      int           // at once, of one address (30)
	MessagesPerHour int           // from one address on port 25 (500)
	Unknown         int           // addresses that are not here, a connection (10)
	Idle            time.Duration // a connection that says nothing (5 minutes; IMAP is given 35)
}

func (l Limits) filled() Limits {
	set := func(v *int, def int) {
		if *v == 0 {
			*v = def
		}
	}
	set(&l.Connections, 1000)
	set(&l.PerAddress, 30)
	set(&l.MessagesPerHour, 500)
	set(&l.Unknown, 10)
	if l.Idle == 0 {
		l.Idle = 5 * time.Minute
	}
	return l
}

// Server is the mail server; one serves any number of listeners.
type Server struct {
	o     Options
	guard *guard
}

// New makes a Server.
func New(o Options) *Server {
	o.Limits = o.Limits.filled()
	if o.Resolver == nil {
		o.Resolver = net.DefaultResolver
	}
	return &Server{o: o, guard: newGuard(o.Limits)}
}

// The services, by the port each is for.
const (
	SMTP       = "smtp"        // 25: mail from other mail servers
	Submission = "submission"  // 587: people's programs, with STARTTLS
	Submits    = "submissions" // 465: the same over TLS
	IMAPS      = "imaps"       // 993
	POP3S      = "pop3s"       // 995
)

// Ports are the services' usual ports.
var Ports = map[string]int{SMTP: 25, Submission: 587, Submits: 465, IMAPS: 993, POP3S: 995}

// Serve answers one service on l until ctx ends.
func (s *Server) Serve(ctx context.Context, service string, l net.Listener) error {
	in := s.guard.listen(ctx, l, s.o.ProxyFrom)
	switch service {
	case SMTP, Submission, Submits:
		srv := smtp.NewServer(smtp.BackendFunc(func(c *smtp.Conn) (smtp.Session, error) {
			// A message half taken in when the server stops is finished
			ctx := context.WithoutCancel(ctx)
			if service == SMTP {
				return s.receive(ctx, c), nil
			}
			return s.submission(ctx, c), nil
		}))
		srv.Domain, srv.TLSConfig = s.o.Host, s.o.TLS
		srv.MaxRecipients, srv.MaxMessageBytes = 100, MaxMessage
		srv.ReadTimeout, srv.WriteTimeout = s.o.Limits.Idle, s.o.Limits.Idle
		srv.ErrorLog = quiet{}
		if service == Submits {
			in = tls.NewListener(in, s.o.TLS)
		}
		err := srv.Serve(in)
		if ctx.Err() == nil {
			return err
		}
		// What is being taken in has a moment to end
		last, done := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer done()
		_ = srv.Shutdown(last)
		_ = srv.Close()
		return nil
	case IMAPS, POP3S:
		talk := s.imap
		if service == POP3S {
			talk = s.pop3
		}
		in = tls.NewListener(in, s.o.TLS)
		for {
			c, err := in.Accept()
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
			go func() {
				defer c.Close()
				stop := context.AfterFunc(ctx, func() { _ = c.Close() })
				defer stop()
				talk(ctx, c)
			}()
		}
	}
	return errors.New("there is no mail service " + service)
}

// quiet drops the SMTP library's remarks: on port 25 they are strangers'
// broken connections.
type quiet struct{}

func (quiet) Printf(string, ...any) {}
func (quiet) Println(...any)        {}

// ip is whom a connection is from.
func ip(c net.Conn) netip.Addr {
	a, _ := netip.ParseAddrPort(c.RemoteAddr().String())
	return a.Addr().Unmap()
}

// Certificate is a TLS configuration whose certificate is read again when
// its files change, so that a renewed one needs no restart.
func Certificate(cert, key string) (*tls.Config, error) {
	c := &certificates{cert: cert, key: key, now: time.Now}
	if _, err := c.get(); err != nil {
		return nil, err
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return c.get() }}, nil
}

type certificates struct {
	cert, key    string
	now          func() time.Time
	mu           sync.Mutex
	have         *tls.Certificate
	read, looked time.Time
}

func (c *certificates) get() (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.have != nil && c.now().Sub(c.looked) < 10*time.Second {
		return c.have, nil
	}
	c.looked = c.now()
	st, err := os.Stat(c.cert)
	if err == nil && (c.have == nil || !st.ModTime().Equal(c.read)) {
		var next tls.Certificate
		if next, err = tls.LoadX509KeyPair(c.cert, c.key); err == nil {
			c.have, c.read = &next, st.ModTime()
		}
	}
	if c.have == nil {
		return nil, err
	}
	return c.have, nil // the old one, while a new one is half written
}

// splice passes bytes both ways until either end is done, or the person's
// says nothing for idle.
func splice(client net.Conn, from io.Reader, axiom net.Conn, idle time.Duration) {
	go func() {
		defer client.Close()
		defer axiom.Close()
		buf := make([]byte, 32<<10)
		for {
			n, err := axiom.Read(buf)
			if n > 0 {
				_ = client.SetWriteDeadline(time.Now().Add(5 * time.Minute))
				if _, err := client.Write(buf[:n]); err != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	defer axiom.Close()
	buf := make([]byte, 32<<10)
	for {
		_ = client.SetReadDeadline(time.Now().Add(idle))
		n, err := from.Read(buf)
		if n > 0 {
			if _, err := axiom.Write(buf[:n]); err != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
