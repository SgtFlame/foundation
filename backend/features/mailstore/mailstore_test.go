package mailstore_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/mailstore"
	"github.com/nats-io/nats.go/jetstream"
)

func stores(t *testing.T, n int) []*mailstore.Store {
	t.Helper()
	srv := natsd.StartTest(t)
	var out []*mailstore.Store
	for i := range n {
		nc, err := srv.Connect(fmt.Sprintf("p%d", i))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(nc.Close)
		js, err := jetstream.New(nc)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, mailstore.New(func(context.Context, uint64) (jetstream.JetStream, error) { return js, nil }))
	}
	return out
}

const raw = "Message-ID: <m1@example.com>\r\nSubject: Hi\r\n\r\nHello\r\n"

// Folders, appends, flags, copies and removal; a restart keeps it all.
func TestAccount(t *testing.T) {
	ctx := context.Background()
	s := stores(t, 2)
	a, err := s[0].Account(ctx, 1, "c1")
	if err != nil {
		t.Fatal(err)
	}
	inbox, err := a.CreateFolder(ctx, "INBOX", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateFolder(ctx, "INBOX", ""); !errors.Is(err, mailstore.ErrFolderExists) {
		t.Fatalf("create twice: %v", err)
	}
	if _, err := a.CreateFolder(ctx, "Archive/2026 été", "archive"); err != nil {
		t.Fatal(err)
	}
	m, v, err := a.Append(ctx, "INBOX", []byte(raw), []string{`\Seen`}, time.Time{})
	if err != nil || m.UID != 1 || v != inbox.Validity || m.MessageID != "m1@example.com" {
		t.Fatalf("append: %+v %d %v", m, v, err)
	}
	m2, _, _ := a.Append(ctx, "INBOX", []byte(raw), nil, time.Time{})
	if m2.UID != 2 || m2.Blob != m.Blob {
		t.Fatalf("second append: %+v", m2)
	}
	if _, err := a.SetFlags(ctx, "INBOX", 2, func(f []string) []string { return append(f, "$billing") }); err != nil {
		t.Fatal(err)
	}
	c, _, err := a.Copy(ctx, m, "Archive/2026 été")
	if err != nil || c.UID != 1 {
		t.Fatalf("copy: %+v %v", c, err)
	}
	if err := a.Remove(ctx, "INBOX", 1); err != nil {
		t.Fatal(err)
	}
	// Read from another process
	b, _ := s[1].Account(ctx, 1, "c1")
	fs, err := b.Folders(ctx)
	if err != nil || len(fs) != 2 || fs[0].Name != "Archive/2026 été" || fs[0].Role != "archive" {
		t.Fatalf("folders: %+v %v", fs, err)
	}
	msgs, err := b.Messages(ctx, "INBOX")
	if err != nil || len(msgs) != 1 || msgs[0].UID != 2 || !msgs[0].Has("$BILLING") {
		t.Fatalf("messages: %+v %v", msgs, err)
	}
	body, err := b.Raw(ctx, msgs[0])
	if err != nil || string(body) != raw {
		t.Fatalf("raw: %q %v", body, err)
	}
	f, _, _ := b.Folder(ctx, "INBOX")
	if f.UIDNext != 3 || f.Validity != inbox.Validity {
		t.Fatalf("folder after: %+v", f)
	}
	// Another tenant, another account: nothing shared
	o, _ := s[1].Account(ctx, 2, "c1")
	if fs, _ := o.Folders(ctx); len(fs) != 0 {
		t.Fatalf("tenant 2 sees %v", fs)
	}
	if _, err := s[0].Account(ctx, 1, "a.b"); err == nil {
		t.Fatal("a dotted account id was taken")
	}
	// Rename keeps UIDs under a new validity; delete removes all
	if err := a.RenameFolder(ctx, "INBOX", "Old"); err != nil {
		t.Fatal(err)
	}
	old, _, _ := a.Folder(ctx, "Old")
	if msgs, _ := a.Messages(ctx, "Old"); len(msgs) != 1 || msgs[0].UID != 2 || old.Validity <= inbox.Validity || old.UIDNext != 3 {
		t.Fatalf("renamed: %+v %+v", old, msgs)
	}
	if err := a.DeleteFolder(ctx, "Old"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Folder(ctx, "Old"); !errors.Is(err, mailstore.ErrNoFolder) {
		t.Fatalf("deleted: %v", err)
	}
}

// Two processes appending to one folder at once get distinct, increasing
// UIDs; a watch in one sees the other's change.
func TestConcurrentAppendsAndWatch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := stores(t, 2)
	a, _ := s[0].Account(ctx, 1, "c1")
	b, _ := s[1].Account(ctx, 1, "c1")
	if _, err := a.CreateFolder(ctx, "INBOX", ""); err != nil {
		t.Fatal(err)
	}
	changed, err := a.Watch(ctx, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	seen := map[uint32]bool{}
	var wg sync.WaitGroup
	for _, acc := range []*mailstore.Account{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 15 {
				m, _, err := acc.Append(ctx, "INBOX", []byte(raw), nil, time.Time{})
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				if seen[m.UID] {
					t.Errorf("UID %d given twice", m.UID)
				}
				seen[m.UID] = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	msgs, _ := a.Messages(ctx, "INBOX")
	if len(msgs) != 30 || msgs[29].UID != 30 {
		t.Fatalf("%d messages, last %+v", len(msgs), msgs[len(msgs)-1])
	}
	for len(changed) > 0 {
		<-changed
	}
	start := time.Now()
	if _, err := b.SetFlags(ctx, "INBOX", 7, func(f []string) []string { return append(f, `\Flagged`) }); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
		if d := time.Since(start); d > time.Second {
			t.Errorf("the watch took %v", d)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the watch saw no change")
	}
}
