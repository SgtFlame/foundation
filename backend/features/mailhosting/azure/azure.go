// Package azure is the mail.azure connector type (forge 23k-3):
// mail.hosting@1 over Azure Communication Services, signed in as a service
// principal that is a Contributor on the one resource group
// scripts/mail-setup.sh of forge made for mail. Azure only sends; it
// receives nothing.
package azure

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/azure/arm"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/dns"
	"github.com/SgtFlame/foundation/backend/features/mailhosting"
)

// TypeID is the connector type.
const TypeID = "mail.azure"

// Version is Azure Communication Services' API version.
const Version = "2025-09-01"

const settingsSchema = `{"type":"object","properties":{
  "tenantId":{"type":"string","title":"Directory (tenant) id","description":"The Microsoft Entra tenant the service principal is in"},
  "clientId":{"type":"string","title":"Application (client) id","description":"The service principal's application id"},
  "clientSecret":{"type":"secret","title":"Client secret","description":"The service principal's client secret"},
  "subscriptionId":{"type":"string","title":"Subscription","description":"The subscription the services are in"},
  "resourceGroup":{"type":"string","title":"Resource group","description":"The resource group of the mail services, such as axiom-mail-global; the service principal needs Contributor on it"},
  "service":{"type":"string","title":"Service","description":"The name of the email service and of the communication service that sends for it, which are named alike"}},
  "required":["tenantId","clientId","clientSecret","subscriptionId","resourceGroup","service"]}`

// Type is mail.azure.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{mailhosting.ContractRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(settingsSchema),
		Meta: connectors.Meta{Title: "Azure mail", Description: "Prepares Azure Communication Services to send mail for domains, through Azure Resource Manager as a service principal: implements mail.hosting@1. scripts/mail-setup.sh makes the services and this connection.", Tags: []string{"infrastructure", "mail", "domain", "azure"}},
	}
}

// Settings are a connection's settings, resolved.
type Settings struct {
	arm.Account
	ResourceGroup string `json:"resourceGroup"`
	Service       string `json:"service"`
}

// Impl is the adapter implementation.
func Impl(o arm.Options) adapter.Impl {
	return adapter.Impl{Type: TypeID, Open: func(_ adapter.Context, conn adapter.Connection) (adapter.Session, error) {
		var st Settings
		if len(conn.Settings) > 0 {
			if err := json.Unmarshal(conn.Settings, &st); err != nil {
				return nil, connectors.Errorf(connectors.CodeInvalid, "the connection's settings are not valid: %v", err)
			}
		}
		c, err := arm.New(st.Account, o)
		if err != nil {
			return nil, err
		}
		if st.ResourceGroup == "" || st.Service == "" {
			return nil, connectors.Errorf(connectors.CodeInvalid, "resourceGroup and service are required")
		}
		root := c.Subscription() + "/resourceGroups/" + url.PathEscape(st.ResourceGroup) + "/providers/Microsoft.Communication/"
		return mailhosting.Session{B: &backend{c: c, email: root + "emailServices/" + url.PathEscape(st.Service), sending: root + "communicationServices/" + url.PathEscape(st.Service)}}, nil
	}}
}

type backend struct {
	c              *arm.Client
	email, sending string // the services' paths
}

func (b *backend) do(ctx context.Context, method, path string, body, out any) error {
	_, err := b.c.Do(ctx, method, path, Version, nil, body, out)
	return err
}

func (b *backend) path(name string) string { return b.email + "/domains/" + url.PathEscape(name) }

func (b *backend) Check(ctx context.Context) error {
	return b.do(ctx, http.MethodGet, b.sending, nil, nil)
}

type record struct{ Type, Name, Value string }

// The checks Azure needs before a domain may send, whose domain it is
// first. DMARC is ours to have, not Azure's to check.
var checks = []struct{ id, azure string }{{"domain", "Domain"}, {"spf", "SPF"}, {"dkim", "DKIM"}, {"dkim2", "DKIM2"}}

