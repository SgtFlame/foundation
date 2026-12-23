package liveclient

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/coder/websocket"
)

// The room's messages (collabservice's protocol.go: y-websocket's, and our
// own control messages).
const (
	roomSync      = 0
	roomControl   = 100
	roomCompacted = 101
	syncStep1     = 0
	syncStep2     = 1
	syncUpdate    = 2
)

func roomKey(channel uint32) string { return fmt.Sprintf("room/%d", channel) }

// Room is a Markdown file several people write in together. Each writer adds
// to a text of their own in it (Append), so this client needs no Yjs: its
// updates are real ones, which a browser in the same room reads, but it
// reads only updates of its own kind. It is for making people who write,
// not for editing a document someone else wrote: only rooms of new, empty
// files are taken.
type Room struct {
	c       *Client
	channel uint32
	id      uint64 // this writer's Yjs client id
	changed func(by uint64, text string)
	stop    func()

	mu     sync.Mutex
	texts  map[uint64]string // by writer
	writer bool
	ready  chan struct{}
	once   sync.Once
	saved  chan error
	err    error
}

// JoinRoom joins an open file's room (POST /kb/collab/files/open gives its
// id) and waits until it may be written in. changed is told what others
// add; it runs on the connection's reader and must not block.
func (c *Client) JoinRoom(ctx context.Context, fileID string, writer uint32, changed func(by uint64, text string)) (*Room, error) {
	if _, err := c.live(ctx); err != nil {
		return nil, err
	}
	r := &Room{c: c, id: uint64(writer), changed: changed, texts: map[uint64]string{}, ready: make(chan struct{}), saved: make(chan error, 1)}
	c.mu.Lock()
	c.channels++
	r.channel = c.channels
	c.rooms[r.channel] = r.receive
	c.mu.Unlock()
	r.stop = c.follow(roomKey(r.channel), func(f frame, _ []byte) {
		r.fail(fmt.Errorf("the room closed: %s (%d)", f.Message, f.Code))
	})
	if err := c.send(ctx, map[string]any{"type": "collab.join", "channel": r.channel, "fileId": fileID}); err != nil {
		r.Leave()
		return nil, err
	}
	select {
	case <-r.ready:
		r.mu.Lock()
		err := r.err
		r.mu.Unlock()
		if err != nil {
			r.Leave()
			return nil, err
		}
		return r, nil
	case <-ctx.Done():
		r.Leave()
		return nil, ctx.Err()
	}
}

func (r *Room) fail(err error) {
	r.mu.Lock()
	if r.err == nil {
		r.err = err
	}
	r.mu.Unlock()
	r.once.Do(func() { close(r.ready) })
	select {
	case r.saved <- err:
	default:
	}
}

// Leave leaves the room.
func (r *Room) Leave() {
	r.stop()
	r.c.mu.Lock()
	delete(r.c.rooms, r.channel)
	r.c.mu.Unlock()
	_ = r.c.send(context.Background(), map[string]any{"type": "collab.leave", "channel": r.channel})
}

// Text is the document as this client has it: the writers' texts in the
// order Yjs puts them, by their ids.
func (r *Room) Text() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.text()
}

func (r *Room) text() string {
	var b strings.Builder
	for _, id := range r.writers() {
		b.WriteString(r.texts[id])
	}
	return b.String()
}

