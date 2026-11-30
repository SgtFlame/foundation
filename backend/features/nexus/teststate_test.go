package nexus_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/live/subscribe"
	"github.com/SgtFlame/foundation/backend/features/messaging/msgtest"
)

// The Messaging test server's page follows msgtest.state (forge 26f-1): a
// snapshot of the workspace, then each change made from outside, here Dana
// posting as if at the service. Someone who may not use the connection
// gets no state.
func TestTestServerState(t *testing.T) {
	s := newStack(t)
	conn := s.serveChat()
	state := &sink{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	args := user(features.LocalUserID)
	args.Ctx = ctx
	params, _ := json.Marshal(map[string]any{"connection": conn})
	if fail := s.subs.Open(subscribe.OpenArgs{ServiceArgs: args, Query: msgtest.StateQuery, Params: params, Sink: state}); fail != nil {
		t.Fatal(fail.Message)
	}
	text := func() string {
		state.mu.Lock()
		defer state.mu.Unlock()
		raw, _ := json.Marshal(state.value)
		return string(raw)
	}
	until(t, "the workspace's snapshot", func() bool { return strings.Contains(text(), `"general"`) && strings.Contains(text(), `"u-dana"`) })
	s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-dana", "text": "Posted by hand from the page"})
	until(t, "the post in the state", func() bool { return strings.Contains(text(), "Posted by hand from the page") })

	if _, _, fail := s.subs.Once(user(bo), msgtest.StateQuery, params); fail == nil {
		t.Fatal("Bo read a connection he may not use")
	}
}
