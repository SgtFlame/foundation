// Package wire is how the mail server that faces the internet (axiomd
// mail, forge 23h, documentation/MailService.md) speaks to Axiom: only over
// NATS, in the control account, as a user that may do nothing else
// (Permissions). It asks whether an address receives, and opens sessions: a
// session is a stream of bytes both ways, begun for a message to deliver
// or, after a mailbox's name and password, for IMAP, POP3 or sending. The
// server keeps nothing, and Axiom's side (Backend, in mailservice) decides
// everything.
//
// Each piece of a session is a request the other end answers once it was
// taken in, so nothing is lost unnoticed: an end that is gone, or a piece
// that is not answered, ends the session at both ends.
package wire

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/natsauth"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/nats-io/nats.go"
)

var log = logging.In("mail").Tags("front")

// The subjects, all in the control account.
const (
	askRecipient = "ctl.mail.ask.recipient"
	askOpen      = "ctl.mail.ask.open"
	session      = "ctl.mail.s." // <id>.in towards Axiom, <id>.out towards the server
	queue        = "ctl.mail"
	// InboxPrefix is where the server's answers come: its user may not
	// listen to anybody else's.
	InboxPrefix = "ctl.mail.r"
)

// Permissions are the mail server's own user's.
var Permissions = natsauth.Permissions{
	Pub:       []string{"ctl.mail.ask.*", session + "*.in"},
	Sub:       []string{session + "*.out", InboxPrefix + ".>"},
	Responses: true,
}

// The kinds of session.
const (
	Deliver = "deliver" // one message that arrived, for people here
	IMAP    = "imap"
	POP3    = "pop3"
	Submit  = "submit" // messages a signed-in person sends
)

// The codes a refusal has. Everything but Later and Full holds for ever.
const (
	Unknown = "unknown" // no such mailbox
	Full    = "full"    // no room in it now
	Denied  = "denied"  // the name or the password is wrong
	Locked  = "locked"  // too many wrong ones: not now
	Later   = "later"   // not now
	Refused = "refused" // never
)

// Refusal is Axiom's no, in words the other end may read.
type Refusal struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (r *Refusal) Error() string { return r.Message }

// Refuse is a no.
func Refuse(code, format string, a ...any) error { return &Refusal{code, fmt.Sprintf(format, a...)} }

// Code is a refusal's code; what is not a refusal is to be tried later.
func Code(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Code
	}
	return Later
}

// Opening asks for a session. Name and Password are a mailbox's, for every
// kind but Deliver; IP is where the person's program is.
type Opening struct {
	Kind     string `json:"kind"`
	Name     string `json:"name,omitempty"`
	Password string `json:"password,omitempty"`
	IP       string `json:"ip,omitempty"`
}

// Envelope goes before a message in a Deliver or Submit session.
type Envelope struct {
	From string   `json:"from"`
	To   []string `json:"to"`
	// Key is the same when the same message is sent again.
	Key string `json:"key,omitempty"`
	// Junk files it there: its domain says it is not from it.
	Junk bool `json:"junk,omitempty"`
}

// Handler has a session until it returns; conn is closed then.
type Handler func(ctx context.Context, conn net.Conn)

// Backend is Axiom's side. An error that is no *Refusal means later.
type Backend interface {
	// Recipient says whether mail to an address is taken: nil, or why not.
	Recipient(ctx context.Context, address string) error
	// Open decides on a session.
	Open(ctx context.Context, o Opening) (Handler, error)
}

