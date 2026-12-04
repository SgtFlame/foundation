package impl

import (
	"sync"

	"github.com/SgtFlame/foundation/backend/features/ai/services/embedservice"
	"github.com/SgtFlame/foundation/backend/features/config"
)

// Option configures the service created by CreateService.
type Option func(*service)

// WithProvider sets the AI provider that embeds the texts.
func WithProvider(provider embedservice.Provider) Option {
	return func(s *service) {
		s.provider = provider
	}
}

// WithConfig gives the service the model catalog and the model policy
// (forge 64f-2), which every call is checked against, and provider the
// catalog's provider of the embedding model ("gemini" when empty).
func WithConfig(reader config.Reader, provider string) Option {
	return func(s *service) {
		s.config, s.providerName = reader, provider
	}
}

// WithBatchSize caps how many texts go to the provider in one call, below the
// provider's own limit.
func WithBatchSize(n int) Option {
	return func(s *service) {
		s.batchSize = n
	}
}

var (
	instance *service
	once     sync.Once
)

// CreateService returns the singleton embedservice.Service. Options are only
// applied by the first call; later calls return the existing instance.
func CreateService(opts ...Option) embedservice.Service {
	once.Do(func() {
		instance = newService(opts...)
	})
	return instance
}

// New returns a service that is not the singleton, for tests that need
// several.
func New(opts ...Option) embedservice.Service {
	return newService(opts...)
}

func newService(opts ...Option) *service {
	s := &service{batchSize: 100}
	for _, opt := range opts {
		opt(s)
	}
	return s
}
