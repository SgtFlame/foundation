package nexus_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/identity"
	"github.com/SgtFlame/foundation/backend/features/identity/guest"
	"github.com/SgtFlame/foundation/backend/features/notifications"
	"gorm.io/gorm"
)

// digestMail keeps the digests sent.
type digestMail struct {
	mu   sync.Mutex
	sent []guest.Message
}

func (m *digestMail) send(_ context.Context, msg guest.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, msg)
	return nil
}

func (m *digestMail) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sent)
}

// Forge 68d-2: a guest who turned the digest on gets, once their day
// reaches eight o'clock in their zone, one email of the mentions they have
// not seen, however many processes sweep and however often.
func TestGuestDigest(t *testing.T) {
	const gil = uint64(31)
	authz.SetGuests(func(_ context.Context, _ *gorm.DB, tenant, user uint64) (bool, error) {
		return tenant == 1 && user == gil, nil
	})
	t.Cleanup(func() { authz.SetGuests(nil) })
	s := newStack(t)
	gdb, err := db.Open(db.WithPath(filepath.Join(t.TempDir(), "app.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(gdb, identity.Models()...); err != nil {
		t.Fatal(err)
	}
	gdb.Create(&identity.Tenant{Model: db.Model{ID: 1}, Name: "Acme"})
	gdb.Create(&identity.User{Model: db.Model{ID: gil}, Username: "gil@out.org", Email: "gil@out.org", PasswordHash: "x", Zone: "Asia/Tokyo"}) // the digest is daily by default
	gdb.Create(&identity.Membership{TenantID: 1, UserID: gil, Kind: identity.KindGuest})

	s.ok(ana, "space.create", "gd", map[string]any{"name": "Beta"})
	s.ok(ana, "space.addMember", "gd", map[string]any{"user": fmt.Sprint(gil), "role": "writer"})
	in := features.Principal{Kind: features.PrincipalUser, UserID: gil, TenantID: 1, Guest: true}
	until(t, "Gil's channel role", func() bool { return authz.HasRole(t.Context(), in, "channelGuest", "gd-general") })
	s.ok(ana, "message.post", "gd-m1", map[string]any{"channel": "gd-general", "text": "@gil welcome aboard", "mentions": []string{fmt.Sprint(gil)}})
	until(t, "Gil's notification", func() bool {
		list, _ := notifications.UnreadSince(features.ServiceArgs{Ctx: t.Context(), Principal: in}, s.data, time.Now().Add(-time.Hour))
		return len(list) == 1
	})

	box := &digestMail{}
	// 07:30 in Tokyo is too early; 09:00 is the day's digest
	now := time.Date(2026, 12, 12, 22, 30, 0, 0, time.UTC) // 07:30 on the 13th in Tokyo
	clock := func() time.Time { return now }
	deps := guest.DigestDeps{Deps: guest.Deps{DB: gdb, JetStream: s.srv.JS(), Send: box.send, Now: func() time.Time { return clock() }},
		Host: func(context.Context) string { return "chat.example.test" },
		Unseen: func(ctx context.Context, user, tenant uint64, _ time.Time) ([]guest.Unseen, error) {
			args := features.ServiceArgs{Ctx: ctx, Principal: features.Principal{Kind: features.PrincipalUser, UserID: user, TenantID: tenant, Guest: true}}
			list, err := notifications.UnreadSince(args, s.data, time.Now().Add(-time.Hour))
			var out []guest.Unseen
			for _, n := range list {
				out = append(out, guest.Unseen{Title: n.Title, Body: n.Body, At: n.At})
			}
			return out, err
		}}
	if n, err := guest.SendDigests(t.Context(), deps); err != nil || n != 0 {
		t.Fatalf("before eight: %d %v", n, err)
	}
	now = now.Add(90 * time.Minute)
	// two processes sweep at once: one digest
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := guest.SendDigests(t.Context(), deps); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if _, err := guest.SendDigests(t.Context(), deps); err != nil {
		t.Fatal(err)
	}
	if box.count() != 1 {
		t.Fatalf("digests sent: %d", box.count())
	}
	m := box.sent[0]
	if m.To != "gil@out.org" || m.Subject != "1 new mention" || !strings.Contains(m.Body, "Acme") || !strings.Contains(m.Body, "mentioned") ||
		!strings.Contains(m.Body, "Click here to disable or change the frequency of these digests: https://chat.example.test/digest/31.") {
		t.Fatalf("the digest: %+v", m)
	}
	set := func(digest string, day int) {
		gdb.Model(&identity.User{}).Where("id = ?", gil).Updates(map[string]any{"digest": digest, "digest_day": day})
	}
	// Hourly: the next hour sends again, the same hour does not
	set(identity.DigestHourly, 1)
	now = now.Add(time.Hour)
	if n, err := guest.SendDigests(t.Context(), deps); err != nil || n != 1 {
		t.Fatalf("hourly: %d %v", n, err)
	}
	if n, _ := guest.SendDigests(t.Context(), deps); n != 0 {
		t.Fatalf("hourly, the same hour again: %d", n)
	}
	// Weekly on Tuesday: not on Monday the 14th in Tokyo, then on Tuesday the 15th
	set(identity.DigestWeekly, 2)
	now = now.Add(24 * time.Hour) // the 14th, a Monday in Tokyo
	if n, _ := guest.SendDigests(t.Context(), deps); n != 0 {
		t.Fatalf("weekly on another day: %d", n)
	}
	now = now.Add(24 * time.Hour)
	if n, _ := guest.SendDigests(t.Context(), deps); n != 1 || !strings.Contains(box.sent[len(box.sent)-1].Body, "once a week") {
		t.Fatalf("weekly on its day: %d", n)
	}
	// Off: nothing
	set(identity.DigestOff, 2)
	before := box.count()
	now = now.Add(7 * 24 * time.Hour)
	if n, _ := guest.SendDigests(t.Context(), deps); n != 0 || box.count() != before {
		t.Fatalf("after turning it off: %d", box.count())
	}
}
