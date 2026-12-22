package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/controlplane/natsauth"
	"github.com/nats-io/nats.go/jetstream"
)

// events reads a request's events from CTL with a connection of its own.
func (e *env) events(t *testing.T, request string) []string {
	t.Helper()
	nc, err := e.s.Conn(natsauth.Control, "reader", natsauth.Everything)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, _ := jetstream.New(nc)
	st, err := js.Stream(context.Background(), ctl.StreamName)
	if err != nil {
		return nil // not back yet
	}
	info, err := st.Info(context.Background())
	if err != nil {
		return nil
	}
	var out []string
	for seq := info.State.FirstSeq; seq <= info.State.LastSeq; seq++ {
		m, err := st.GetMsg(context.Background(), seq)
		if err != nil {
			continue
		}
		var ev ctl.Event
		_ = json.Unmarshal(m.Data, &ev)
		if ev.Request == request {
			out = append(out, ev.Kind+" "+ev.Message)
		}
	}
	return out
}

// TestEventsOutliveNats (forge 23d-7c): what a request's work says while
// NATS is stopped, as a backup stops it, is not waited for, and arrives in
// order once NATS is back, with the outcome; a daemon stopped before that
// tells the outcome on restart without doing the work again.
func TestEventsOutliveNats(t *testing.T) {
	OutboxRetry = 50 * time.Millisecond
	e := setup(t)
	h1 := ctl.Target{Kind: ctl.KindHost, ID: "h1"}
	c := e.enrolled(t, h1)
	said, stopped := make(chan struct{}), make(chan struct{})
	ran := 0
	start := func() context.CancelFunc {
		ctx, cancel := context.WithCancel(context.Background())
		d := &Daemon{Config: c, Beat: 200 * time.Millisecond, Handlers: map[string]Handler{"slow": func(_ context.Context, _ ctl.Request, progress func(string)) error {
			ran++
			progress("before")
			<-stopped
			began := time.Now()
			progress("stopped")
			progress("copied")
			if time.Since(began) > time.Second {
				t.Error("the work waited for NATS")
			}
			close(said)
			return nil
		}}}
		if err := d.Connect(nil); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { _ = d.Run(ctx); close(done) }()
		return func() { cancel(); <-done; d.Control().NC.Close() }
	}
	want := []string{"accepted ", "progress before", "progress stopped", "progress copied", "done slow done"}
	stop := start()
	send := func(id string) {
		t.Helper()
		until(t, "the request is taken", func() bool {
			rep, err := e.ctl.Send(context.Background(), h1, ctl.Request{ID: id, Verb: "slow"})
			return err == nil && rep.Accepted
		})
	}
	send("one")
	until(t, "it says it started", func() bool { return len(e.events(t, "one")) == 2 })
	e.s.While(func() { close(stopped); <-said })
	until(t, "everything arrives in order", func() bool { return slices.Equal(e.events(t, "one"), want) })

	// The daemon stops while NATS is away: the outcome is told on restart
	nc, err := e.s.Conn(natsauth.Control, "serve2", natsauth.Everything) // the first one does not reconnect
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, _ := jetstream.New(nc)
	e.ctl = &ctl.Control{NC: nc, JS: js}
	said, stopped = make(chan struct{}), make(chan struct{})
	send("two")
	until(t, "it says it started", func() bool { return len(e.events(t, "two")) == 2 })
	e.s.While(func() {
		close(stopped)
		<-said
		until(t, "the outcome is kept", func() bool {
			raw, _ := os.ReadFile(filepath.Join(c.State, "pending", "two.json"))
			var p pendingRequest
			return json.Unmarshal(raw, &p) == nil && p.Outcome == ctl.EventDone
		})
		stop()
	})
	stop = start()
	defer func() { stop() }()
	until(t, "the outcome is told", func() bool {
		ev := e.events(t, "two")
		return len(ev) > 0 && ev[len(ev)-1] == "done slow done"
	})
	if ran != 2 {
		t.Fatalf("the work ran %d times, want 2", ran)
	}
}

// TestBackupFacts (forge 23d-7c): the report as the host keeps it, with the
// timer's next time, asked again only when it passed or the report changed.
func TestBackupFacts(t *testing.T) {
	old := BackupReportFile
	defer func() { BackupReportFile = old }()
	BackupReportFile = filepath.Join(t.TempDir(), "report.json")
	asked, next := 0, time.Now().Add(time.Hour).Truncate(time.Second)
	b := Backups{Next: func(context.Context) time.Time { asked++; return next }}
	if f := b.Facts(context.Background()); f != nil {
		t.Fatalf("a host without backups reports %v", f)
	}
	_ = os.WriteFile(BackupReportFile, []byte(`{"account":"axiombackup","backups":[]}`), 0o600)
	for range 3 {
		if f := b.Facts(context.Background()); f["account"] != "axiombackup" || f["nextAt"] != next.UTC().Format(time.RFC3339) {
			t.Fatalf("facts: %v", f)
		}
	}
	if asked != 1 {
		t.Fatalf("systemd was asked %d times", asked)
	}
	_ = os.Chtimes(BackupReportFile, time.Now(), time.Now().Add(time.Minute))
	b.Facts(context.Background())
	if asked != 2 {
		t.Fatal("a changed report did not ask again")
	}
	if got := parseElapse("@1766422620\n"); got.Unix() != 1766422620 {
		t.Fatalf("parseElapse: %v", got)
	}
	if !parseElapse("\n").IsZero() || !parseElapse("n/a").IsZero() {
		t.Fatal("no next time is a time")
	}
}
