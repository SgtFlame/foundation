package impl

import (
	"context"
	"sync"

	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	"github.com/SgtFlame/foundation/backend/features/apps/services/appcatalogservice"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"gorm.io/gorm"
)

// Deps are what the service works on, made after the registry.
type Deps struct {
	Projections installs.Projections
	Bus         *bus.Bus
	Registry    *extensions.Registry
	Policy      *authz.Policy
	// Tenant tells whether there is such a tenant.
	Tenant func(ctx context.Context, tenant uint64) (bool, error)
	// Member tells whether the user is a member of the tenant, not a guest.
	Member func(ctx context.Context, tenant, user uint64) (bool, error)
	// Changed announces a change to offers; nil tells nobody.
	Changed func()
}

// Option configures the service created by CreateService.
type Option func(*service)

// WithDB sets the application database, holding the catalog's tables.
func WithDB(gdb *gorm.DB) Option { return func(s *service) { s.db = gdb } }

// WithDeps sets the rest, given late.
func WithDeps(deps func() Deps) Option { return func(s *service) { s.deps = deps } }

var (
	instance *service
	once     sync.Once
)

// CreateService returns the singleton appcatalogservice.Service. Options
// are only applied by the first call; later calls return the existing
// instance.
func CreateService(opts ...Option) appcatalogservice.Service {
	once.Do(func() { instance = newService(opts...) })
	return instance
}

func newService(opts ...Option) *service {
	s := &service{}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// New returns a service of its own, not the singleton, for tests.
func New(opts ...Option) appcatalogservice.Service { return newService(opts...) }
