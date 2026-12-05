package contracttest

import (
	"encoding/json"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/messaging"
)

// StyleOptions name the styled channels the account may post in (forge
// 26k-4a); an empty one skips its part.
type StyleOptions struct {
	// Posts is a posts channel (Teams' channels): top-level messages carry
	// a subject.
	Posts string
	// Forum is a forum channel (Discord's forums): topics carry a subject
	// and tags; Tag is one of its tags.
	Forum, Tag string
}

// RunStyles checks styled channels: channels.list gives each one's style
// (and a forum's tags); a post's subject comes back on the post and in the
// list, and edits keep or change it; a reply carries none; a forum topic
// keeps only the tags the forum has.
func RunStyles(t *testing.T, call Caller, o StyleOptions) {
	t.Helper()
	must := func(op string, args any, into any) {
		t.Helper()
		raw, err := call(op, args)
		if err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		if into != nil {
			if err := json.Unmarshal(raw, into); err != nil {
				t.Fatalf("%s: %v in %s", op, err, raw)
			}
		}
	}
	var chans struct{ Channels []messaging.Channel }
	must("channels.list", map[string]any{}, &chans)
	style := func(id string) messaging.Channel {
		for _, c := range chans.Channels {
			if c.ID == id {
				return c
			}
		}
		t.Fatalf("channels.list leaves out %s: %+v", id, chans.Channels)
		return messaging.Channel{}
	}
	listedSubject := func(ch, id string) (messaging.Message, bool) {
		var l listed
		must("messages.list", map[string]any{"channel": ch}, &l)
		for _, m := range l.Messages {
			if m.ID == id {
				return m, true
			}
		}
		return messaging.Message{}, false
	}
	if o.Posts != "" {
		if c := style(o.Posts); c.Style != messaging.StylePosts {
			t.Errorf("channel %s's style is %q, want posts", o.Posts, c.Style)
		}
		var post, reply, edited messaging.Message
		must("message.post", map[string]any{"channel": o.Posts, "key": "suite-post-1", "text": "The field trip is on Friday", "subject": "Field trip"}, &post)
		if post.Subject != "Field trip" {
			t.Errorf("the post's subject is %q, want Field trip", post.Subject)
		}
		must("message.post", map[string]any{"channel": o.Posts, "key": "suite-post-2", "text": "Bring a lunch", "thread": post.ID, "subject": "ignored"}, &reply)
		if reply.Subject != "" {
			t.Errorf("a reply carries the subject %q", reply.Subject)
		}
		if m, ok := listedSubject(o.Posts, post.ID); !ok || m.Subject != "Field trip" {
			t.Errorf("the list gives the post %+v (found %v), want its subject", m, ok)
		}
		must("message.edit", map[string]any{"channel": o.Posts, "id": post.ID, "text": "The field trip moved to Monday"}, &edited)
		if edited.Subject != "Field trip" {
			t.Errorf("an edit without a subject changed it to %q", edited.Subject)
		}
		must("message.edit", map[string]any{"channel": o.Posts, "id": post.ID, "text": "The field trip moved to Monday", "subject": "Field trip moved"}, &edited)
		if edited.Subject != "Field trip moved" {
			t.Errorf("an edit with a subject gave %q, want Field trip moved", edited.Subject)
		}
	}
	if o.Forum != "" {
		c := style(o.Forum)
		if c.Style != messaging.StyleForum || !contains(c.Tags, o.Tag) {
			t.Errorf("channel %s is %q with tags %v, want forum with %s", o.Forum, c.Style, c.Tags, o.Tag)
		}
		var topic, reply messaging.Message
		must("message.post", map[string]any{"channel": o.Forum, "key": "suite-topic-1", "text": "Mitosis or meiosis?", "subject": "Which division halves?", "tags": []string{o.Tag, "no-such-tag"}}, &topic)
		if topic.Subject != "Which division halves?" || len(topic.Tags) != 1 || topic.Tags[0] != o.Tag {
			t.Errorf("the topic came back as %q with tags %v, want its subject and only %s", topic.Subject, topic.Tags, o.Tag)
		}
		must("message.post", map[string]any{"channel": o.Forum, "key": "suite-topic-2", "text": "Meiosis", "thread": topic.ID}, &reply)
		if reply.Subject != "" || len(reply.Tags) != 0 {
			t.Errorf("a reply carries %q %v", reply.Subject, reply.Tags)
		}
		if m, ok := listedSubject(o.Forum, topic.ID); !ok || m.Subject != topic.Subject || len(m.Tags) != 1 {
			t.Errorf("the list gives the topic %+v (found %v), want its subject and tag", m, ok)
		}
		if _, err := call("message.post", map[string]any{"channel": o.Forum, "key": "suite-topic-3", "text": "No title"}); err == nil {
			t.Error("a forum topic without a subject was posted")
		}
	}
}
