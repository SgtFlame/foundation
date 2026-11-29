package nexus_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

// readChannel is the nexus.readChannel tool as a user's round has it.
func (s *stack) readChannel(as uint64, args map[string]any) tools.Result {
	s.t.Helper()
	for _, t := range installs.InstalledTools(user(as), s.reg, s.install) {
		if t.ID == "nexus.readChannel" {
			raw, _ := json.Marshal(args)
			res, err := t.Run(tools.Call{ServiceArgs: user(as), Args: raw})
			if err != nil {
				s.t.Fatalf("nexus.readChannel: %v", err)
			}
			return res
		}
	}
	s.t.Fatal("there is no nexus.readChannel tool")
	return tools.Result{}
}

// The main chat catches up on a channel (forge 26j-1): each message is a
// passage it cites, opening the channel at that message; a time range
// narrows them; a channel the caller may not read is refused.
func TestReadChannelTool(t *testing.T) {
	s := newStack(t)
	s.ok(ana, "channel.create", "c1", map[string]any{"name": "design"})
	s.ok(bo, "channel.join", "c1", nil)
	s.ok(ana, "message.post", "m1", map[string]any{"channel": "c1", "text": "Mockups are up"})
	s.ok(bo, "message.post", "m2", map[string]any{"channel": "c1", "text": "Ship it Friday"})
	s.ok(ana, "message.post", "m3", map[string]any{"channel": "c1", "text": "oops"})
	s.ok(ana, "message.delete", "m3", nil)
	s.settle()

	res := s.readChannel(ana, map[string]any{"channel": "c1"})
	if !strings.Contains(res.Summary, "3 messages in #design") {
		t.Fatalf("summary: %q", res.Summary)
	}
	if ms, _ := res.Content["messages"].([]any); len(ms) != 3 || res.Content["passages"] != 2 {
		t.Fatalf("content: %v", res.Content)
	}
	if len(res.Segments) != 2 {
		t.Fatalf("a deleted message is cited: %+v", res.Segments)
	}
	p := res.Segments[1]
	if p.SourceID != "app:nexus" || p.ID != "m2" || p.Text != "Ship it Friday" || p.Location.Link != "workbench:nexusChannel/c1?message=m2" ||
		p.Location.Entity != nexus.EntityMessage || p.Location.RecordID != "m2" || !strings.HasPrefix(p.Title, "#design › ") || strings.Count(p.Title, ":") != 1 {
		t.Fatalf("Bo's message as a passage: %+v", p)
	}

	// Since the second message: the first is left out
	var since string
	_ = json.Unmarshal(s.get(ana, nexus.EntityMessage, "m2")["createdAt"], &since)
	if since == "" {
		t.Fatal("the message has no createdAt")
	}
	res = s.readChannel(ana, map[string]any{"channel": "c1", "since": since})
	if len(res.Segments) != 1 || res.Segments[0].ID != "m2" {
		t.Fatalf("since %s: %+v", since, res.Segments)
	}
	res = s.readChannel(ana, map[string]any{"channel": "c1", "until": since})
	if len(res.Segments) != 2 || res.Segments[0].ID != "m1" {
		t.Fatalf("until %s: %+v", since, res.Segments)
	}

	// A private channel is refused to an outsider, with nothing to cite
	s.ok(ana, "channel.create", "p1", map[string]any{"name": "secret", "private": true})
	s.settle()
	res = s.readChannel(cy, map[string]any{"channel": "p1"})
	if len(res.Segments) != 0 || !strings.Contains(res.Content["error"].(string), "no channel p1") {
		t.Fatalf("an outsider reads a private channel: %+v", res)
	}
}
