// Package azure is the dns.azure connector type (forge 23k-2): dns.zone@1
// over Azure DNS, signed in as a service principal that needs no more than
// DNS Zone Contributor on one resource group, where new zones are made,
// and on each zone kept elsewhere.
//
// Whose a record set is is kept in its metadata, under axiom: the sets
// scripts/mail-setup.sh of forge writes say axiom=mail there.
package azure

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/azure/arm"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/dns"
	"github.com/SgtFlame/foundation/backend/features/infra/providers"
)

// TypeID is the connector type.
const TypeID = "dns.azure"

// Version is Azure DNS's API version.
const Version = "2018-05-01"

// OwnerKey is the metadata key that says whose a record set is.
const OwnerKey = "axiom"

const settingsSchema = `{"type":"object","properties":{
  "tenantId":{"type":"string","title":"Directory (tenant) id","description":"The Microsoft Entra tenant the service principal is in"},
  "clientId":{"type":"string","title":"Application (client) id","description":"The service principal's application id"},
  "clientSecret":{"type":"secret","title":"Client secret","description":"The service principal's client secret"},
  "subscriptionId":{"type":"string","title":"Subscription","description":"The subscription the zones are in"},
  "resourceGroup":{"type":"string","title":"Resource group","description":"The resource group new zones are made in, such as axiom-dns-global; the service principal needs DNS Zone Contributor on it"},
  "zones":{"type":"string","title":"Zones elsewhere","description":"Zones in other resource groups, as domain=group separated by commas, such as example.com=axiom-core-westus2; the service principal needs DNS Zone Contributor on each"}},
  "required":["tenantId","clientId","clientSecret","subscriptionId","resourceGroup"]}`

// Type is dns.azure.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{dns.ContractRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(settingsSchema),
		Meta: connectors.Meta{Title: "Azure DNS", Description: "Keeps domains' DNS zones in Azure DNS through Azure Resource Manager, signed in as a service principal: implements dns.zone@1. New zones are made in one resource group; zones in others are named. Whose a record set is is kept in its metadata, so one made in the portal is told from Axiom's.", Tags: []string{"infrastructure", "dns", "domain", "azure"}},
	}
}

// Settings are a connection's settings, resolved.
type Settings struct {
	arm.Account
	ResourceGroup string `json:"resourceGroup"`
	Zones         string `json:"zones"`
}

// Impl is the adapter implementation.
func Impl(o arm.Options) adapter.Impl {
	return adapter.Impl{Type: TypeID, Open: func(ctx adapter.Context, conn adapter.Connection) (adapter.Session, error) {
		var st Settings
		if len(conn.Settings) > 0 {
			if err := json.Unmarshal(conn.Settings, &st); err != nil {
				return nil, connectors.Errorf(connectors.CodeInvalid, "the connection's settings are not valid: %v", err)
			}
		}
		b, err := New(st, o)
		if err != nil {
			return nil, err
		}
		return dns.Session{B: b}, nil
	}}
}

// Backend is one connection's zones.
type Backend struct {
	c     *arm.Client
	group string
	named map[string]string // domain → its resource group
}

// New makes a backend from settings.
func New(st Settings, o arm.Options) (*Backend, error) {
	c, err := arm.New(st.Account, o)
	if err != nil {
		return nil, err
	}
	if st.ResourceGroup == "" {
		return nil, connectors.Errorf(connectors.CodeInvalid, "resourceGroup is required")
	}
	b := &Backend{c: c, group: st.ResourceGroup, named: map[string]string{}}
	for _, f := range strings.Split(st.Zones, ",") {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		d, g, ok := strings.Cut(f, "=")
		name, err := dns.ZoneName(d)
		if g = strings.TrimSpace(g); !ok || err != nil || g == "" {
			return nil, connectors.Errorf(connectors.CodeInvalid, "zones: %q is not domain=group, such as example.com=axiom-core-westus2", f)
		}
		b.named[name] = g
	}
	return b, nil
}

func (b *Backend) zones(group string) string {
	return b.c.Subscription() + "/resourceGroups/" + url.PathEscape(group) + "/providers/Microsoft.Network/dnszones"
}

func (b *Backend) path(name string) string {
	g := b.group
	if n, ok := b.named[name]; ok {
		g = n
	}
	return b.zones(g) + "/" + url.PathEscape(name)
}

type zoneDTO struct {
	Name       string `json:"name"`
	Properties struct {
		NameServers []string `json:"nameServers"`
	} `json:"properties"`
}

func (b *Backend) zone(z zoneDTO) dns.Zone {
	name := strings.ToLower(z.Name)
	out := dns.Zone{ID: b.path(name), Name: name, NameServers: []string{}}
	for _, s := range z.Properties.NameServers {
		out.NameServers = append(out.NameServers, strings.TrimSuffix(strings.ToLower(s), "."))
	}
	return out
}

