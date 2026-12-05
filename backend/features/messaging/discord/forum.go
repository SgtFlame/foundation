package discord

import (
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/messaging"
)

// Forum channels (forge 26k-4a): a Discord forum (type 15) is a forum
// channel of chat.messaging@1. Each of its posts is a thread whose first
// message shares the thread's id: that message is the topic, its subject
// the thread's name and its tags the thread's applied tags by name; the
// thread's other messages are the topic's replies.

// forumType is Discord's forum channel type.
const forumType = 15

// remember keeps a forum's or a thread's channel as last read.
func (x *Session) remember(c dChannel) {
	x.mu.Lock()
	x.info[c.ID] = c
	if c.ParentID != "" && (c.Type == 10 || c.Type == 11 || c.Type == 12) {
		x.threads[c.ID] = c.ParentID
	}
	x.mu.Unlock()
}

// chanInfo is a channel as last read, asked of Discord when not known.
func (x *Session) chanInfo(ctx adapter.Context, id string) (dChannel, bool) {
	x.mu.Lock()
	c, ok := x.info[id]
	x.mu.Unlock()
	if ok {
		return c, true
	}
	if err := x.do(ctx, http.MethodGet, "/channels/"+id, nil, &c); err != nil {
		return dChannel{}, false
	}
	if c.Type == forumType || c.Type == 11 {
		x.remember(c)
	}
	return c, true
}

// forum is the forum channel id names, when it is one.
func (x *Session) forum(ctx adapter.Context, id string) (dChannel, bool) {
	c, ok := x.chanInfo(ctx, id)
	return c, ok && c.Type == forumType
}

// tagNames are a forum's tag ids by name.
func tagNames(forum dChannel, ids []string) []string {
	var out []string
	for _, id := range ids {
		for _, t := range forum.AvailableTags {
			if t.ID == id {
				out = append(out, t.Name)
			}
		}
	}
	return out
}

// tagIDs are a forum's tags' ids for names, those it lacks left out.
func tagIDs(forum dChannel, names []string) []string {
	out := []string{}
	for _, n := range names {
		for _, t := range forum.AvailableTags {
			if strings.EqualFold(t.Name, n) {
				out = append(out, t.ID)
			}
		}
	}
	return out
}

// shape makes a forum thread's first message the topic it starts: no
// thread, the thread's name as its subject, its tags and reply count.
func (x *Session) shape(ctx adapter.Context, m *messaging.Message) {
	if m.Thread == "" || m.ID != m.Thread {
		return
	}
	f, ok := x.forum(ctx, m.Channel)
	if !ok {
		return
	}
	th, ok := x.chanInfo(ctx, m.Thread)
	if !ok {
		return
	}
	m.Thread, m.Subject, m.Tags, m.Replies = "", th.Name, tagNames(f, th.AppliedTags), th.MessageCount
}

// topics lists a forum's topics, oldest first: its active and archived
// threads' first messages (a thread whose first message was deleted shows
// none).
func (x *Session) topics(ctx adapter.Context, f dChannel, limit int) ([]messaging.Message, error) {
	var active struct {
		Threads []dChannel `json:"threads"`
	}
	if err := x.do(ctx, http.MethodGet, "/guilds/"+x.guild+"/threads/active", nil, &active); err != nil {
		return nil, err
	}
	var archived struct {
		Threads []dChannel `json:"threads"`
	}
	if err := x.do(ctx, http.MethodGet, "/channels/"+f.ID+"/threads/archived/public?limit=100", nil, &archived); err != nil {
		return nil, err
	}
	var ths []dChannel
	seen := map[string]bool{}
	for _, th := range append(active.Threads, archived.Threads...) {
		if th.ParentID == f.ID && !seen[th.ID] {
			seen[th.ID] = true
			ths = append(ths, th)
		}
	}
	// oldest first by id (snowflakes grow with time), the newest limit kept
	sort.Slice(ths, func(i, j int) bool { return older(ths[i].ID, ths[j].ID) })
	if len(ths) > limit {
		ths = ths[len(ths)-limit:]
	}
	out := []messaging.Message{}
	for _, th := range ths {
		x.remember(th)
		var first dMessage
		if err := x.do(ctx, http.MethodGet, "/channels/"+th.ID+"/messages/"+th.ID, nil, &first); err != nil {
			if e := connectors.AsError(err); e != nil && e.Code == connectors.CodeNotFound {
				continue
			}
			return nil, err
		}
		m := x.convertIn(first, f.ID, th.ID)
		x.shape(ctx, &m)
		out = append(out, m)
	}
	return out, nil
}

