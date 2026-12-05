package nexus_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

// tool runs one of the app's tools as a user's round has it.
func (s *stack) tool(as uint64, name string, args map[string]any) tools.Result {
	s.t.Helper()
	for _, t := range installs.InstalledTools(user(as), s.reg, s.install) {
		if t.ID == name {
			raw, _ := json.Marshal(args)
			res, err := t.Run(tools.Call{ServiceArgs: user(as), Args: raw})
			if err != nil {
				s.t.Fatalf("%s: %v", name, err)
			}
			return res
		}
	}
	s.t.Fatalf("there is no %s tool", name)
	return tools.Result{}
}

// Forge 26k-4b: a listening agent in a forum hears new topics only and
// answers one nobody has answered, as a proposed reply under the topic,
// offered nexus.similarTopics to flag duplicates; readChannel reads one
// topic with its replies.
func TestForumAgents(t *testing.T) {
	s := newStack(t)
	s.ok(ana, "channel.create", "help", map[string]any{"name": "help", "style": "forum", "tags": []any{"biology"}})
	s.ok(ana, "board.create", "hw", map[string]any{"channel": "help", "name": "Homework help"})
	s.ok(bo, "channel.join", "help", nil)
	res := s.record(ana, "record.create", "", map[string]any{"entity": nexus.EntityAgent, "values": map[string]any{
		"name": "Tutor", "instructions": "Answer homework questions.", "level": "fast", "listens": true, "listenSeconds": 1, "autonomy": "propose"}})
	if res.Common.Code >= 300 {
		t.Fatalf("making the agent: %s %+v", res.Common.Message, res.Problems)
	}
	agentID := res.Target
	s.ok(ana, "channel.addAgent", "help", map[string]any{"agent": agentID})
	until(t, "the tutor's membership", func() bool { return s.get(ana, nexus.EntityMember, "help-"+agentID) != nil })

	// A new topic: the tutor answers it under the topic, proposed
	s.model.say("Meiosis halves the chromosomes: two divisions, four cells.")
	s.ok(bo, "message.post", "t1", map[string]any{"channel": "help", "board": "hw", "subject": "Which division halves the chromosomes?", "text": "Mitosis or meiosis? I mix them up.", "tags": []any{"biology"}})
	answer := "heard-t1-" + agentID
	untilJobs(t, s, "the tutor's answer", func() bool { return s.get(ana, nexus.EntityMessage, answer) != nil })
	a := s.get(ana, nexus.EntityMessage, answer)
	if str(a, "parent") != "t1" || str(a, "proposed") != "true" || !strings.Contains(str(a, "text"), "Meiosis") {
		t.Fatalf("the tutor's answer: %v", a)
	}
	p := s.model.seen()[0]
	for _, want := range []string{"A new topic nobody has answered", "Which division halves the chromosomes? [biology]", "Mitosis or meiosis?", "nexus.similarTopics", "exclude t1"} {
		if !strings.Contains(p, want) {
			t.Errorf("the new topic's prompt lacks %q:\n%s", want, p)
		}
	}

	// A reply is not heard, nor a topic someone answered before the tutor ran
	s.ok(bo, "message.post", "r1", map[string]any{"channel": "help", "parent": "t1", "text": "Thanks, that helps."})
	s.ok(bo, "message.post", "t2", map[string]any{"channel": "help", "board": "hw", "subject": "Is a virus alive?", "text": "Asking for a debate."})
	s.ok(ana, "message.post", "r2", map[string]any{"channel": "help", "parent": "t2", "text": "That is the debate."})
	time.Sleep(3 * time.Second)
	if n := len(s.model.seen()); n != 1 {
		t.Errorf("the model was asked %d times, want 1 (replies and answered topics are not heard)", n)
	}

	// nexus.similarTopics finds the earlier topic, leaving out the one named
	s.ok(bo, "message.post", "t3", map[string]any{"channel": "help", "board": "hw", "subject": "Chromosomes halved: which division?", "text": "Which division halves the chromosomes?"})
	s.settle()
	var found []string
	until(t, "the similar topics", func() bool {
		r := s.tool(ana, "nexus.similarTopics", map[string]any{"channel": "help", "text": "Which division halves the chromosomes?", "exclude": "t3"})
		found = nil
		ts, _ := r.Content["topics"].([]any)
		for _, x := range ts {
			found = append(found, fmt.Sprint(x.(map[string]any)["id"]))
		}
		return len(found) > 0 && found[0] == "t1"
	})
	for _, id := range found {
		if id == "t3" || id == "r1" {
			t.Errorf("similar topics hold %s: %v", id, found)
		}
	}

	// readChannel reads one topic with its replies
	rc := s.readChannel(ana, map[string]any{"channel": "help", "topic": "t1"})
	ms, _ := rc.Content["messages"].([]any)
	if len(ms) < 2 || fmt.Sprint(ms[0].(map[string]any)["subject"]) != "Which division halves the chromosomes?" || !strings.Contains(rc.Summary, "› Which division halves") {
		t.Fatalf("readChannel of a topic: %q %v", rc.Summary, ms)
	}
	if fmt.Sprint(ms[1].(map[string]any)["id"]) == "t2" {
		t.Errorf("readChannel of a topic holds another topic: %v", ms)
	}
}
