package impl

import (
	"cmp"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
	"github.com/SgtFlame/foundation/backend/features/text"
	"gorm.io/gorm"
)

// List pages through the principal's conversations, the one with the
// latest round first, so the one continued last opens first; or those
// they deleted, the last one deleted first.
func (s *service) List(args conversationservice.ListArgs) conversationservice.ListResponse {
	if failed := check(args.ServiceArgs, "conversation.read", 0); failed != nil {
		return conversationservice.ListResponse{Common: *failed}
	}
	limit := args.Limit
	switch {
	case limit <= 0:
		limit = 5
	case limit > 50:
		limit = 50
	}
	q, by := s.kept(args.ServiceArgs), "last_round_at"
	if args.Deleted {
		q, by = s.owned(args.ServiceArgs).Where("deleted_at IS NOT NULL"), "deleted_at"
	}
	ids, wired, failed := s.workspaceIDs(args.ServiceArgs)
	if failed != nil {
		return conversationservice.ListResponse{Common: *failed}
	}
	// One workspace's conversations (forge 16d): the one named, else
	// Default unless only some conversations are asked for
	if ws := strings.TrimSpace(args.Workspace); wired && !args.AllWorkspaces && !args.Deleted && (ws != "" || len(args.IDs) == 0) {
		if ws == "" {
			ws = conversation.DefaultWorkspace
		}
		if failed := knownWorkspace(args.ServiceArgs, ids, ws); failed != nil {
			return conversationservice.ListResponse{Common: *failed}
		}
		if ws == conversation.DefaultWorkspace && args.Before == 0 {
			s.settle(args.ServiceArgs, ids)
		}
		q = s.inWorkspace(args.ServiceArgs, q, ws, ids)
	}
	if len(args.IDs) > 0 {
		q = q.Where("id IN ?", args.IDs)
	}
	search := strings.TrimSpace(args.Search)
	if utf8.RuneCountInString(search) > maxSearch {
		return conversationservice.ListResponse{Common: *args.Fail(http.StatusBadRequest,
			log.Code("search_too_long").Errorf("search for at most %d characters", maxSearch))}
	}
	if search != "" {
		held := s.owned(args.ServiceArgs).Model(&conversation.Round{}).Select("conversation_id").Where(s.holds(search, "text", "reply"))
		q = q.Where(s.db.Where(s.holds(search, "title")).Or("id IN (?)", held))
	}
	if args.Before != 0 {
		// The database compares the times it stored, never one that
		// travelled through Go
		at := s.owned(args.ServiceArgs).Model(&conversation.Conversation{}).Select(by).Where("id = ?", args.Before)
		same := s.owned(args.ServiceArgs).Model(&conversation.Conversation{}).Select(by).Where("id = ?", args.Before)
		q = q.Where(s.db.Where(by+" < (?)", at).Or(by+" = (?) AND id < ?", same, args.Before))
	}
	var list []conversation.Conversation
	if err := q.Order(by + " DESC, id DESC").Limit(limit + 1).Find(&list).Error; err != nil {
		return conversationservice.ListResponse{Common: *args.Fail(http.StatusInternalServerError, log.Wrap(err))}
	}
	resp := conversationservice.ListResponse{Common: features.OK(), Conversations: list, More: len(list) > limit}
	if resp.More {
		resp.Conversations = list[:limit]
	}
	if wired {
		places, err := s.placesOf(args.ServiceArgs, resp.Conversations, ids)
		if err != nil {
			return conversationservice.ListResponse{Common: *args.Fail(http.StatusInternalServerError, log.Wrap(err))}
		}
		resp.Places = places
	}
	var err error
	if resp.Sources, err = s.sourcesOf(args.ServiceArgs, resp.Conversations); err == nil && search != "" {
		resp.Matches, err = s.matchesOf(args.ServiceArgs, resp.Conversations, search)
	}
	if err != nil {
		return conversationservice.ListResponse{Common: *args.Fail(http.StatusInternalServerError, log.Wrap(err))}
	}
	return resp
}

const (
	maxSearch   = 200 // characters
	matchBefore = 20  // characters of a match's piece before what was searched for
	matchRunes  = 160 // characters of a match's piece
)

// holds is the condition that one of columns holds search, whatever its
// case (for letters beyond ASCII, as far as the database lowers them).
func (s *service) holds(search string, columns ...string) *gorm.DB {
	like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(search) + "%"
	q := s.db.Session(&gorm.Session{NewDB: true})
	for _, c := range columns {
		q = q.Or("LOWER("+c+`) LIKE LOWER(?) ESCAPE '\'`, like)
	}
	return q
}

// sourcesOf reads the conversations the branches in list come from.
func (s *service) sourcesOf(args features.ServiceArgs, list []conversation.Conversation) (map[uint64]conversation.Conversation, error) {
	out := map[uint64]conversation.Conversation{}
	var ids []uint64
	for _, c := range list {
		if c.BranchOf != 0 {
			ids = append(ids, c.BranchOf)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	var sources []conversation.Conversation
	if err := s.kept(args).Where("id IN ?", ids).Find(&sources).Error; err != nil {
		return nil, err
	}
	for _, c := range sources {
		out[c.ID] = c
	}
	return out, nil
}

// matchesOf is where each conversation first says search.
func (s *service) matchesOf(args features.ServiceArgs, list []conversation.Conversation, search string) (map[uint64]string, error) {
	out := map[uint64]string{}
	for _, c := range list {
		var rounds []conversation.Round
		err := s.owned(args).Select("text", "reply").Where("conversation_id = ?", c.ID).Where(s.holds(search, "text", "reply")).
			Order("id").Limit(1).Find(&rounds).Error
		if err != nil {
			return nil, err
		}
		for _, r := range rounds {
			// Without its Markdown, unless what was found is in the marks
			piece := pieceAround(r.Text, search)
			if piece == "" {
				piece = cmp.Or(pieceAround(text.Plain(r.Reply, 0), search), pieceAround(r.Reply, search))
			}
			if piece != "" {
				out[c.ID] = piece
			}
		}
	}
	return out, nil
}

// pieceAround is the part of said around the first search, on one line;
// empty when it does not hold it.
func pieceAround(said, search string) string {
	runes := []rune(said)
	find := []rune(search)
	at := -1
	for i := 0; i+len(find) <= len(runes); i++ {
		if strings.EqualFold(string(runes[i:i+len(find)]), search) {
			at = i
			break
		}
	}
	if at < 0 {
		return ""
	}
	from := max(0, at-matchBefore)
	to := min(len(runes), from+max(matchRunes, matchBefore+len(find)))
	piece := strings.Join(strings.Fields(string(runes[from:to])), " ")
	if from > 0 {
		piece = "…" + piece
	}
	if to < len(runes) {
		piece += "…"
	}
	return piece
}
