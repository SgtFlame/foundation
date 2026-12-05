package discord

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/messaging"
	"github.com/coder/websocket"
)

// Intents are the Gateway intents asked: guilds, guild members, guild
// messages, guild message reactions and message content.
const Intents = 1<<0 | 1<<1 | 1<<9 | 1<<10 | 1<<15

// Cursor is the Gateway's resume point, stored after each event: the
// session, the last sequence and the URL to resume at.
type Cursor struct {
	Session string `json:"session,omitempty"`
	Seq     int    `json:"seq,omitempty"`
	URL     string `json:"url,omitempty"`
}

type gwFrame struct {
	Op int             `json:"op"`
	D  json.RawMessage `json:"d"`
	S  *int            `json:"s"`
	T  *string         `json:"t"`
}

// errReconnect ends one connection to open another (resuming if it can).
var errReconnect = errors.New("reconnect")

// errIdentify ends one connection to identify afresh.
var errIdentify = errors.New("identify again")

// Watch holds the Gateway while ctx lasts, giving each event the
// contract raises with the resume point as its cursor. A dropped
// connection resumes from the cursor, so nothing is missed or given
// twice; a session Discord no longer resumes identifies again (what
// happened between is found by the next messages.list). Event ids come
// from what happened (the message and its edit time), so an event seen
// on two sessions publishes once.
func (x *Session) Watch(ctx adapter.Context, cursor json.RawMessage, emit func(adapter.Event) error) error {
	var cur Cursor
	if len(cursor) > 0 {
		_ = json.Unmarshal(cursor, &cur)
	}
	backoff := 500 * time.Millisecond
	for ctx.Err() == nil {
		next, err := x.connect(ctx, cur, emit)
		cur = next
		switch {
		case ctx.Err() != nil:
			return nil
		case errors.Is(err, errIdentify):
			cur = Cursor{}
		case err != nil && !errors.Is(err, errReconnect):
			if e := connectors.AsError(err); e != nil && e.Code == connectors.CodeAuth {
				return err
			}
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return nil
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = 500 * time.Millisecond
	}
	return nil
}

// gatewayURL is where to connect.
func (x *Session) gatewayURL(ctx adapter.Context) (string, error) {
	if x.o.Gateway != "" {
		return x.o.Gateway, nil
	}
	var g struct {
		URL string `json:"url"`
	}
	if err := x.do(ctx, http.MethodGet, "/gateway/bot", nil, &g); err != nil {
		return "", err
	}
	return g.URL, nil
}

// connect runs one Gateway connection until it ends, giving back the
// resume point reached.
func (x *Session) connect(ctx adapter.Context, cur Cursor, emit func(adapter.Event) error) (Cursor, error) {
	u := cur.URL
	if cur.Session == "" || u == "" {
		var err error
		if u, err = x.gatewayURL(ctx); err != nil {
			return cur, err
		}
	}
	if !strings.Contains(u, "?") {
		u += "?v=10&encoding=json"
	}
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	dctx, dc := context.WithTimeout(cctx, 15*time.Second)
	c, _, err := websocket.Dial(dctx, u, nil)
	dc()
	if err != nil {
		return cur, connectors.Errorf(connectors.CodeUnavailable, "the Discord Gateway could not be reached: %v", err)
	}
	defer c.CloseNow()
	c.SetReadLimit(16 << 20)
	var wmu sync.Mutex
	send := func(op int, d any) error {
		raw, _ := json.Marshal(d)
		b, _ := json.Marshal(map[string]any{"op": op, "d": json.RawMessage(raw)})
		wmu.Lock()
		defer wmu.Unlock()
		wctx, wc := context.WithTimeout(cctx, 10*time.Second)
		defer wc()
		return c.Write(wctx, websocket.MessageText, b)
	}
	read := func() (gwFrame, error) {
		var f gwFrame
		_, raw, err := c.Read(cctx)
		if err != nil {
			return f, err
		}
		err = json.Unmarshal(raw, &f)
		return f, err
	}
	hello, err := read()
	if err != nil || hello.Op != 10 {
		return cur, errReconnect
	}
	var h struct {
		Interval int `json:"heartbeat_interval"`
	}
	_ = json.Unmarshal(hello.D, &h)
	if cur.Session != "" {
		err = send(6, map[string]any{"token": x.token, "session_id": cur.Session, "seq": cur.Seq})
	} else {
		err = send(2, map[string]any{"token": x.token, "intents": Intents, "properties": map[string]string{"os": "linux", "browser": "axiom", "device": "axiom"}})
	}
	if err != nil {
		return cur, errReconnect
	}
	var mu sync.Mutex
	seq := cur.Seq
	acked := true
	go func() { // heartbeats, with the last sequence
		interval := time.Duration(h.Interval) * time.Millisecond
		if interval <= 0 {
			interval = 40 * time.Second
		}
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-cctx.Done():
				return
			case <-t.C:
			}
			mu.Lock()
			if !acked { // a zombie connection: drop it and resume
				mu.Unlock()
				cancel()
				return
			}
			acked = false
			s := seq
			mu.Unlock()
			var d any
			if s > 0 {
				d = s
			}
			_ = send(1, d)
		}
	}()
	for {
		f, err := read()
		if err != nil {
			var ce websocket.CloseError
			if errors.As(err, &ce) {
				switch ce.Code {
				case 4004:
					return cur, connectors.Errorf(connectors.CodeAuth, "Discord refused the bot token")
				case 4014:
					return cur, connectors.Errorf(connectors.CodeAuth, "the bot lacks an intent it asks for: turn on Message Content and Server Members in the Developer Portal")
				case 4007, 4009:
					return Cursor{}, errIdentify
				}
			}
			return cur, errReconnect
		}
		switch f.Op {
		case 1:
			mu.Lock()
			s := seq
			mu.Unlock()
			_ = send(1, s)
		case 11:
			mu.Lock()
			acked = true
			mu.Unlock()
		case 7:
			return cur, errReconnect
		case 9:
			var resumable bool
			_ = json.Unmarshal(f.D, &resumable)
			if resumable {
				return cur, errReconnect
			}
			return Cursor{}, errIdentify
		case 0:
			if f.S != nil {
				mu.Lock()
				seq = *f.S
				mu.Unlock()
				cur.Seq = *f.S
			}
			t := ""
			if f.T != nil {
				t = *f.T
			}
			if t == "READY" {
				var r struct {
					SessionID string `json:"session_id"`
					Resume    string `json:"resume_gateway_url"`
					User      dUser  `json:"user"`
				}
				_ = json.Unmarshal(f.D, &r)
				cur.Session, cur.URL = r.SessionID, r.Resume
				x.mu.Lock()
				x.self = r.User.ID
				x.mu.Unlock()
				continue
			}
			ev, ok := x.event(ctx, t, f.D, cur)
			if !ok {
				continue
			}
			raw, _ := json.Marshal(cur)
			ev.Cursor = raw
			if err := emit(ev); err != nil {
				return cur, err
			}
		}
	}
}

