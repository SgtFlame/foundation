// Package appcatalogservice is the deployment's application catalog (forge
// 88a, documentation/Apps.md › Built in forge 88a): which applications
// there are, which tenants a Super Administrator offers each to, and
// installing and uninstalling them in a tenant the caller administers,
// whether or not they are signed in to it.
package appcatalogservice

import "github.com/SgtFlame/foundation/backend/features"

type Service interface {
	// List is the applications of a tenant: those installed, those offered
	// to it and those it published itself. It needs app.install on the
	// tenant. Who may offer apps sees the ones not offered too.
	List(args ListArgs) ListResponse
	// Offers is every application that can be offered and to whom it is. It
	// needs appCatalog.offer on the application, as SetOffer and
	// OfferTenant do.
	Offers(args OffersArgs) OffersResponse
	// SetOffer offers an application to none, all or selected tenants.
	// Withdrawing an offer uninstalls nothing.
	SetOffer(args SetOfferArgs) SetOfferResponse
	// OfferTenant offers an application to one tenant, or no longer. One
	// offered to all tenants cannot be withdrawn from one of them: 409
	// offered_to_all.
	OfferTenant(args OfferTenantArgs) OfferTenantResponse
	// Install installs an application in a tenant, after the ones it
	// requires, or with Update takes an installed one to the deployment's
	// definitions. 403 app_not_offered when it is not offered there. The
	// caller is given the app's installer role if they are a member.
	Install(args InstallArgs) InstallResponse
	// Uninstall takes an application out of a tenant, keeping its records;
	// 409 app_needed while an installed app requires it. A bundle
	// leaves its apps installed unless WithApps, which takes out those no
	// other installed app requires.
	Uninstall(args UninstallArgs) UninstallResponse
	// Offered tells whether a tenant's people may install an app: one
	// offered to it, or one that is not the catalog's.
	//svc:idempotent
	Offered(args OfferedArgs) OfferedResponse
	// Seeded records that a tenant has the deployment's copies of apps and,
	// with Offer, offers them to it, as when a Super Administrator seeds
	// it. Only service principals may call it.
	Seeded(args SeededArgs) SeededResponse
}

// The states of an application in a tenant.
const (
	StateInstalled = "installed"
	StateAvailable = "available"
	// StateNotOffered is listed only to who may offer it.
	StateNotOffered = "notOffered"
)

// SourceTenant is the kind of an app the tenant made itself.
const SourceTenant = "tenant"

// Item is an application as one tenant has it.
type Item struct {
	App         string
	Name        string
	Description string
	Icon        string
	Kind        string // catalog.Kind…, or tenant for one the tenant made
	State       string
	Offered     bool
	OfferedAll  bool     // to every tenant
	OfferedWith string   // the offered bundle that holds it, by name, when it is not offered itself
	Contains    []string // a bundle's apps, by name
	Included    bool     // comes with the others or the server: neither installed nor uninstalled here
	Installs    []string // the apps installing it would install too, by name: not libraries, nor a bundle's own
	NeededBy    []string // the installed apps that require it, by name
	Update      bool     // the deployment has newer definitions
	Version     int
	Grants      int // the role grants uninstalling it would remove
}

// OfferItem is an application and who it is offered to.
type OfferItem struct {
	App         string
	Name        string
	Description string
	Icon        string
	Kind        string
	Audience    string // none, all or selected
	Tenants     []uint64
}

type ListArgs struct {
	features.ServiceArgs
	TenantID uint64
}

type ListResponse struct {
	Common features.ServiceResponse
	Apps   []Item
}

type OffersArgs struct {
	features.ServiceArgs
}

type OffersResponse struct {
	Common features.ServiceResponse
	Apps   []OfferItem
}

// SetOfferArgs: Tenants count only with the audience selected.
type SetOfferArgs struct {
	features.ServiceArgs
	App      string
	Audience string
	Tenants  []uint64
}

type SetOfferResponse struct {
	Common features.ServiceResponse
}

type OfferTenantArgs struct {
	features.ServiceArgs
	App      string
	TenantID uint64
	Offered  bool
}

type OfferTenantResponse struct {
	Common features.ServiceResponse
}

type InstallArgs struct {
	features.ServiceArgs
	App      string
	TenantID uint64
	Update   bool
}

type InstallResponse struct {
	Common    features.ServiceResponse
	Installed []string // app ids, in the order they were installed
}

type UninstallArgs struct {
	features.ServiceArgs
	App      string
	TenantID uint64
	WithApps bool // a bundle's apps too
}

type UninstallResponse struct {
	Common      features.ServiceResponse
	Uninstalled []string // app ids, in the order they were taken out
}

type OfferedArgs struct {
	features.ServiceArgs
	App      string
	TenantID uint64
}

type OfferedResponse struct {
	Common  features.ServiceResponse
	Offered bool
}

type SeededArgs struct {
	features.ServiceArgs
	TenantID uint64
	Apps     []string
	Offer    bool
}

type SeededResponse struct {
	Common features.ServiceResponse
}
