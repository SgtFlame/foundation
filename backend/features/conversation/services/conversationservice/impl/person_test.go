package impl

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/config"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
	"github.com/SgtFlame/foundation/backend/features/conversation/settings"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// A round's mode is told whom it talks to, after its own instructions and
// before the context (forge 15j).
func TestARoundKnowsWhomItTalksTo(t *testing.T) {
	chat := &fakeChat{}
	s, _ := newTestService(t, chat)
	reg := extensions.NewRegistry()
	conversationsettings.Contribute(reg)
	var defaults json.RawMessage
	for _, sec := range config.Sections.All(reg) {
		if sec.ID == conversationsettings.YouID {
			defaults = sec.Defaults
		}
	}
	s.config.(sections)[conversationsettings.YouID] = string(defaults)
	args := features.ServiceArgs{Principal: features.LocalPrincipal()}
	WithDisplayName(func(user uint64) string {
		if user != args.Principal.UserID {
			t.Errorf("reads the name of %d", user)
		}
		return "Tony Richards"
	})(s)
	collect(s.Send(conversationservice.SendArgs{ServiceArgs: args, Text: "hello", Workbench: json.RawMessage(`{"surface":"main"}`)}))
	system := chat.got[0].System
	at := -1
	for _, part := range []string{"Be helpful.", `full name is "Tony Richards"`, `Call them "Tony"`, "friendly colleague", "## Workspace"} {
		i := strings.Index(system, part)
		if i <= at {
			t.Fatalf("%q is missing or out of order in:\n%s", part, system)
		}
		at = i
	}
	if strings.Contains(chat.got[1].System, "Tony") {
		t.Error("the title's call is told the name too")
	}
}
