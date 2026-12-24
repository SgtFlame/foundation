package conversation

import "github.com/SgtFlame/foundation/backend/features/events"

// Changed says a conversation is new or has a new round, name, mode or
// workspace (forge 15m). It names the conversation and holds nothing of it.
type Changed struct {
	TenantID, OwnerID, ConversationID uint64
}

// BusTenant is the event's tenant (events.Tenanted).
func (c Changed) BusTenant() uint64 { return c.TenantID }

// Changes carries Changed to the owner's open browsers, through the
// conversation.changes query.
type Changes = events.Bus[Changed]

func NewChanges() *Changes {
	return events.NewBus[Changed]()
}

// MaxTitle is how long a conversation's name may be, in characters.
const MaxTitle = 120