type reply struct {
	OK      bool   `json:"ok"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

func replyOf(ctx context.Context, err error) reply {
	if err == nil {
		return reply{OK: true}
	}
	var r *Refusal
	if errors.As(err, &r) {
		return reply{Code: r.Code, Message: r.Message}
	}
	log.Error(ctx, err, "the mail server was told to try again")
	return reply{Code: Later, Message: "Axiom is not ready: try again later"}
}

func (r reply) err() error {
	if r.OK {
		return nil
	}
	return &Refusal{r.Code, r.Message}
}

var idToken = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Limits of one process of Axiom.
const (
	mostSessions = 1000
	mostAsked    = 32 // openings and questions worked on at once
)

// Serve answers the mail server until ctx ends, sharing the work with
// Axiom's other processes. A session stays with the process that took it.
func Serve(ctx context.Context, nc *nats.Conn, b Backend) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	asked, open := make(chan struct{}, mostAsked), make(chan struct{}, mostSessions)
	answer := func(subject string, do func(m *nats.Msg) error) (*nats.Subscription, error) {
		return nc.QueueSubscribe(subject, queue, func(m *nats.Msg) {
			asked <- struct{}{}
			go func() {
				defer func() { <-asked }()
				raw, _ := json.Marshal(replyOf(ctx, do(m)))
				_ = m.Respond(raw)
			}()
		})
	}
	var running sync.WaitGroup
	defer running.Wait()
	defer stop()
	s1, err := answer(askRecipient, func(m *nats.Msg) error {
		ctx, done := context.WithTimeout(ctx, 20*time.Second)
		defer done()
		return b.Recipient(ctx, string(m.Data))
	})
	if err != nil {
		return log.Wrap(err)
	}
	defer s1.Unsubscribe()
	s2, err := answer(askOpen, func(m *nats.Msg) error {
		id := m.Header.Get("Id")
		var o Opening
		if !idToken.MatchString(id) || json.Unmarshal(m.Data, &o) != nil {
			return Refuse(Refused, "not a session")
		}
		select {
		case open <- struct{}{}:
		default:
			return Refuse(Later, "too many sessions: try again later")
		}
		asking, done := context.WithTimeout(ctx, 20*time.Second)
		h, err := b.Open(asking, o)
		done()
		if err != nil {
			<-open
			return err
		}
		conn, err := join(nc, session+id+".in", session+id+".out")
		if err != nil {
			<-open
			return err
		}
		running.Add(1)
		go func() {
			defer running.Done()
			defer func() { <-open }()
			defer conn.Close()
			ctx, done := context.WithCancel(ctx)
			defer done()
			go func() { <-ctx.Done(); _ = conn.Close() }()
			h(ctx, conn)
		}()
		return nil
	})
	if err != nil {
		return log.Wrap(err)
	}
	defer s2.Unsubscribe()
	<-ctx.Done()
	return nil
}

// Client is the mail server's side.
type Client struct{ NC *nats.Conn }

func (c Client) ask(ctx context.Context, m *nats.Msg) error {
	ctx, done := context.WithTimeout(ctx, 30*time.Second)
	defer done()
	res, err := c.NC.RequestMsgWithContext(ctx, m)
	if err != nil {
		return Refuse(Later, "Axiom does not answer: try again later")
	}
	var r reply
	if json.Unmarshal(res.Data, &r) != nil {
		return Refuse(Later, "Axiom does not answer: try again later")
	}
	return r.err()
}

// Recipient says whether mail to an address is taken: nil, or a *Refusal.
func (c Client) Recipient(ctx context.Context, address string) error {
	return c.ask(ctx, &nats.Msg{Subject: askRecipient, Data: []byte(address)})
}

// Open begins a session, or gives a *Refusal.
func (c Client) Open(ctx context.Context, o Opening) (net.Conn, error) {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	// Listening first: Axiom may speak first
	conn, err := join(c.NC, session+id+".out", session+id+".in")
	if err != nil {
		return nil, Refuse(Later, "Axiom does not answer: try again later")
	}
	raw, _ := json.Marshal(o)
	if err := c.ask(ctx, &nats.Msg{Subject: askOpen, Header: nats.Header{"Id": {id}}, Data: raw}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

// Deliver hands over a message that arrived.
func (c Client) Deliver(ctx context.Context, e Envelope, raw []byte) error {
	conn, err := c.Open(ctx, Opening{Kind: Deliver})
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	return Send(conn, e, raw)
}

const mostEnvelope = 1 << 20

// Send writes a message into a Deliver or Submit session and reads whether
// it was taken.
func Send(conn net.Conn, e Envelope, raw []byte) error {
	lost := Refuse(Later, "Axiom stopped answering: try again later")
	head, _ := json.Marshal(e)
	_ = conn.SetDeadline(time.Now().Add(5 * time.Minute))
	defer func() { _ = conn.SetDeadline(time.Time{}) }()
	sizes := binary.BigEndian.AppendUint32(nil, uint32(len(head)))
	sizes = binary.BigEndian.AppendUint32(sizes, uint32(len(raw)))
	for _, b := range [][]byte{append(sizes, head...), raw} {
		if _, err := conn.Write(b); err != nil {
			return lost
		}
	}
	n := make([]byte, 4)
	if _, err := io.ReadFull(conn, n); err != nil {
		return lost
	}
	out := make([]byte, min(binary.BigEndian.Uint32(n), 64<<10))
	var r reply
	if _, err := io.ReadFull(conn, out); err != nil || json.Unmarshal(out, &r) != nil {
		return lost
	}
	return r.err()
}

// Receive reads a message Send wrote, of at most most bytes. The error is
// io.EOF once the session is over.
func Receive(conn net.Conn, most int) (Envelope, []byte, error) {
	var e Envelope
	sizes := make([]byte, 8)
	if _, err := io.ReadFull(conn, sizes); err != nil {
		return e, nil, err
	}
	h, n := binary.BigEndian.Uint32(sizes), binary.BigEndian.Uint32(sizes[4:])
	if h > mostEnvelope || uint64(n) > uint64(most) {
		return e, nil, errors.New("the message is too large")
	}
	head := make([]byte, h)
	if _, err := io.ReadFull(conn, head); err != nil {
		return e, nil, err
	}
	if err := json.Unmarshal(head, &e); err != nil {
		return e, nil, err
	}
	raw := make([]byte, n)
	_, err := io.ReadFull(conn, raw)
	return e, raw, err
}

// Answer tells Send what became of its message.
func Answer(ctx context.Context, conn net.Conn, err error) error {
	raw, _ := json.Marshal(replyOf(ctx, err))
	_, werr := conn.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(raw))), raw...))
	return werr
}
