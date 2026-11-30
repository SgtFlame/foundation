package nexus_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/messaging/msgtest"
	"github.com/SgtFlame/foundation/backend/features/nexus"
)

// Forge 26j-4b: guests in a bridged channel. Gus (Cy's account here, a
// guest who never signs in to claim a link) is vouched for by Ana, a Nexus
// administrator, which also makes his personal agent; Bo, a plain user,
// cannot vouch. Gus's mention then runs as that agent, and once his
// account has made guestRunsPerHour requests this hour he is told to wait.
func TestVouchedGuests(t *testing.T) {
	s := newStack(t)
	conn := s.serveChat()
	s.ok(ana, "channel.create", "c-ops", map[string]any{"name": "ops"})
	if res := s.raw(ana, "record.update", "c-ops", map[string]any{"entity": nexus.EntityChannel,
		"set": map[string]any{"bridgeConnection": conn, "bridgeChannel": "general", "botModes": []string{"helper"}}}); res.Common.Code >= 300 {
		t.Fatalf("binding: %s %+v", res.Common.Message, res.Problems)
	}
	roles, _ := s.pol.Roles()
	var admin uint64
	for id, r := range roles {
		if r.App == nexus.AppID && r.AppRole == "admin" {
			admin = id
		}
	}
	if _, err := s.pol.Grant(context.Background(), nil, authz.GrantArgs{UserID: ana, RoleID: admin, Resource: "tenant:1"}); err != nil {
		t.Fatal(err)
	}

	idID := conn + "-u-gus"
	vouch := map[string]any{"connection": conn, "outsideId": "u-gus", "user": fmt.Sprint(cy), "nickname": "Gus"}
	if res := s.raw(bo, "identity.vouch", idID, vouch); res.Common.Code < 300 {
		t.Fatal("Bo vouched for an account")
	}
	s.refused(ana, "identity.vouch", conn+"-u-other", vouch, "<connection>-<outside id>")
	s.ok(ana, "identity.vouch", idID, vouch)
	id := s.get(ana, nexus.EntityIdentity, idID)
	if str(id, "user") != fmt.Sprint(cy) || str(id, "verifiedBy") != fmt.Sprintf("admin:%d", ana) || str(id, "nickname") != "Gus" {
		t.Fatalf("identity: %s", id)
	}
	agents := s.find(ana, nexus.EntityAgent, map[string]any{"person": fmt.Sprint(cy)})
	if len(agents) != 1 || str(agents[0], "personal") != "true" || str(agents[0], "name") != "Gus's agent" {
		t.Fatalf("agents: %v", agents)
	}
	s.refused(ana, "identity.vouch", idID, vouch, "already linked")
	if s.get(bo, nexus.EntityIdentity, idID) != nil {
		t.Fatal("Bo sees Gus's identity")
	}

	// Gus asks; his agent answers, and the request is counted
	s.model.say("Standup is at 10:30.")
	g1 := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-gus", "text": "@u-axiom when is standup?"})["id"])
	if got := s.waitBot(conn, g1, 1, "the answer"); got[0].Text != "Standup is at 10:30." {
		t.Fatalf("answer: %q\n%s", got[0].Text, s.jobLines())
	}
	hour := time.Now().UTC().Format("2006-01-02T15")
	until(t, "the request counted", func() bool { return str(s.get(ana, nexus.EntityIdentity, idID), "runs") == "1" })

	// At the hour's limit he is told to wait, and nothing runs
	if res := s.asService("record.update", idID, map[string]any{"entity": nexus.EntityIdentity, "set": map[string]any{"runsHour": hour, "runs": 20}}); res.Common.Code >= 300 {
		t.Fatalf("setting the count: %s", res.Common.Message)
	}
	g2 := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-gus", "text": "@u-axiom and lunch?"})["id"])
	if got := s.waitBot(conn, g2, 1, "the limit"); !strings.Contains(got[0].Text, "requests for a guest (20)") {
		t.Fatalf("limit: %q", got[0].Text)
	}
	if str(s.get(ana, nexus.EntityIdentity, idID), "runs") != "20" {
		t.Fatal("a refused request was counted")
	}

	// Gus leaves the tenant: his account counts as unlinked, so his next
	// mention gets the link hint and runs nothing
	s.gone.Store(uint64(cy), true)
	g3 := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-gus", "text": "@u-axiom still there?"})["id"])
	if got := s.waitBot(conn, g3, 1, "the link hint"); !strings.Contains(got[0].Text, "Link your Axiom account") {
		t.Fatalf("after leaving: %q", got[0].Text)
	}
	// The hourly prune deletes his link; Ana's, whose person is still here,
	// stays
	s.ok(ana, "identity.vouch", conn+"-u-ana", map[string]any{"connection": conn, "outsideId": "u-ana", "user": fmt.Sprint(ana), "nickname": "Ana"})
	if len(s.find(ana, nexus.EntityIdentity, map[string]any{"outsideId": "u-gus"})) != 1 {
		t.Fatal("Gus's link is not there to prune")
	}
	s.tick("onPruneIdentities")
	for end := time.Now().Add(10 * time.Second); len(s.find(ana, nexus.EntityIdentity, map[string]any{"outsideId": "u-gus"})) > 0; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("Gus's link was not pruned")
		}
	}
	if len(s.find(ana, nexus.EntityIdentity, map[string]any{"outsideId": "u-ana"})) != 1 {
		t.Fatal("a present person's link was pruned")
	}
}
