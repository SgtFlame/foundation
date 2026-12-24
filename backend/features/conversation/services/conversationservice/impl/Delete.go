package impl

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
	"github.com/SgtFlame/foundation/backend/features/retrieval"
	"github.com/SgtFlame/foundation/backend/features/tools"
	"github.com/SgtFlame/foundation/backend/features/usage"
	"gorm.io/gorm"
)

// Delete deletes one of the caller's conversations (forge 15n). Deleting a
// deleted one again changes nothing, so its time to restore it is not
// lengthened.
func (s *service) Delete(args conversationservice.DeleteArgs) conversationservice.DeleteResponse {
	fail := func(f *features.ServiceResponse) conversationservice.DeleteResponse {
		return conversationservice.DeleteResponse{Common: *f}
	}
	if failed := check(args.ServiceArgs, "conversation.write", args.ConversationID); failed != nil {
		return fail(failed)
	}
	c, failed := s.findIn(args.ServiceArgs, s.owned(args.ServiceArgs), args.ConversationID)
	if failed != nil {
		return fail(failed)
	}
	if !args.Forever {
		res := s.kept(args.ServiceArgs).Model(&conversation.Conversation{}).Where("id = ?", c.ID).UpdateColumn("deleted_at", time.Now())
		if res.Error != nil {
			return fail(args.Fail(http.StatusInternalServerError, log.Wrap(res.Error)))
		}
		if res.RowsAffected > 0 {
			s.changed(args.ServiceArgs, c.ID)
		}
		return conversationservice.DeleteResponse{Common: features.OK()}
	}
	// What a running round still writes would outlive its conversation
	var running int64
	err := s.owned(args.ServiceArgs).Model(&conversation.Round{}).
		Where("conversation_id = ? AND status = 0 AND created_at > ?", c.ID, time.Now().Add(-roundWall)).Count(&running).Error
	if err != nil {
		return fail(args.Fail(http.StatusInternalServerError, log.Wrap(err)))
	}
	if running > 0 {
		return fail(args.Fail(http.StatusConflict, log.Code("round_running").New("a reply is still being written: delete the chat for good once it has ended")))
	}
	if _, err := s.remove(args.Context(), c, nil); err != nil {
		return fail(args.Fail(http.StatusInternalServerError, log.Wrap(err)))
	}
	s.changed(args.ServiceArgs, c.ID)
	return conversationservice.DeleteResponse{Common: features.OK()}
}

// Restore brings one of the caller's deleted conversations back, in the
// workspace it was in, else Default. It is idempotent.
func (s *service) Restore(args conversationservice.RestoreArgs) conversationservice.RestoreResponse {
	fail := func(f *features.ServiceResponse) conversationservice.RestoreResponse {
		return conversationservice.RestoreResponse{Common: *f}
	}
	if failed := check(args.ServiceArgs, "conversation.write", args.ConversationID); failed != nil {
		return fail(failed)
	}
	res := s.owned(args.ServiceArgs).Model(&conversation.Conversation{}).
		Where("id = ? AND deleted_at IS NOT NULL", args.ConversationID).UpdateColumn("deleted_at", nil)
	if res.Error != nil {
		return fail(args.Fail(http.StatusInternalServerError, log.Wrap(res.Error)))
	}
	c, failed := s.find(args.ServiceArgs, args.ConversationID)
	if failed != nil {
		return fail(failed)
	}
	if res.RowsAffected > 0 {
		s.changed(args.ServiceArgs, c.ID)
	}
	return conversationservice.RestoreResponse{Common: features.OK(), Conversation: c}
}

// errKept says a conversation was restored, or removed by another process,
// before it could be removed here.
var errKept = errors.New("no longer to be removed")

// remove deletes a conversation's rows and all that holds what was said in
// it: its rounds, the passages they cited, their tool calls, the traces of
// the graphs they ran, and the calls Debug capture kept. The usage records
// stay, which hold counts and costs but no text, and so do the Chronicle
// entries learned in it, which are the person's own. With deletedBefore it
// removes the conversation only if it was deleted before then.
func (s *service) remove(ctx context.Context, c conversation.Conversation, deletedBefore *time.Time) (bool, error) {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// First, so one being restored meanwhile keeps everything
		row := tx.Where("tenant_id = ? AND owner_id = ? AND id = ?", c.TenantID, c.OwnerID, c.ID)
		if deletedBefore != nil {
			row = row.Where("deleted_at < ?", *deletedBefore)
		}
		res := row.Delete(&conversation.Conversation{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errKept
		}
		in := func() *gorm.DB { return tx.Where("tenant_id = ? AND conversation_id = ?", c.TenantID, c.ID) }
		of := func(model any) *gorm.DB { return in().Model(model).Select("id") }
		for _, d := range []struct {
			where *gorm.DB
			model any
		}{
			{tx.Where("tenant_id = ? AND round_id IN (?)", c.TenantID, of(&conversation.Round{})), &retrieval.RoundSegment{}},
			{tx.Where("tenant_id = ? AND run_id IN (?)", c.TenantID, of(&cognition.Run{})), &cognition.Step{}},
			{tx.Where("tenant_id = ? AND record_id IN (?)", c.TenantID, of(&usage.Record{})), &usage.Capture{}},
			{in(), &cognition.Run{}},
			{in(), &tools.ToolCall{}},
			{in(), &conversation.Round{}},
			{in(), &conversation.ConversationWorkspace{}},
		} {
			if err := d.where.Delete(d.model).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, errKept) {
		return false, nil
	}
	return err == nil, err
}

// sweep removes the conversations deleted conversation.KeepDeleted ago, of
// everyone, and says how many.
func (s *service) sweep(ctx context.Context, now time.Time) (int, error) {
	before := now.Add(-conversation.KeepDeleted)
	var due []conversation.Conversation
	if err := s.db.WithContext(ctx).Where("deleted_at < ?", before).Order("deleted_at").Limit(500).Find(&due).Error; err != nil {
		return 0, err
	}
	n := 0
	for _, c := range due {
		removed, err := s.remove(ctx, c, &before)
		if err != nil {
			return n, err
		}
		if removed {
			n++
		}
	}
	return n, nil
}

func (s *service) sweepEvery(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		n, err := s.sweep(ctx, time.Now())
		switch {
		case err != nil && ctx.Err() == nil:
			log.Error(ctx, err, "cannot remove chats deleted long ago")
		case n > 0:
			log.With("count", n).Info(ctx, "removed chats deleted long ago")
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
