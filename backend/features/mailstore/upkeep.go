package mailstore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

// Defaults are the folders an account gets on first use, with their roles
// (mail.imap's role names). INBOX is made last: an account that has it has
// them all.
var Defaults = []struct{ Name, Role string }{
	{"Drafts", "drafts"}, {"Sent", "sent"}, {"Archive", "archive"}, {"Junk", "spam"}, {"Trash", "trash"}, {"INBOX", "inbox"},
}

// Prepare gives an account without folders the default ones.
func (a *Account) Prepare(ctx context.Context) error {
	if _, _, err := a.Folder(ctx, "INBOX"); !errors.Is(err, ErrNoFolder) {
		return err
	}
	for _, d := range Defaults {
		if _, err := a.CreateFolder(ctx, d.Name, d.Role); err != nil && !errors.Is(err, ErrFolderExists) {
			return err
		}
	}
	return nil
}

// Size is how many bytes of mail the account keeps, each copy counted.
func (a *Account) Size(ctx context.Context) (int64, error) {
	n := int64(0)
	err := a.scan(ctx, "a."+a.id+".m.>", func(v []byte) error {
		var m Message
		if err := json.Unmarshal(v, &m); err != nil {
			return err
		}
		n += m.Size
		return nil
	})
	return n, err
}

// Clear removes the account's folders and messages; their raw messages go
// with the next Sweep.
func (a *Account) Clear(ctx context.Context) error {
	keys, err := a.b.kv.ListKeysFiltered(ctx, "a."+a.id+".>")
	if err != nil {
		return err
	}
	defer func() { _ = keys.Stop() }()
	for k := range keys.Keys() {
		if err := a.b.kv.Purge(ctx, k); err != nil && !errors.Is(err, jetstream.ErrKeyNotFound) {
			return err
		}
	}
	return ctx.Err()
}

// A raw message no folder holds is removed in two steps, so that one being
// added again meanwhile is never lost: a sweep marks it (x.<blob>), and one
// at least markedFor later takes the mark for itself and removes it. Append
// takes a mark away before it uses what is there.
const (
	marked    = "marked"
	removing  = "removing"
	markedFor = time.Hour
	// stuck is how long a sweep may take over one raw message before it is
	// held to have died.
	stuck = time.Minute
)

func blobKey(blob string) string { return "x." + blob }

// keep makes sure that no sweep removes a raw message about to be used,
// waiting for one that is at it.
func (b *buckets) keep(ctx context.Context, blob string) error {
	for {
		e, err := b.kv.Get(ctx, blobKey(blob))
		if errors.Is(err, jetstream.ErrKeyNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if string(e.Value()) == marked || time.Since(e.Created()) > stuck {
			if err := b.kv.Delete(ctx, blobKey(blob), jetstream.LastRevision(e.Revision())); err != nil && !isConflict(err) {
				return err
			}
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// used are the raw messages some folder of the tenant holds.
func (b *buckets) used(ctx context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	a := &Account{b: b}
	err := a.scan(ctx, "a.*.m.>", func(v []byte) error {
		var m Message
		if err := json.Unmarshal(v, &m); err != nil {
			return err
		}
		out[m.Blob] = true
		return nil
	})
	return out, err
}

// Sweep removes the tenant's raw messages that no folder has held since the
// last sweep, at least an hour ago, and marks those none holds now. It
// gives how many it removed.
func (s *Store) Sweep(ctx context.Context, tenant uint64) (int, error) {
	return s.sweep(ctx, tenant, time.Now())
}

func (s *Store) sweep(ctx context.Context, tenant uint64, now time.Time) (int, error) {
	js, err := s.js(ctx, tenant)
	if err != nil {
		return 0, err
	}
	// A tenant without mail gets no bucket for being looked at
	if _, err := js.KeyValue(ctx, Bucket(tenant)); err != nil {
		if errors.Is(err, jetstream.ErrBucketNotFound) {
			return 0, nil
		}
		return 0, err
	}
	b, err := s.buckets(ctx, tenant)
	if err != nil {
		return 0, err
	}
	blobs, err := b.obj.List(ctx)
	if errors.Is(err, jetstream.ErrNoObjectsFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	used, err := b.used(ctx)
	if err != nil {
		return 0, err
	}
	type claim struct {
		blob string
		rev  uint64
	}
	claims := []claim{}
	for _, o := range blobs {
		if used[o.Name] || strings.ContainsAny(o.Name, ".*> ") {
			continue
		}
		e, err := b.kv.Get(ctx, blobKey(o.Name))
		switch {
		case errors.Is(err, jetstream.ErrKeyNotFound):
			if _, err := b.kv.Create(ctx, blobKey(o.Name), []byte(marked)); err != nil && !isConflict(err) {
				return 0, err
			}
		case err != nil:
			return 0, err
		case now.Sub(e.Created()) >= markedFor:
			rev, err := b.kv.Update(ctx, blobKey(o.Name), []byte(removing), e.Revision())
			if isConflict(err) {
				continue // it is being used again
			}
			if err != nil {
				return 0, err
			}
			claims = append(claims, claim{o.Name, rev})
		}
	}
	if len(claims) == 0 {
		return 0, nil
	}
	// Read again: a message moved while the first reading went on may have
	// been in neither of its folders
	if used, err = b.used(ctx); err != nil {
		return 0, err
	}
	n := 0
	for _, c := range claims {
		if !used[c.blob] {
			if err := b.obj.Delete(ctx, c.blob); err != nil && !errors.Is(err, jetstream.ErrObjectNotFound) {
				return n, err
			}
			n++
		}
		if err := b.kv.Delete(ctx, blobKey(c.blob), jetstream.LastRevision(c.rev)); err != nil && !isConflict(err) {
			return n, err
		}
	}
	return n, nil
}