func older(a, b string) bool {
	x, _ := strconv.ParseUint(a, 10, 64)
	y, _ := strconv.ParseUint(b, 10, 64)
	return x < y
}

// postTopic starts a forum topic: a thread named by the subject with its
// tags, whose first message is the text. A topic the bot already started
// with that subject and text is given back rather than made again, since
// Discord takes no nonce for a forum post.
func (x *Session) postTopic(ctx adapter.Context, f dChannel, a postArgs) (any, error) {
	subject := strings.TrimSpace(a.Subject)
	if subject == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "message.post: a forum topic needs a subject")
	}
	if len([]rune(subject)) > 100 {
		subject = string([]rune(subject)[:100])
	}
	content := ToDiscord(a.Text)
	self, _ := x.whoami(ctx)
	have, err := x.topics(ctx, f, 50)
	if err != nil {
		return nil, err
	}
	for _, m := range have {
		if m.Author.ID == self && m.Subject == subject && m.Text == FromDiscord(content) {
			m.Key = a.Key
			return m, nil
		}
	}
	msg := map[string]any{"content": content, "allowed_mentions": map[string]any{"parse": []string{"users"}}}
	if len(a.Files) > 0 {
		var atts []map[string]any
		for i, file := range a.Files {
			name := file[strings.LastIndex(file, "/")+1:]
			atts = append(atts, map[string]any{"id": i, "filename": name, "uploaded_filename": file})
		}
		msg["attachments"] = atts
	}
	if len(a.Actions) > 0 {
		row, err := componentsFor(a.Actions)
		if err != nil {
			return nil, err
		}
		msg["components"] = row
	}
	var th dChannel
	body := map[string]any{"name": subject, "auto_archive_duration": 10080, "applied_tags": tagIDs(f, a.Tags), "message": msg}
	if err := x.do(ctx, http.MethodPost, "/channels/"+f.ID+"/threads", body, &th); err != nil {
		return nil, err
	}
	x.remember(th)
	if th.Message == nil {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "message.post: Discord made the topic without its first message")
	}
	out := x.convertIn(*th.Message, f.ID, th.ID)
	x.shape(ctx, &out)
	out.Key = a.Key
	for i := range out.Files {
		if i < len(a.Files) {
			out.Files[i].ID = a.Files[i]
		}
	}
	return out, nil
}

// edit changes the bot's message, and a forum topic's subject (its
// thread's name) when given.
func (x *Session) edit(ctx adapter.Context, channel, id, text string, subject *string) (any, error) {
	where := x.where(ctx, channel, id)
	if subject != nil && where == id {
		if _, ok := x.forum(ctx, channel); ok {
			s := strings.TrimSpace(*subject)
			if s == "" {
				return nil, connectors.Errorf(connectors.CodeInvalid, "message.edit: a topic's subject cannot be empty")
			}
			var th dChannel
			if err := x.do(ctx, http.MethodPatch, "/channels/"+id, map[string]any{"name": s}, &th); err != nil {
				return nil, err
			}
			x.remember(th)
		}
	}
	var m dMessage
	if err := x.do(ctx, http.MethodPatch, "/channels/"+where+"/messages/"+id, map[string]any{"content": ToDiscord(text)}, &m); err != nil {
		return nil, err
	}
	out := x.convert(ctx, m)
	return out, nil
}

// forumList is messages.list of a forum: its topics, or with since the
// topics changed since the cursor and those deleted.
func (x *Session) forumList(ctx adapter.Context, f dChannel, a listArgs, limit int) (any, error) {
	now := x.o.now()
	var c messaging.DigestCursor
	if a.Since != "" {
		var err error
		if c, err = messaging.ParseDigestCursor(a.Since, now, CursorAge); err != nil {
			return nil, err
		}
		limit = 200
	}
	msgs, err := x.topics(ctx, f, limit)
	if err != nil {
		return nil, err
	}
	if a.Since == "" {
		return map[string]any{"messages": msgs, "cursor": messaging.NewDigestCursor(now, "", msgs)}, nil
	}
	changed, deleted := c.Changes(msgs)
	if changed == nil {
		changed = []messaging.Message{}
	}
	return map[string]any{"messages": changed, "deleted": deleted, "cursor": messaging.NewDigestCursor(now, "", msgs)}, nil
}
