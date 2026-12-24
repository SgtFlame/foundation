package pop3store_test

import (
	"bufio"
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/mailstore"
	"github.com/SgtFlame/foundation/backend/features/mailstore/pop3store"
	"github.com/nats-io/nats.go/jetstream"
)

// A session lists, reads and deletes; what was deleted goes to Trash only
// when it ends properly.
func TestSession(t *testing.T) {
	ctx, srv := context.Background(), natsd.StartTest(t)
	st := mailstore.New(func(context.Context, uint64) (jetstream.JetStream, error) { return srv.JS(), nil })
	a, err := st.Account(ctx, 1, "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"Subject: One\r\n\r\n.dot\r\ntwo\r\nthree\r\n", "Subject: Two\r\n\r\nhello"} {
		if _, _, err := a.Append(ctx, "INBOX", []byte(m), nil, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	talk := func(lines ...string) string {
		c, s := net.Pipe()
		go func() { _ = pop3store.Serve(ctx, s, a); _ = s.Close() }()
		go func() { _, _ = c.Write([]byte(strings.Join(lines, "\r\n") + "\r\n")) }()
		out, r := "", bufio.NewReader(c)
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		for want := len(lines); ; {
			l, err := r.ReadString('\n')
			if out += strings.TrimSuffix(l, "\r\n") + "|"; err != nil {
				return strings.TrimSuffix(out, "|")
			}
			if strings.HasPrefix(l, "+OK") || strings.HasPrefix(l, "-ERR") {
				if want--; want == 0 && lines[len(lines)-1] == "DELE 1" {
					_ = c.Close() // breaks off
				}
			}
		}
	}
	for _, c := range []struct{ say, want string }{
		{"STAT|QUIT", "+OK 2 55|+OK|"},
		{"LIST|LIST 2|LIST 3|QUIT", "+OK|1 34|2 21|.|+OK 2 21|-ERR no such message|+OK|"},
		{"RETR 1|QUIT", "+OK 34 octets|Subject: One||..dot|two|three|.|+OK|"},
		{"RETR 2|QUIT", "+OK 21 octets|Subject: Two||hello|.|+OK|"},
		{"TOP 1 1|TOP 1 0|TOP 1|QUIT", "+OK 34 octets|Subject: One||..dot|.|+OK 34 octets|Subject: One||.|-ERR say how many lines|+OK|"},
		{"DELE 1|RSET|STAT|WHAT|QUIT", "+OK|+OK|+OK 2 55|-ERR this server does not know \"WHAT\"|+OK|"},
		{"DELE 1", "+OK|"},
		{"STAT|DELE 1|RETR 1|LIST|QUIT", "+OK 2 55|+OK|-ERR no such message|+OK|2 21|.|+OK|"},
		{"STAT|QUIT", "+OK 1 21|+OK|"},
	} {
		if got := talk(strings.Split(c.say, "|")...); got != c.want {
			t.Errorf("%s\n got %q\nwant %q", c.say, got, c.want)
		}
	}
	if m, _ := a.Messages(ctx, "Trash"); len(m) != 1 || m[0].Size != 34 {
		t.Fatalf("%+v", m)
	}
}
