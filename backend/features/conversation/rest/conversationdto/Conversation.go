package conversationdto

import (
	"encoding/json"
	"time"

	"github.com/SgtFlame/foundation/backend/features/conversation"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
)

type Conversation struct {
	ID              uint64          `json:"id,string"`
	Created         time.Time       `json:"created"`
	Title           string          `json:"title,omitempty"`
	Mode            string          `json:"mode,omitempty"` // the chat.modes id its rounds run in
	LastRoundAt     time.Time       `json:"lastRoundAt"`
	ContextSettings json.RawMessage `json:"contextSettings,omitempty"` // by chat.contextSettings ID
	// Forge 16d: the workspace it belongs to, and the others it is shown
	// in; empty when the server has no workspaces
	Workspace string   `json:"workspace,omitempty"`
	ShownIn   []string `json:"shownIn,omitempty"`
	// Forge 15m: the conversation a branch comes from, and for a search a
	// piece of the first message or reply that holds it
	Branched *Branched `json:"branched,omitempty"`
	Match    string    `json:"match,omitempty"`
	// Forge 15n: when it was deleted, and when it is removed for good
	Deleted     *time.Time `json:"deleted,omitempty"`
	RemovedFrom *time.Time `json:"removedFrom,omitempty"`
}

// Branched is where a branch comes from (forge 15m).
type Branched struct {
	ConversationID uint64 `json:"conversationId,string"`
	RoundID        uint64 `json:"roundId,string"`  // the round it was branched after
	Title          string `json:"title,omitempty"` // the conversation's name now; empty when it has none
}

func ConversationFrom(c conversation.Conversation) Conversation {
	out := Conversation{ID: c.ID, Created: c.CreatedAt, Title: c.Title, Mode: c.Mode, LastRoundAt: c.LastRoundAt}
	if c.ContextSettings != "" {
		out.ContextSettings = json.RawMessage(c.ContextSettings)
	}
	if c.DeletedAt != nil {
		gone := c.DeletedAt.Add(conversation.KeepDeleted)
		out.Deleted, out.RemovedFrom = c.DeletedAt, &gone
	}
	return out
}

// WithSource adds what a branch comes from (forge 15m), given the
// conversations found by id; one that is gone is left out.
func (c Conversation) WithSource(from conversation.Conversation, sources map[uint64]conversation.Conversation) Conversation {
	if source, ok := sources[from.BranchOf]; ok && from.BranchOf != 0 {
		c.Branched = &Branched{ConversationID: source.ID, RoundID: from.BranchRound, Title: source.Title}
	}
	return c
}

// WithPlaces adds the workspaces a conversation is listed in (forge 16d).
func (c Conversation) WithPlaces(p conversationservice.Places) Conversation {
	c.Workspace, c.ShownIn = p.Own, p.ShownIn
	return c
}