// event turns a dispatch into the contract's event, if it raises one.
func (x *Session) event(ctx adapter.Context, t string, d json.RawMessage, cur Cursor) (adapter.Event, bool) {
	mk := func(name, id, channel string, payload map[string]any) (adapter.Event, bool) {
		payload["id"] = id
		payload["channel"] = channel
		raw, _ := json.Marshal(payload)
		return adapter.Event{Contract: messaging.ContractRef, Name: name, ID: id, Payload: raw, At: x.o.now()}, true
	}
	// channel is the contract's channel of a Discord channel id, with the
	// thread when it is one
	channel := func(id string) (string, string) {
		if p := x.parentOf(ctx, id); p != "" {
			return p, id
		}
		return id, ""
	}
	switch t {
	case "GUILD_CREATE":
		var g struct {
			ID      string     `json:"id"`
			Threads []dChannel `json:"threads"`
		}
		_ = json.Unmarshal(d, &g)
		for _, th := range g.Threads {
			x.remember(th)
		}
		return adapter.Event{}, false
	case "THREAD_CREATE", "THREAD_UPDATE":
		var th dChannel
		_ = json.Unmarshal(d, &th)
		x.mu.Lock()
		before, had := x.info[th.ID]
		x.mu.Unlock()
		x.remember(th)
		// a forum topic renamed or retagged is its first message edited
		// (forge 26k-4a)
		if t == "THREAD_UPDATE" && (!had || before.Name != th.Name || strings.Join(before.AppliedTags, ",") != strings.Join(th.AppliedTags, ",")) {
			if _, ok := x.forum(ctx, th.ParentID); ok {
				var first dMessage
				if err := x.do(ctx, http.MethodGet, "/channels/"+th.ID+"/messages/"+th.ID, nil, &first); err == nil {
					msg := x.convertIn(first, th.ParentID, th.ID)
					x.shape(ctx, &msg)
					return mk("messageEdited", "t-"+th.ID+"-"+cur.Session+"-"+itoa(cur.Seq), th.ParentID, map[string]any{"message": msg})
				}
			}
		}
		return adapter.Event{}, false
	case "MESSAGE_CREATE", "MESSAGE_UPDATE":
		var m dMessage
		_ = json.Unmarshal(d, &m)
		if m.GuildID != "" && m.GuildID != x.guild {
			return adapter.Event{}, false
		}
		if !shown(m.Type) {
			return adapter.Event{}, false
		}
		ch, thread := channel(m.ChannelID)
		msg := x.convertIn(m, ch, thread)
		x.shape(ctx, &msg)
		if t == "MESSAGE_CREATE" {
			return mk("messagePosted", "p-"+m.ID, ch, map[string]any{"message": msg})
		}
		if m.EditedTimestamp == nil { // an embed or a pin, not an edit
			return adapter.Event{}, false
		}
		// ids stay one subject token: the edit time as Unix nanoseconds
		at := *m.EditedTimestamp
		if tm, err := time.Parse(time.RFC3339Nano, at); err == nil {
			at = strconv.FormatInt(tm.UnixNano(), 10)
		} else {
			at = strings.NewReplacer(".", "_", ":", "_", "+", "_").Replace(at)
		}
		return mk("messageEdited", "e-"+m.ID+"-"+at, ch, map[string]any{"message": msg})
	case "MESSAGE_DELETE":
		var m struct {
			ID        string `json:"id"`
			ChannelID string `json:"channel_id"`
			GuildID   string `json:"guild_id"`
		}
		_ = json.Unmarshal(d, &m)
		if m.GuildID != "" && m.GuildID != x.guild {
			return adapter.Event{}, false
		}
		ch, _ := channel(m.ChannelID)
		return mk("messageDeleted", "d-"+m.ID, ch, map[string]any{"message": m.ID})
	case "MESSAGE_REACTION_ADD", "MESSAGE_REACTION_REMOVE":
		var r struct {
			UserID    string `json:"user_id"`
			ChannelID string `json:"channel_id"`
			MessageID string `json:"message_id"`
			GuildID   string `json:"guild_id"`
			Emoji     struct {
				ID   *string `json:"id"`
				Name string  `json:"name"`
			} `json:"emoji"`
		}
		_ = json.Unmarshal(d, &r)
		if r.GuildID != "" && r.GuildID != x.guild {
			return adapter.Event{}, false
		}
		name := NameOf(r.Emoji.Name)
		if r.Emoji.ID != nil {
			name = r.Emoji.Name + ":" + *r.Emoji.ID
		}
		ch, _ := channel(r.ChannelID)
		add := t == "MESSAGE_REACTION_ADD"
		// a reaction can come and go again: its id is the session's place
		return mk("reactionChanged", "r-"+cur.Session+"-"+itoa(cur.Seq), ch, map[string]any{"message": r.MessageID, "emoji": name, "user": r.UserID, "added": add})
	case "INTERACTION_CREATE":
		return x.interaction(ctx, d, channel)
	case "CHANNEL_CREATE", "CHANNEL_UPDATE", "CHANNEL_DELETE":
		var c dChannel
		_ = json.Unmarshal(d, &c)
		if !textChannel(c.Type) {
			return adapter.Event{}, false
		}
		return mk("channelChanged", "c-"+cur.Session+"-"+itoa(cur.Seq), c.ID, map[string]any{})
	}
	return adapter.Event{}, false
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
