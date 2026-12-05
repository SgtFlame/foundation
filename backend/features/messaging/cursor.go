package messaging

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
)

// DigestCursor is a messages.list cursor for a service that cannot give
// the changes since a point itself (forge 26g: Slack, and Discord and
// Teams after it): what a window of messages looked like when it was
// listed, a short hash of each message's text, files, reactions and edit
// time by id, so listing the same window again tells what was posted,
// changed or deleted since. Oldest is the oldest message's id the window
// holds, for the type to read from; At is when it was made, so a cursor
// past a type's age is cursor_expired.
type DigestCursor struct {
	V      int               `json:"v"`
	At     int64             `json:"at"`
	Oldest string            `json:"o,omitempty"`
	Hashes map[string]string `json:"h"`
}

// DigestHash is a message's hash in a digest cursor: whatever a bridge
// must hear of changing changes it.
func DigestHash(m Message) string {
	var b strings.Builder
	b.WriteString(m.Text)
	b.WriteByte(0)
	b.WriteString(m.Edited)
	b.WriteByte(0)
	for _, f := range m.Files {
		b.WriteString(f.ID)
		b.WriteByte(1)
	}
	b.WriteByte(0)
	rs := append([]Reaction(nil), m.Reactions...)
	sort.Slice(rs, func(i, j int) bool { return rs[i].Emoji < rs[j].Emoji })
	for _, r := range rs {
		b.WriteString(r.Emoji)
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(r.Count))
		b.WriteByte(1)
	}
	// a subject and tags only when there are some, so messages without
	// them keep the hashes cursors hold (forge 26k-4a)
	if m.Subject != "" || len(m.Tags) > 0 {
		b.WriteByte(2)
		b.WriteString(m.Subject)
		for _, t := range m.Tags {
			b.WriteByte(1)
			b.WriteString(t)
		}
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:5])
}

// NewDigestCursor is the cursor for a window of messages listed at now;
// oldest is the window's oldest id ("" for the first message's).
func NewDigestCursor(now time.Time, oldest string, msgs []Message) string {
	c := DigestCursor{V: 1, At: now.Unix(), Oldest: oldest, Hashes: map[string]string{}}
	for _, m := range msgs {
		c.Hashes[m.ID] = DigestHash(m)
		if c.Oldest == "" {
			c.Oldest = m.ID
		}
	}
	raw, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// ParseDigestCursor reads a cursor: one that is not one is invalid, one
// older than maxAge at now is invalid with cursor_expired.
func ParseDigestCursor(s string, now time.Time, maxAge time.Duration) (DigestCursor, error) {
	var c DigestCursor
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err == nil {
		err = json.Unmarshal(raw, &c)
	}
	if err != nil || c.V != 1 {
		return c, connectors.Errorf(connectors.CodeInvalid, "%s: the cursor is not one this connection gave; list again without it", CodeCursorExpired)
	}
	if maxAge > 0 && now.Sub(time.Unix(c.At, 0)) > maxAge {
		return c, connectors.Errorf(connectors.CodeInvalid, "%s: the cursor is older than %s; list again without it", CodeCursorExpired, maxAge)
	}
	return c, nil
}

// Changes compares the window as it is now (every message from the
// cursor's oldest on) with the cursor: the messages new or changed since,
// in the order given, and the ids the cursor held that are gone.
func (c DigestCursor) Changes(now []Message) (changed []Message, deleted []string) {
	seen := map[string]bool{}
	for _, m := range now {
		seen[m.ID] = true
		if h, ok := c.Hashes[m.ID]; !ok || h != DigestHash(m) {
			changed = append(changed, m)
		}
	}
	for id := range c.Hashes {
		if !seen[id] {
			deleted = append(deleted, id)
		}
	}
	sort.Strings(deleted)
	return changed, deleted
}
