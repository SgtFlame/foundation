package impl

import (
	"context"
	"github.com/SgtFlame/foundation/backend/features/services"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
	"github.com/SgtFlame/foundation/backend/features/cognition/engine"
	"github.com/SgtFlame/foundation/backend/features/config"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	"github.com/SgtFlame/foundation/backend/features/conversation/services/conversationservice"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"gorm.io/gorm"
)

// Option configures the service created by CreateService.
type Option func(*service)

// WithDB sets the database holding the conversations.
func WithDB(gdb *gorm.DB) Option {
	return func(s *service) {
		s.db = gdb
	}
}

// WithChat sets the chat service that generates the replies.
func WithChat(chat chatservice.Service) Option {
	return func(s *service) {
		s.chat = chat
	}
}

// WithConfig sets where the chat section, the levels, the model catalog and
// the context defaults are read from.
func WithConfig(reader config.Reader) Option {
	return func(s *service) {
		s.config = reader
	}
}

// WithEngine sets the Cognition engine that runs each round's mode graph.
func WithEngine(e *engine.Engine) Option {
	return func(s *service) {
		s.engine = e
	}
}

// WithRegistry sets the registry holding the chat.contextProvider contributions.
func WithRegistry(reg *extensions.Registry) Option {
	return func(s *service) {
		s.registry = reg
	}
}

// WithActivity sets where a round reads the person's recent gestures
// (forge 15d); without it no activity is sent.
func WithActivity(read conversation.ActivityReader) Option {
	return func(s *service) {
		s.activity = read
	}
}

// WithDisplayName sets how a round reads the display name of the person it
// talks to (forge 15j); empty for one who has none.
func WithDisplayName(name func(user uint64) string) Option {
	return func(s *service) {
		s.displayName = name
	}
}

// WithWorkspaces sets how a round reads the workspace it was sent from
// (forge 16c); without it rounds have no workspace and search as before.
func WithWorkspaces(read conversation.WorkspaceReader) Option {
	return func(s *service) {
		s.workspaces = read
	}
}

// WithWorkspaceList sets how the caller's workspaces are listed (forge
// 16d); without it conversations are listed in none and cannot be moved.
func WithWorkspaceList(list conversation.WorkspaceList) Option {
	return func(s *service) {
		s.workspaceList = list
	}
}

// WithChanges sets the bus that carries which conversations changed to
// their owner's browsers (forge 15m: the conversation.changes query).
func WithChanges(changes *conversation.Changes) Option {
	return func(s *service) {
		s.changes = changes
	}
}

// WithSweep removes conversations deleted conversation.KeepDeleted ago for
// good, now and every hour until ctx ends (forge 15n). Every process may
// do it: a conversation is removed once, by whichever comes first.
func WithSweep(ctx context.Context) Option {
	return func(s *service) {
		s.sweeping = ctx
	}
}

// WithCalls makes Answer reach a round waiting in another process (forge
// 21c): each waiting call is also served on its services.WaitSubject with
// opts (how the server trusts its callers), and an answer for a call not
// waiting here is sent there with c.
func WithCalls(c *services.Client, opts ...services.ServerOption) Option {
	return func(s *service) {
		s.calls, s.callOpts = c, opts
	}
}

var (
	instance *service
	once     sync.Once
)

// CreateService returns the singleton conversationservice.Service. Options
// are only applied by the first call; later calls return the existing instance.
func CreateService(opts ...Option) conversationservice.Service {
	once.Do(func() {
		instance = newService(opts...)
	})
	return instance
}

// New returns a service of its own, apart from the singleton, for tests
// that run several stacks in one process (forge 06h's golden tests).
func New(opts ...Option) conversationservice.Service {
	return newService(opts...)
}

func newService(opts ...Option) *service {
	s := &service{registry: extensions.NewRegistry(), waiting: map[string]*waiting{}}
	for _, opt := range opts {
		opt(s)
	}
	if s.sweeping != nil && s.db != nil {
		go s.sweepEvery(s.sweeping, time.Hour)
	}
	return s
}
