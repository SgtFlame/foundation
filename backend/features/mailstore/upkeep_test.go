package mailstore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/nats-io/nats.go/jetstream"
)

// What no folder holds is removed by the second sweep, an hour on, unless
// it came to be used again; an account that is cleared leaves the others'.
func TestSweep(t *testing.T) {
	ctx, srv := context.Background(), natsd.StartTest(t)
	s := New(func(context.Context, uint64) (jetstream.JetStream, error) { return srv.JS(), nil })
	if n, err := s.Sweep(ctx, 7); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	if _, err := srv.JS().KeyValue(ctx, Bucket(7)); !errors.Is(err, jetstream.ErrBucketNotFound) {
		t.Fatalf("looking made a bucket: %v", err)
	}
	a, err := s.Account(ctx, 1, "a")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := a.Prepare(ctx); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := s.Account(ctx, 1, "b")
	if err := b.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	add := func(a *Account, text string) Message {
		t.Helper()
		m, _, err := a.Append(ctx, "INBOX", []byte("Subject: "+text+"\r\n\r\n"+text), nil, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	has := func(m Message) bool {
		_, err := a.b.obj.GetInfo(ctx, m.Blob)
		return err == nil
	}
	gone, again, shared := add(a, "gone"), add(a, "again"), add(a, "shared")
	add(b, "shared")
	if n, err := a.Size(ctx); err != nil || n != gone.Size+again.Size+shared.Size {
		t.Fatal(n, err)
	}
	if err := a.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if fs, _ := a.Folders(ctx); len(fs) != 0 {
		t.Fatal(fs)
	}
	later := time.Now().Add(2 * time.Hour)
	for i, at := range []time.Time{time.Now(), time.Now()} {
		if n, err := s.sweep(ctx, 1, at); n != 0 || err != nil || !has(gone) || !has(again) {
			t.Fatal(i, n, err)
		}
	}
	add(b, "again")
	if n, err := s.sweep(ctx, 1, later); n != 1 || err != nil || has(gone) || !has(again) || !has(shared) {
		t.Fatal(n, err)
	}
	// A sweep that died over one leaves it usable
	if _, err := a.b.kv.Create(ctx, blobKey(gone.Blob), []byte(marked)); err != nil {
		t.Fatal(err)
	}
	if add(b, "gone"); !has(gone) {
		t.Fatal("it was not kept again")
	}
	if n, err := s.sweep(ctx, 1, later); n != 0 || err != nil {
		t.Fatal(n, err)
	}
}
