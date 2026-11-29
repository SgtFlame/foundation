package impl

import (
	"sync"

	"github.com/SgtFlame/foundation/backend/features/identity/services/tenantservice"
	"gorm.io/gorm"
)

// Option configures the service created by CreateService.
type Option func(*service)

// WithDB sets the application database, holding identity's tables.
func WithDB(gdb *gorm.DB) Option {
	return func(s *service) {
		s.db = gdb
	}
}

// WithMaxGuests sets how many guests a tenant may have (forge 26j-4a; 20
// by default, until a subscription plan sets it, iteration 55).
func WithMaxGuests(n int) Option {
	return func(s *service) {
		s.maxGuests = n
	}
}

var (
	instance *service
	once     sync.Once
)

// CreateService returns the singleton tenantservice.Service. Options are
// only applied by the first call; later calls return the existing instance.
func CreateService(opts ...Option) tenantservice.Service {
	once.Do(func() {
		instance = newService(opts...)
	})
	return instance
}

func newService(opts ...Option) *service {
	s := &service{maxGuests: 20}
	for _, opt := range opts {
		opt(s)
	}
	return s
}
