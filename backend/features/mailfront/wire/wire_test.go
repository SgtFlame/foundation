package wire

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/natsauth"
	"github.com/nats-io/nats.go"
)

type backend struct {
	got  chan []byte
	fail error
}

func (b *backend) Recipient(_ context.Context, a string) error {
	switch a {
	case "maya@example.com":
		return nil
	case "broken@example.com":
		return errors.New("the database said something private")
	}
	return Refuse(Unknown, "there is no %s", a)
}

func (b *backend) Open(_ context.Context, o Opening) (Handler, error) {
	switch {
	case o.Kind == Deliver:
		return func(ctx context.Context, c net.Conn) {
			_, raw, err := Receive(c, 30<<20)
			if err == nil {
				b.got <- raw
				_ = Answer(ctx, c, b.fail)
			}
		}, nil
	case o.Password == "right":
		return func(_ context.Context, c net.Conn) { _, _ = io.Copy(c, c); b.got <- nil }, nil
	}
	return nil, Refuse(Denied, "wrong")
}

func connect(t *testing.T, s *natsauth.TestServer, p natsauth.Permissions, o ...nats.Option) *nats.Conn {
	t.Helper()
	u, err := s.D.Account("CTL").NewUser("mail", p, 0)
	if err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(t.TempDir(), "c")
	if err := os.WriteFile(f, u.Creds, 0o600); err != nil {
		t.Fatal(err)
	}
	nc, err := nats.Connect(s.URL, append(o, nats.UserCredentials(f), nats.CustomInboxPrefix(InboxPrefix))...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	return nc
}

// Questions, a large message and a session go through as the mail server's
// own user, which may do nothing else; a session ends at both ends.
func TestWire(t *testing.T) {
	s := natsauth.StartTestSecure(t)
	ctx, stop := context.WithCancel(context.Background())
	b := &backend{got: make(chan []byte, 4)}
	nc := connect(t, s, Permissions)
	c := Client{nc}
	if err := c.Recipient(ctx, "maya@example.com"); Code(err) != Later || err == nil {
		t.Fatalf("with nobody there: %v", err)
	}
	ended := make(chan error, 1)
	go func() { ended <- Serve(ctx, connect(t, s, natsauth.Everything), b) }()
	for i := 0; c.Recipient(ctx, "maya@example.com") != nil; i++ {
		if i > 50 {
			t.Fatal("never served")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := c.Recipient(ctx, "nobody@example.com"); Code(err) != Unknown {
		t.Fatal(err)
	}
	if err := c.Recipient(ctx, "broken@example.com"); Code(err) != Later || bytes.Contains([]byte(err.Error()), []byte("private")) {
		t.Fatal(err)
	}

	raw := make([]byte, 20<<20)
	_, _ = rand.Read(raw)
	if err := c.Deliver(ctx, Envelope{From: "a@b.c", To: []string{"maya@example.com"}}, raw); err != nil || !bytes.Equal(<-b.got, raw) {
		t.Fatal("the message is not what was sent", err)
	}
	b.fail = Refuse(Full, "no room")
	if err := c.Deliver(ctx, Envelope{}, []byte("x")); Code(err) != Full {
		t.Fatal(err)
	}
	<-b.got

	if _, err := c.Open(ctx, Opening{Kind: IMAP, Password: "wrong"}); Code(err) != Denied {
		t.Fatal(err)
	}
	conn, err := c.Open(ctx, Opening{Kind: IMAP, Password: "right"})
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"hello", "again"} {
		out := make([]byte, 5)
		if _, err := conn.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(conn, out); err != nil || string(out) != text {
			t.Fatal(string(out), err)
		}
	}
	_ = conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("no deadline: %v", err)
	}
	_ = conn.Close()
	select {
	case <-b.got:
	case <-time.After(5 * time.Second):
		t.Fatal("the other end was not told")
	}

	// Axiom stops: the open session ends, and a question is for later
	conn, err = c.Open(ctx, Opening{Kind: IMAP, Password: "right"})
	if err != nil {
		t.Fatal(err)
	}
	stop()
	if _, err := conn.Read(make([]byte, 1)); err == nil {
		t.Fatal("the session went on")
	}
	if err := <-ended; err != nil {
		t.Fatal(err)
	}

	// Its user may do no more
	denied := make(chan error, 4)
	nc2 := connect(t, s, Permissions, nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, err error) { denied <- err }))
	for _, try := range []func() error{
		func() error { return nc2.Publish("ctl.desired.x", nil) },
		func() error { _, err := nc2.SubscribeSync("_INBOX.>"); return err },
		func() error { _, err := nc2.SubscribeSync("ctl.>"); return err },
	} {
		_ = try()
		_ = nc2.Flush()
		select {
		case <-denied:
		case <-time.After(3 * time.Second):
			t.Fatal("it was allowed")
		}
	}
}

// An end that is gone without a word is noticed.
func TestGone(t *testing.T) {
	was := alive
	alive = 100 * time.Millisecond
	t.Cleanup(func() { time.Sleep(200 * time.Millisecond); alive = was })
	s := natsauth.StartTestSecure(t)
	a, b := connect(t, s, natsauth.Everything), connect(t, s, natsauth.Everything)
	one, err := join(a, "x.in", "x.out")
	if err != nil {
		t.Fatal(err)
	}
	two, err := join(b, "x.out", "x.in")
	if err != nil {
		t.Fatal(err)
	}
	defer two.Close()
	_ = a.Flush()
	_ = b.Flush()
	time.Sleep(500 * time.Millisecond)
	go func() { _, _ = one.Write([]byte("there")) }()
	if _, err := io.ReadFull(two, make([]byte, 5)); err != nil {
		t.Fatal(err)
	}
	b.Close()
	_ = one.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := one.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("not noticed: %v", err)
	}
}
