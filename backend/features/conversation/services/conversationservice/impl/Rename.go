package impl

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
)

// Rename names one of the caller's conversations (forge 15m). It is
// idempotent, and from then on no mode graph names the conversation.
func (s *service) Rename(args conversationservice.RenameArgs) conversationservice.RenameResponse {
	fail := func(f *features.ServiceResponse) conversationservice.RenameResponse {
		return conversationservice.RenameResponse{Common: *f}
	}
	if failed := check(args.ServiceArgs, "conversation.write", args.ConversationID); failed != nil {
		return fail(failed)
	}
	title := strings.Join(strings.Fields(args.Title), " ")
	switch {
	case title == "":
		return fail(args.Fail(http.StatusBadRequest, log.Code("empty_title").New("give the chat a name")))
	case utf8.RuneCountInString(title) > conversation.MaxTitle:
		return fail(args.Fail(http.StatusBadRequest, log.Code("title_too_long").Errorf("a chat's name is at most %d characters", conversation.MaxTitle)))
	}
	c, failed := s.find(args.ServiceArgs, args.ConversationID)
	if failed != nil {
		return fail(failed)
	}
	if c.Title != title || !c.Renamed {
		c.Title, c.Renamed = title, true
		if err := s.owned(args.ServiceArgs).Model(&c).Select("Title", "Renamed").Updates(&c).Error; err != nil {
			return fail(args.Fail(http.StatusInternalServerError, log.Wrap(err)))
		}
		s.changed(args.ServiceArgs, c.ID)
	}
	return conversationservice.RenameResponse{Common: features.OK(), Conversation: c}
}