func (b *backend) Domain(ctx context.Context, name string) (mailhosting.Domain, error) {
	out := mailhosting.Domain{Name: name}
	var d struct {
		Properties struct {
			ProvisioningState   string            `json:"provisioningState"`
			VerificationRecords map[string]record `json:"verificationRecords"`
			VerificationStates  map[string]struct {
				Status    string `json:"status"`
				ErrorCode string `json:"errorCode"`
			} `json:"verificationStates"`
		} `json:"properties"`
	}
	if err := b.do(ctx, http.MethodGet, b.path(name), nil, &d); err != nil {
		return out, err
	}
	p := d.Properties
	switch p.ProvisioningState {
	case "Failed", "Canceled":
		return out, connectors.Errorf(connectors.CodeConflict, "Azure could not make %s: remove it from the email service in the portal, and Axiom makes it again", name)
	}
	for _, c := range checks {
		r, ok := p.VerificationRecords[c.azure]
		if !ok || r.Value == "" {
			out.Records, out.Checks = nil, nil // still being made
			return out, nil
		}
		n := strings.TrimSuffix(strings.ToLower(r.Name), ".")
		if n = strings.TrimSuffix(strings.TrimSuffix(n, name), "."); n == "" {
			n = dns.Apex
		}
		out.Records = append(out.Records, dns.Record{Name: n, Type: strings.ToUpper(r.Type), Values: []string{r.Value}})
		st := p.VerificationStates[c.azure]
		check := mailhosting.Check{ID: c.id, State: mailhosting.Unchecked}
		switch st.Status {
		case "Verified":
			check.State = mailhosting.Verified
		case "VerificationRequested", "VerificationInProgress", "CancellationRequested":
			check.State = mailhosting.Checking
		case "VerificationFailed":
			check.State, check.Why = mailhosting.Failed, st.ErrorCode
		}
		out.Checks = append(out.Checks, check)
	}
	linked, err := b.linked(ctx)
	if err != nil {
		return out, err
	}
	out.Sends = slices.ContainsFunc(linked, func(l string) bool { return strings.EqualFold(l, b.id(name)) })
	return out, nil
}

// id is a domain's resource id, which its path is but for escaping.
func (b *backend) id(name string) string {
	p, err := url.PathUnescape(b.path(name))
	if err != nil {
		return b.path(name)
	}
	return p
}

func (b *backend) linked(ctx context.Context) ([]string, error) {
	var s struct {
		Properties struct {
			LinkedDomains []string `json:"linkedDomains"`
		} `json:"properties"`
	}
	err := b.do(ctx, http.MethodGet, b.sending, nil, &s)
	return s.Properties.LinkedDomains, err
}

func (b *backend) Create(ctx context.Context, name string) error {
	return b.do(ctx, http.MethodPut, b.path(name), map[string]any{"location": "global", "properties": map[string]any{"domainManagement": "CustomerManaged"}}, nil)
}

func (b *backend) Verify(ctx context.Context, name, check string) error {
	for _, c := range checks {
		if c.id == check {
			return b.do(ctx, http.MethodPost, b.path(name)+"/initiateVerification", map[string]string{"verificationType": c.azure}, nil)
		}
	}
	return connectors.Errorf(connectors.CodeInvalid, "there is no check %q", check)
}

// SetSends writes the whole list of domains the service sends for: Azure
// has no way to add one, so whoever calls this does so one at a time.
func (b *backend) SetSends(ctx context.Context, name string, on bool) error {
	l, err := b.linked(ctx)
	if err != nil {
		return err
	}
	l = slices.DeleteFunc(l, func(x string) bool { return strings.EqualFold(x, b.id(name)) })
	if on {
		l = append(l, b.id(name))
	}
	if l == nil {
		l = []string{}
	}
	return b.do(ctx, http.MethodPatch, b.sending, map[string]any{"properties": map[string]any{"linkedDomains": l}}, nil)
}

func (b *backend) Senders(ctx context.Context, name string) ([]string, error) {
	out := []string{}
	path, q := b.path(name)+"/senderUsernames", url.Values{"api-version": {Version}}
	for {
		var p struct {
			Value []struct {
				Properties struct {
					Username string `json:"username"`
				} `json:"properties"`
			} `json:"value"`
			NextLink string `json:"nextLink"`
		}
		if _, err := b.c.Raw(ctx, http.MethodGet, path, q, nil, &p); err != nil {
			return nil, err
		}
		for _, s := range p.Value {
			out = append(out, strings.ToLower(s.Properties.Username))
		}
		if p.NextLink == "" {
			return out, nil
		}
		u, err := url.Parse(p.NextLink)
		if err != nil || u.Path == "" {
			return nil, connectors.Errorf(connectors.CodeUnavailable, "Azure's list of addresses goes on nowhere")
		}
		path, q = u.Path, u.Query()
	}
}

func (b *backend) PutSender(ctx context.Context, name, local, title string) error {
	p := map[string]any{"username": local}
	if title != "" {
		p["displayName"] = title
	}
	return b.do(ctx, http.MethodPut, b.path(name)+"/senderUsernames/"+url.PathEscape(local), map[string]any{"properties": p}, nil)
}

func (b *backend) DeleteSender(ctx context.Context, name, local string) error {
	return b.do(ctx, http.MethodDelete, b.path(name)+"/senderUsernames/"+url.PathEscape(local), nil, nil)
}