func (r *Room) writers() []uint64 {
	ids := make([]uint64, 0, len(r.texts))
	for id := range r.texts {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// Writer tells whether this connection is the one that saves.
func (r *Room) Writer() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.writer
}

// Append adds text (ASCII) to the end of this writer's own.
func (r *Room) Append(ctx context.Context, text string) error {
	r.mu.Lock()
	if r.err != nil {
		defer r.mu.Unlock()
		return r.err
	}
	at := uint64(len(r.texts[r.id]))
	r.texts[r.id] += text
	r.mu.Unlock()
	return r.write(ctx, syncMessage(syncUpdate, encodeUpdate([]run{{r.id, at, text}})))
}

// Save stores the document in its file and waits until it is there; only
// the writer may.
func (r *Room) Save(ctx context.Context) error {
	r.mu.Lock()
	text, writer := r.text(), r.writer
	r.mu.Unlock()
	if !writer {
		return errors.New("another connection saves this document")
	}
	select {
	case <-r.saved:
	default:
	}
	if err := r.control(ctx, map[string]any{"op": "save", "markdown": text}); err != nil {
		return err
	}
	select {
	case err := <-r.saved:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Room) write(ctx context.Context, msg []byte) error {
	conn, err := r.c.live(ctx)
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageBinary, append(binary.BigEndian.AppendUint32(nil, r.channel), msg...))
}

func (r *Room) control(ctx context.Context, v any) error {
	raw, _ := json.Marshal(v)
	return r.write(ctx, appendBytes([]byte{roomControl}, raw))
}

// receive takes one message of the room, on the connection's reader.
func (r *Room) receive(msg []byte) {
	kind, n := binary.Uvarint(msg)
	if n <= 0 {
		return
	}
	msg = msg[n:]
	ctx := context.Background()
	switch kind {
	case roomSync:
		sub, n := binary.Uvarint(msg)
		if n <= 0 {
			return
		}
		body, _, ok := takeBytes(msg[n:])
		if !ok {
			return
		}
		if sub == syncStep1 {
			return // asked for what this client has, which is nothing yet
		}
		runs, err := decodeUpdate(body)
		if err != nil {
			r.fail(err)
			return
		}
		for _, u := range runs {
			r.mu.Lock()
			have := uint64(len(r.texts[u.by]))
			fresh := ""
			if end := u.at + uint64(len(u.text)); u.by != r.id && u.at <= have && end > have {
				fresh = u.text[have-u.at:]
				r.texts[u.by] += fresh
			}
			r.mu.Unlock()
			if fresh != "" && r.changed != nil {
				r.changed(u.by, fresh)
			}
		}
	case roomControl:
		raw, _, ok := takeBytes(msg)
		if !ok {
			return
		}
		var c struct {
			Op      string
			Writer  bool
			Ready   bool
			Seed    *string
			Code    int
			Message string
		}
		if json.Unmarshal(raw, &c) != nil {
			return
		}
		switch c.Op {
		case "role":
			r.mu.Lock()
			r.writer = c.Writer
			r.mu.Unlock()
			// Everything written so far
			_ = r.write(ctx, syncMessage(syncStep1, []byte{0}))
			if c.Writer && !c.Ready {
				if c.Seed != nil && *c.Seed != "" {
					r.fail(errors.New("this document has a text already: this client writes only in new ones"))
					return
				}
				_ = r.control(ctx, map[string]any{"op": "seeded"})
			}
			if c.Ready {
				r.once.Do(func() { close(r.ready) })
			}
		case "ready":
			r.once.Do(func() { close(r.ready) })
		case "saved":
			var err error
			if c.Code >= 300 {
				err = fmt.Errorf("the document was not saved: %s (%d)", c.Message, c.Code)
			}
			select {
			case r.saved <- err:
			default:
			}
		case "compact":
			r.mu.Lock()
			var all []run
			for _, id := range r.writers() {
				all = append(all, run{id, 0, r.texts[id]})
			}
			r.mu.Unlock()
			_ = r.write(ctx, appendBytes([]byte{roomCompacted}, encodeUpdate(all)))
		}
	}
}

func syncMessage(kind byte, body []byte) []byte { return appendBytes([]byte{roomSync, kind}, body) }

func appendBytes(to, b []byte) []byte {
	return append(binary.AppendUvarint(to, uint64(len(b))), b...)
}

func takeBytes(b []byte) (body, rest []byte, ok bool) {
	size, n := binary.Uvarint(b)
	if n <= 0 || uint64(len(b)-n) < size {
		return nil, nil, false
	}
	return b[n : n+int(size)], b[n+int(size):], true
}

// run is a stretch of one writer's text, from a place in it.
type run struct {
	by, at uint64
	text   string
}

// The Yjs update format (version 1) for such runs: one item each, holding a
// string, the first of a writer's in the shared text named markdown, each
// later one after the character before it.
const (
	sharedText = "markdown"
	itemString = 4    // ContentString
	hasOrigin  = 0x80 // the item follows another
)

// encodeUpdate is the runs, one per writer, as an update. Yjs writes the
// writers from the highest id down.
func encodeUpdate(runs []run) []byte {
	runs = slices.Clone(runs)
	slices.SortFunc(runs, func(a, b run) int {
		if a.by > b.by {
			return -1
		}
		return 1
	})
	b := binary.AppendUvarint(nil, uint64(len(runs)))
	for _, r := range runs {
		b = binary.AppendUvarint(b, 1) // one item
		b = binary.AppendUvarint(b, r.by)
		b = binary.AppendUvarint(b, r.at)
		if r.at == 0 {
			b = append(b, itemString, 1) // in a shared text, by its name
			b = appendBytes(b, []byte(sharedText))
		} else {
			b = append(b, itemString|hasOrigin)
			b = binary.AppendUvarint(b, r.by)
			b = binary.AppendUvarint(b, r.at-1)
		}
		b = appendBytes(b, []byte(r.text))
	}
	return append(b, 0) // nothing deleted
}

var errForeign = errors.New("someone else writes in this document with an editor, whose changes this client does not read")

// decodeUpdate reads what encodeUpdate wrote, and refuses anything else.
func decodeUpdate(b []byte) ([]run, error) {
	ok := true
	num := func() uint64 {
		v, n := binary.Uvarint(b)
		if n <= 0 {
			ok = false
			return 0
		}
		b = b[n:]
		return v
	}
	str := func() []byte {
		body, rest, good := takeBytes(b)
		if !good {
			ok = false
			return nil
		}
		b = rest
		return body
	}
	var out []run
	for n := num(); n > 0 && ok; n-- {
		if num() != 1 {
			return nil, errForeign
		}
		r := run{by: num(), at: num()}
		if len(b) == 0 {
			return nil, errForeign
		}
		kind := b[0] // a byte, unlike the numbers
		b = b[1:]
		switch kind {
		case itemString:
			if num() != 1 || !bytes.Equal(str(), []byte(sharedText)) {
				return nil, errForeign
			}
		case itemString | hasOrigin:
			if by := num(); by != r.by || num() != r.at-1 {
				return nil, errForeign
			}
		default:
			return nil, errForeign
		}
		r.text = string(str())
		out = append(out, r)
	}
	if !ok || len(b) != 1 || b[0] != 0 {
		return nil, errForeign
	}
	return out, nil
}
