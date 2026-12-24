package impl

import (
	"strings"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/config"
	"github.com/SgtFlame/foundation/backend/features/conversation/settings"
)

// aboutPerson is what a round's mode is told about the person it talks to
// (forge 15j): their display name, what to call them and the tone they
// chose, by the chat.you section. A round goes on without it when it
// cannot be made.
func (s *service) aboutPerson(args features.ServiceArgs) string {
	you, err := config.Read[conversationsettings.You](s.config, args, conversationsettings.YouID)
	if err != nil {
		return ""
	}
	var name string
	if s.displayName != nil && args.Principal.Kind == features.PrincipalUser {
		name = s.displayName(args.Principal.UserID)
	}
	text, err := you.Render(name)
	if err != nil {
		log.Warn(args.Context(), "the chat.you instructions cannot be rendered, so the round goes without them: %v", err)
		return ""
	}
	return text
}

// withPerson is a mode's instructions followed by what it is told about
// the person.
func withPerson(system, person string) string {
	if person == "" {
		return system
	}
	return strings.TrimSpace(system) + "\n\n" + person
}