// pages reads every page of a list.
func (b *Backend) pages(ctx context.Context, path string, page func(json.RawMessage) error) error {
	q := url.Values{"api-version": {Version}}
	for {
		var p struct {
			Value    []json.RawMessage `json:"value"`
			NextLink string            `json:"nextLink"`
		}
		if _, err := b.c.Raw(ctx, http.MethodGet, path, q, nil, &p); err != nil {
			return err
		}
		for _, raw := range p.Value {
			if err := page(raw); err != nil {
				return connectors.Errorf(connectors.CodeUnavailable, "Azure's answer does not read: %v", err)
			}
		}
		if p.NextLink == "" {
			return nil
		}
		next, err := url.Parse(p.NextLink)
		if err != nil {
			return connectors.Errorf(connectors.CodeUnavailable, "Azure's answer names no next page")
		}
		path, q = next.Path, next.Query() // on the same host, whatever it names
	}
}

// Check signs in and reads the zones.
func (b *Backend) Check(ctx context.Context) error {
	_, err := b.Zones(ctx)
	return err
}

// Zones are the group's and those named elsewhere.
func (b *Backend) Zones(ctx context.Context) ([]dns.Zone, error) {
	var out []dns.Zone
	err := b.pages(ctx, b.zones(b.group), func(raw json.RawMessage) error {
		var z zoneDTO
		if err := json.Unmarshal(raw, &z); err != nil {
			return err
		}
		if _, elsewhere := b.named[strings.ToLower(z.Name)]; !elsewhere {
			out = append(out, b.zone(z))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for name := range b.named {
		z, err := b.Zone(ctx, name)
		if err != nil {
			return nil, err
		}
		out = append(out, z)
	}
	slices.SortFunc(out, func(x, y dns.Zone) int { return strings.Compare(x.Name, y.Name) })
	return out, nil
}

// Zone reads one zone.
func (b *Backend) Zone(ctx context.Context, name string) (dns.Zone, error) {
	var z zoneDTO
	if _, err := b.c.Do(ctx, http.MethodGet, b.path(name), Version, nil, nil, &z); err != nil {
		return dns.Zone{}, err
	}
	return b.zone(z), nil
}

// Create makes a zone in the group.
func (b *Backend) Create(ctx context.Context, name string) (dns.Zone, error) {
	var z zoneDTO
	_, err := b.c.DoWith(ctx, http.MethodPut, b.path(name), Version, nil, map[string]string{"If-None-Match": "*"}, map[string]any{"location": "global"}, &z)
	if err != nil {
		return dns.Zone{}, err
	}
	return b.zone(z), nil
}

type setProps struct {
	TTL      int               `json:"TTL,omitempty"`
	Metadata map[string]string `json:"metadata"`
	Target   *struct {
		ID string `json:"id,omitempty"`
	} `json:"targetResource,omitempty"`
	A []struct {
		V string `json:"ipv4Address"`
	} `json:"ARecords,omitempty"`
	AAAA []struct {
		V string `json:"ipv6Address"`
	} `json:"AAAARecords,omitempty"`
	CAA []struct {
		Flags int    `json:"flags"`
		Tag   string `json:"tag"`
		Value string `json:"value"`
	} `json:"caaRecords,omitempty"`
	CNAME *struct {
		V string `json:"cname"`
	} `json:"CNAMERecord,omitempty"`
	MX []struct {
		Preference int    `json:"preference"`
		Exchange   string `json:"exchange"`
	} `json:"MXRecords,omitempty"`
	NS []struct {
		V string `json:"nsdname"`
	} `json:"NSRecords,omitempty"`
	SRV []struct {
		Priority int    `json:"priority"`
		Weight   int    `json:"weight"`
		Port     int    `json:"port"`
		Target   string `json:"target"`
	} `json:"SRVRecords,omitempty"`
	TXT []struct {
		V []string `json:"value"`
	} `json:"TXTRecords,omitempty"`
}

type setDTO struct {
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	Etag       string   `json:"etag"`
	Properties setProps `json:"properties"`
}

func (s setDTO) record() dns.Record {
	p := s.Properties
	r := dns.Record{Name: strings.ToLower(s.Name), Type: strings.ToUpper(s.Type[strings.LastIndex(s.Type, "/")+1:]), TTL: p.TTL, Values: []string{}, Owner: p.Metadata[OwnerKey], Revision: s.Etag}
	add := func(v string) { r.Values = append(r.Values, v) }
	if p.Target != nil && p.Target.ID != "" {
		add("alias of " + p.Target.ID[strings.LastIndex(p.Target.ID, "/")+1:])
		r.Owner = ""
		return r
	}
	for _, x := range p.A {
		add(x.V)
	}
	for _, x := range p.AAAA {
		add(x.V)
	}
	for _, x := range p.CAA {
		add(fmt.Sprintf("%d %s %s", x.Flags, x.Tag, x.Value))
	}
	if p.CNAME != nil {
		add(p.CNAME.V)
	}
	for _, x := range p.MX {
		add(fmt.Sprintf("%d %s", x.Preference, x.Exchange))
	}
	for _, x := range p.NS {
		add(x.V)
	}
	for _, x := range p.SRV {
		add(fmt.Sprintf("%d %d %d %s", x.Priority, x.Weight, x.Port, x.Target))
	}
	for _, x := range p.TXT {
		add(strings.Join(x.V, ""))
	}
	// A value the contract would refuse (a null MX) is shown as it is
	if n, err := dns.Normalize(r); err == nil {
		r.Values = n.Values
	}
	return r
}

// Records are the zone's sets, but for its start of authority.
func (b *Backend) Records(ctx context.Context, z dns.Zone) ([]dns.Record, error) {
	out := []dns.Record{}
	err := b.pages(ctx, z.ID+"/recordsets", func(raw json.RawMessage) error {
		var s setDTO
		if err := json.Unmarshal(raw, &s); err != nil {
			return err
		}
		if r := s.record(); r.Type != "SOA" {
			out = append(out, r)
		}
		return nil
	})
	return out, err
}

func (b *Backend) set(z dns.Zone, r dns.Record) string {
	return z.ID + "/" + r.Type + "/" + url.PathEscape(r.Name)
}

// chunk is the most a TXT record's one string holds.
const chunk = 255

func props(r dns.Record, metadata map[string]string) map[string]any {
	p := map[string]any{"TTL": r.TTL, "metadata": metadata}
	var list []any
	num := func(s string) int { n, _ := strconv.Atoi(s); return n }
	for _, v := range r.Values {
		f := strings.Fields(v)
		switch r.Type {
		case "A":
			list = append(list, map[string]any{"ipv4Address": v})
		case "AAAA":
			list = append(list, map[string]any{"ipv6Address": v})
		case "NS":
			list = append(list, map[string]any{"nsdname": v})
		case "CNAME":
			p["CNAMERecord"] = map[string]any{"cname": v}
		case "MX":
			list = append(list, map[string]any{"preference": num(f[0]), "exchange": f[1]})
		case "SRV":
			list = append(list, map[string]any{"priority": num(f[0]), "weight": num(f[1]), "port": num(f[2]), "target": f[3]})
		case "CAA":
			list = append(list, map[string]any{"flags": num(f[0]), "tag": f[1], "value": strings.Join(f[2:], " ")})
		case "TXT":
			var parts []string
			for s := v; s != ""; {
				n := min(len(s), chunk)
				parts, s = append(parts, s[:n]), s[n:]
			}
			list = append(list, map[string]any{"value": parts})
		}
	}
	switch r.Type {
	case "CNAME":
	case "CAA":
		p["caaRecords"] = list
	default:
		p[r.Type+"Records"] = list
	}
	return p
}

// Put writes a set whole over the one read, keeping its other metadata.
func (b *Backend) Put(ctx context.Context, z dns.Zone, r dns.Record) error {
	header := map[string]string{"If-None-Match": "*"}
	meta := map[string]string{}
	if r.Revision != "" {
		header = map[string]string{"If-Match": r.Revision}
		var was setDTO
		if _, err := b.c.Do(ctx, http.MethodGet, b.set(z, r), Version, nil, nil, &was); err != nil {
			if providers.NotFound(err) {
				return connectors.Errorf(connectors.CodeConflict, "%s %s was removed meanwhile", r.Type, r.Name)
			}
			return err
		}
		for k, v := range was.Properties.Metadata {
			meta[k] = v
		}
	}
	delete(meta, OwnerKey)
	if r.Owner != "" {
		meta[OwnerKey] = r.Owner
	}
	_, err := b.c.DoWith(ctx, http.MethodPut, b.set(z, r), Version, nil, header, map[string]any{"properties": props(r, meta)}, nil)
	return err
}

// Delete removes the set as it was read.
func (b *Backend) Delete(ctx context.Context, z dns.Zone, r dns.Record) error {
	_, err := b.c.DoWith(ctx, http.MethodDelete, b.set(z, r), Version, nil, map[string]string{"If-Match": r.Revision}, nil, nil)
	if providers.NotFound(err) {
		return nil
	}
	return err
}
