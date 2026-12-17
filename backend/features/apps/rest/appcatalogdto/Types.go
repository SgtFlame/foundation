// Package appcatalogdto is the application catalog's wire types (forge 88a).
package appcatalogdto

import (
	"strconv"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps/services/appcatalogservice"
	"github.com/SgtFlame/foundation/backend/features/rest"
)

// Item is an application as one tenant has it.
type Item struct {
	App         string   `json:"app"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Icon        string   `json:"icon,omitempty"`
	Kind        string   `json:"kind"`
	State       string   `json:"state"`
	Offered     bool     `json:"offered"`
	OfferedAll  bool     `json:"offeredAll"`
	OfferedWith string   `json:"offeredWith,omitempty"`
	Contains    []string `json:"contains"`
	Included    bool     `json:"included"`
	Installs    []string `json:"installs"`
	NeededBy    []string `json:"neededBy"`
	Update      bool     `json:"update"`
	Version     int      `json:"version"`
	Grants      int      `json:"grants"`
}

// OfferItem is an application and who it is offered to.
type OfferItem struct {
	App         string   `json:"app"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Icon        string   `json:"icon,omitempty"`
	Kind        string   `json:"kind"`
	Audience    string   `json:"audience"`
	Tenants     []string `json:"tenants"`
}

// ItemsFrom are the items of a List.
func ItemsFrom(items []appcatalogservice.Item) []Item {
	out := make([]Item, len(items))
	for i, it := range items {
		out[i] = Item(it)
	}
	return out
}

// OffersFrom are the items of an Offers.
func OffersFrom(items []appcatalogservice.OfferItem) []OfferItem {
	out := make([]OfferItem, len(items))
	for i, it := range items {
		out[i] = OfferItem{App: it.App, Name: it.Name, Description: it.Description, Icon: it.Icon, Kind: it.Kind, Audience: it.Audience, Tenants: make([]string, len(it.Tenants))}
		for j, t := range it.Tenants {
			out[i].Tenants[j] = strconv.FormatUint(t, 10)
		}
	}
	return out
}

type ListRequest struct {
	TenantID uint64 `json:"tenantId,string"`
}

type ListResponse struct {
	rest.Status
	Apps []Item `json:"apps"`
}

type OffersResponse struct {
	rest.Status
	Apps []OfferItem `json:"apps"`
}

type SetOfferRequest struct {
	App      string   `json:"app"`
	Audience string   `json:"audience"`
	Tenants  []string `json:"tenants"`
}

// ToArgs fails on a tenant id that is no number.
func (r SetOfferRequest) ToArgs(args features.ServiceArgs) (appcatalogservice.SetOfferArgs, error) {
	out := appcatalogservice.SetOfferArgs{ServiceArgs: args, App: r.App, Audience: r.Audience}
	for _, t := range r.Tenants {
		id, err := strconv.ParseUint(t, 10, 64)
		if err != nil {
			return out, err
		}
		out.Tenants = append(out.Tenants, id)
	}
	return out, nil
}

type OfferTenantRequest struct {
	App      string `json:"app"`
	TenantID uint64 `json:"tenantId,string"`
	Offered  bool   `json:"offered"`
}

type InstallRequest struct {
	App      string `json:"app"`
	TenantID uint64 `json:"tenantId,string"`
	Update   bool   `json:"update"`
}

type InstallResponse struct {
	rest.Status
	Installed []string `json:"installed"`
}

type UninstallRequest struct {
	App      string `json:"app"`
	TenantID uint64 `json:"tenantId,string"`
	WithApps bool   `json:"withApps"`
}

type UninstallResponse struct {
	rest.Status
	Uninstalled []string `json:"uninstalled"`
}
