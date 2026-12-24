package impl

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/retrieval"
	"github.com/SgtFlame/foundation/backend/features/tools"
	"gorm.io/gorm"
)

// Branch starts a conversation from one of the caller's rounds (forge
// 15m): copies of its conversation's rounds up to and including it, with
// what they cited and their tool calls, so the new conversation continues
// from there and the old one stays as it is.
//
// What is not copied: the write tools always allowed there (the branch
// asks again), and 👍 or 👎, which were counted once already.
func (s *service) Branch(args conversationservice.BranchArgs) conversationservice.BranchResponse {
	fail := func(f *features.ServiceResponse) conversationservice.BranchResponse {
		return conversationservice.BranchResponse{Common: *f}
	}
	if failed := check(args.ServiceArgs, "conversation.write", 0); failed != nil {
		return fail(failed)
	}
	var at conversation.Round
	err := s.owned(args.ServiceArgs).First(&at, args.RoundID).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return fail(args.Fail(http.StatusNotFound, log.Code("round_not_found").With("roundId", args.RoundID).New("there is no such round")))
	case err != nil:
		return fail(args.Fail(http.StatusInternalServerError, log.Wrap(err)))
	case at.Status == 0:
		return fail(args.Fail(http.StatusConflict, log.Code("round_running").New("the reply has not ended yet: branch once it has")))
	}
	source, failed := s.find(args.ServiceArgs, at.ConversationID)
	if failed != nil {
		return fail(failed)
	}
	ids, wired, failed := s.workspaceIDs(args.ServiceArgs)
	if failed != nil {
		return fail(failed)
	}
	ws := strings.TrimSpace(args.Workspace)
	if ws == "" {
		ws = conversation.DefaultWorkspace
	}
	if wired {
		if failed := knownWorkspace(args.ServiceArgs, ids, ws); failed != nil {
			return fail(failed)
		}
	}

	p := args.Principal
	branch := conversation.Conversation{
		Tenanted: db.TenantOf(p), Owned: db.OwnedBy(p),
		ContextSettings: source.ContextSettings, Mode: source.Mode, LastRoundAt: time.Now(), WorkspaceID: ws,
		BranchOf: source.ID, BranchRound: at.ID,
	}
	err = s.db.WithContext(args.Context()).Transaction(func(tx *gorm.DB) error {
		mine := func() *gorm.DB { return tx.Where("tenant_id = ? AND owner_id = ?", p.TenantID, p.UserID) }
		if source.Title != "" {
			base := branchSuffix.ReplaceAllString(source.Title, "")
			var taken []string
			if err := mine().Model(&conversation.Conversation{}).Where("branch_of <> 0").Pluck("title", &taken).Error; err != nil {
				return err
			}
			branch.Title = branchTitle(base, taken)
		}
		if err := tx.Create(&branch).Error; err != nil {
			return err
		}
		var rounds []conversation.Round
		if err := mine().Where("conversation_id = ? AND id <= ? AND status <> 0", source.ID, at.ID).Order("id").Find(&rounds).Error; err != nil {
			return err
		}
		copied := make(map[uint64]uint64, len(rounds)) // a round's id to its copy's
		olds := make([]uint64, len(rounds))
		for i := range rounds {
			r := &rounds[i]
			olds[i] = r.ID
			r.ID = features.NewTSID() // rising, so the copies keep their order
			copied[olds[i]] = r.ID
			r.ConversationID = branch.ID
			if r.Feedback != string(retrieval.FeedbackIgnore) {
				r.Feedback = ""
			}
		}
		if err := tx.CreateInBatches(&rounds, 50).Error; err != nil {
			return err
		}
		var segments []retrieval.RoundSegment
		if err := tx.Where("tenant_id = ? AND round_id IN ?", p.TenantID, olds).Order("id").Find(&segments).Error; err != nil {
			return err
		}
		for i := range segments {
			segments[i].ID, segments[i].RoundID = features.NewTSID(), copied[segments[i].RoundID]
		}
		if len(segments) > 0 {
			if err := tx.CreateInBatches(&segments, 50).Error; err != nil {
				return err
			}
		}
		var calls []tools.ToolCall
		if err := mine().Where("round_id IN ?", olds).Order("id").Find(&calls).Error; err != nil {
			return err
		}
		for i := range calls {
			calls[i].ID, calls[i].RoundID, calls[i].ConversationID = features.NewTSID(), copied[calls[i].RoundID], branch.ID
		}
		if len(calls) > 0 {
			return tx.CreateInBatches(&calls, 50).Error
		}
		return nil
	})
	if err != nil {
		return fail(args.Fail(http.StatusInternalServerError, log.Wrap(err)))
	}
	s.changed(args.ServiceArgs, branch.ID)
	resp := conversationservice.BranchResponse{Common: features.OK(), Conversation: branch, Source: source}
	if wired {
		resp.Places = conversationservice.Places{Own: ws}
	}
	return resp
}

var branchSuffix = regexp.MustCompile(` \(branch(?: \d+)?\)$`)

// branchTitle is base with (branch), or the first (branch n) not taken.
func branchTitle(base string, taken []string) string {
	for n := 1; ; n++ {
		suffix := " (branch)"
		if n > 1 {
			suffix = fmt.Sprintf(" (branch %d)", n)
		}
		name := []rune(base)
		if room := conversation.MaxTitle - len(suffix); len(name) > room {
			name = name[:room]
		}
		if title := string(name) + suffix; !slices.Contains(taken, title) {
			return title
		}
	}
}
