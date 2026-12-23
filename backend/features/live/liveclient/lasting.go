package liveclient

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// Received is how many bytes the live connection has brought so far.
func (c *Client) Received() int64 { return c.received.Load() }

func (c *Client) follow(key string, fn func(frame, []byte)) (stop func()) {
	c.mu.Lock()
	c.lasting[key] = fn
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		delete(c.lasting, key)
		c.mu.Unlock()
	}
}

// Change is a frame of a watched query or an open page, as it came: Raw is
// good only until the function it is given to returns.
type Change struct {
	Type string // snapshot, change, reached, subError, ui.patch, ui.error, closed (the connection's end)
	Raw  []byte
	Err  error // of subError, ui.error and closed
}

func changeOf(f frame, raw []byte) Change {
	ch := Change{Type: f.Type, Raw: raw}
	switch f.Type {
	case "subError", "ui.error":
		ch.Err = fmt.Errorf("%s (%d %s)", f.Message, f.Code, f.ErrorCode)
	case "closed":
		ch.Err = fmt.Errorf("the live connection closed: %s", f.Message)
	}
	return ch
}

// opened waits for the first frame of what was opened under key, handing
// that frame's failure back as the error, and every later one to fn, which
// runs on the connection's reader and must not block or send.
func (c *Client) opened(ctx context.Context, key string, open any, first string, fn func(Change)) (json.RawMessage, func(), error) {
	type answer struct {
		raw json.RawMessage
		err error
	}
	came := make(chan answer, 1)
	var once sync.Once
	stop := c.follow(key, func(f frame, raw []byte) {
		ch := changeOf(f, raw)
		now := false
		if f.Type == first || ch.Err != nil {
			once.Do(func() {
				now = true
				came <- answer{append(json.RawMessage(nil), raw...), ch.Err}
			})
		}
		if !now && fn != nil {
			fn(ch)
		}
	})
	if err := c.send(ctx, open); err != nil {
		stop()
		return nil, nil, err
	}
	select {
	case a := <-came:
		if a.err != nil {
			stop()
			return nil, nil, a.err
		}
		return a.raw, stop, nil
	case <-ctx.Done():
		stop()
		return nil, nil, ctx.Err()
	}
}

// Watch follows a query: it waits for the first snapshot and gives fn every
// change after it, until stop.
func (c *Client) Watch(ctx context.Context, query string, params json.RawMessage, fn func(Change)) (data json.RawMessage, stop func(), err error) {
	if len(params) == 0 {
		params = json.RawMessage(`{}`)
	}
	sub := c.NewID("sub")
	raw, off, err := c.opened(ctx, sub, map[string]any{"type": "subscribe", "sub": sub, "query": query, "params": params}, "snapshot", fn)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", query, err)
	}
	var f frame
	_ = json.Unmarshal(raw, &f)
	return f.Data, func() {
		off()
		_ = c.send(context.Background(), map[string]any{"type": "unsubscribe", "sub": sub})
	}, nil
}

// Page is a server-driven page held open, as a browser's tab holds it.
type Page struct {
	c       *Client
	session string
	stop    func()
}

// OpenPage opens a page (an installed app's own tab is <appId>/main with
// params {route}), waits for its tree and gives fn every change of it.
func (c *Client) OpenPage(ctx context.Context, page string, params any, fn func(Change)) (*Page, json.RawMessage, error) {
	session := strings.ReplaceAll(c.NewID("page"), ".", "-")
	raw, stop, err := c.opened(ctx, session, map[string]any{
		"type": "ui.open", "session": session, "page": page, "params": params, "client": map[string]string{"formFactor": "desktop"},
	}, "ui.tree", fn)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", page, err)
	}
	return &Page{c: c, session: session, stop: stop}, raw, nil
}

// Close closes the page, as closing its tab does.
func (p *Page) Close() {
	p.stop()
	_ = p.c.send(context.Background(), map[string]any{"type": "ui.close", "session": p.session})
}
