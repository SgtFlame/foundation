package slack

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/hooks/verify"
	"github.com/SgtFlame/foundation/backend/features/messaging"
)

// receiver turns the Events API's callbacks into chat.messaging events.
type receiver struct{ o Options }

// envelope is an Events API request.
type envelope struct {
	Type      string          `json:"type"`
	Challenge string          `json:"challenge"`
	EventID   string          `json:"event_id"`
	EventTime int64           `json:"event_time"`
	Event     json.RawMessage `json:"event"`
	// Authorizations name the installation the event is for: its user is
	// the bot, whose mentions set botMentioned (forge 26j-3d).
	Authorizations []struct {
		UserID string `json:"user_id"`
	} `json:"authorizations"`
}

// Challenge answers Slack's check of the Request URL (url_verification)
// with its challenge, before any connection is resolved.
func (receiver) Challenge(cb adapter.Callback) (adapter.Answer, bool) {
	var e envelope
	if json.Unmarshal(cb.Body, &e) != nil || e.Type != "url_verification" || e.Challenge == "" || len(e.Challenge) > adapter.MaxAnswer {
		return adapter.Answer{}, false
	}
	return adapter.Answer{ContentType: "text/plain", Body: e.Challenge}, true
}

// event is the inner event, every field the kinds below read.
type event struct {
	Type      string          `json:"type"`
	Subtype   string          `json:"subtype"`
	Channel   json.RawMessage `json:"channel"` // an id, or an object for channel_created/rename
	DeletedTS string          `json:"deleted_ts"`
	Message   *sMessage       `json:"message"`
	Previous  *sMessage       `json:"previous_message"`
	User      string          `json:"user"`
	Reaction  string          `json:"reaction"`
	Item      struct {
		Type    string `json:"type"`
		Channel string `json:"channel"`
		TS      string `json:"ts"`
	} `json:"item"`
}

func (e event) channel() string {
	var id string
	if json.Unmarshal(e.Channel, &id) == nil {
		return id
	}
	var c struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(e.Channel, &c)
	return c.ID
}

// Receive verifies a callback with the connection's signing secret and
// gives its event, if it is one chat.messaging raises.
func (r receiver) Receive(ctx adapter.Context, conn adapter.Connection, cb adapter.Callback) ([]adapter.Event, error) {
	st, err := readSettings(conn)
	if err != nil {
		return nil, err
	}
	if err := verify.Verify(verify.Slack, st.SigningSecret, cb.Header, cb.Body, cb.ReceivedAt); err != nil {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the event's signature: %v", err)
	}
	if strings.HasPrefix(string(cb.Body), "payload=") { // an interaction: a button pressed (26j-3d)
		return pressed(string(cb.Body), cb.ReceivedAt)
	}
	var env envelope
	if err := json.Unmarshal(cb.Body, &env); err != nil {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the event is not readable: %v", err)
	}
	if env.Type != "event_callback" || env.EventID == "" {
		return nil, nil
	}
	var raw sMessage
	_ = json.Unmarshal(env.Event, &raw)
	var e event
	if err := json.Unmarshal(env.Event, &e); err != nil {
		return nil, connectors.Errorf(connectors.CodeInvalid, "the event is not readable: %v", err)
	}
	at := cb.ReceivedAt
	if env.EventTime > 0 {
		at = time.Unix(env.EventTime, 0)
	}
	ch := e.channel()
	self := ""
	if len(env.Authorizations) > 0 {
		self = env.Authorizations[0].UserID
	}
	mk := func(name string, payload map[string]any) []adapter.Event {
		payload["id"] = env.EventID
		payload["channel"] = ch
		b, _ := json.Marshal(payload)
		return []adapter.Event{{Contract: messaging.ContractRef, Name: name, ID: env.EventID, Payload: b, At: at}}
	}
	// Events carry no names: the author's is read with users.info, best
	// effort (an event without one still goes on)
	names := func(m sMessage) map[string]sUser {
		out := map[string]sUser{}
		if m.User == "" || st.AccessToken == "" {
			return out
		}
		if x, err := Open(conn, r.o); err == nil {
			if u, ok := x.userInfo(ctx, m.User); ok {
				out[m.User] = u
			}
		}
		return out
	}
	switch e.Type {
	case "message":
		switch e.Subtype {
		case "", "thread_broadcast", "file_share", "bot_message", "me_message":
			return mk("messagePosted", map[string]any{"message": mentioning(convert(raw, ch, names(raw)), self)}), nil
		case "message_changed":
			if e.Message == nil {
				return nil, nil
			}
			if e.Message.tombstone() { // a thread start deleted under its replies
				return mk("messageDeleted", map[string]any{"message": e.Message.TS}), nil
			}
			if e.Previous != nil && e.Previous.Text == e.Message.Text && e.Message.Edited == nil {
				return nil, nil // an unfurl or a reply count, not an edit
			}
			return mk("messageEdited", map[string]any{"message": mentioning(convert(*e.Message, ch, names(*e.Message)), self)}), nil
		case "message_deleted":
			id := e.DeletedTS
			if id == "" && e.Previous != nil {
				id = e.Previous.TS
			}
			if id == "" {
				return nil, nil
			}
			return mk("messageDeleted", map[string]any{"message": id}), nil
		case "channel_topic", "channel_purpose", "channel_name", "channel_join", "channel_leave", "group_join", "group_leave":
			return mk("channelChanged", map[string]any{}), nil
		}
		return nil, nil
	case "reaction_added", "reaction_removed":
		if e.Item.Type != "message" {
			return nil, nil
		}
		ch = e.Item.Channel
		return mk("reactionChanged", map[string]any{"message": e.Item.TS, "emoji": messaging.ReactionOf(e.Reaction), "user": e.User, "added": e.Type == "reaction_added"}), nil
	}
	if strings.HasPrefix(e.Type, "channel_") || strings.HasPrefix(e.Type, "group_") || e.Type == "member_joined_channel" || e.Type == "member_left_channel" {
		if ch == "" {
			return nil, nil
		}
		return mk("channelChanged", map[string]any{}), nil
	}
	return nil, nil
}
