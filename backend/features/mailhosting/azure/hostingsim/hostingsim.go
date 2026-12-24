// Package hostingsim is a stand-in for Azure Communication Services'
// management API in memory (2025-09-01), written from its reference: an
// email service's domains with their checks and sender addresses, the
// communication service and its linked domains, and Entra's token endpoint.
// For tests.
package hostingsim

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// The account the simulator lets in, and the services it has.
const (
	Tenant, Client, Secret, Subscription = "entra-1", "client-1", "s3cret", "sub-1"
	Group, Service                       = "axiom-mail-global", "axiom-mail-1234"
	root                                 = "/subscriptions/" + Subscription + "/resourceGroups/" + Group + "/providers/Microsoft.Communication/"
	Email, Sending                       = root + "emailServices/" + Service, root + "communicationServices/" + Service
)

type domain struct {
	name    string
	making  int               // reads until its records are known
	states  map[string]string // check → its status
	senders map[string]string // username → display name
}

// Server is one simulated subscription.
type Server struct {
	*httptest.Server
	mu      sync.Mutex
	domains map[string]*domain
	linked  []string
	Calls   []string
	// Refuse are checks that fail, such as "SPF".
	Refuse map[string]bool
	// NoSenders refuses to register addresses, as Azure does to a new
	// subscription.
	NoSenders bool
}

// Start starts a simulator that already sends for elsewhere.example.
func Start(t *testing.T) *Server {
	s := &Server{domains: map[string]*domain{}, linked: []string{Email + "/domains/Elsewhere.example"}, Refuse: map[string]bool{}}
	s.Server = httptest.NewServer(s)
	t.Cleanup(s.Close)
	return s
}

// Linked are the domains the communication service sends for.
func (s *Server) Linked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.linked)
}

// Senders are a domain's registered addresses, sorted.
func (s *Server) Senders(name string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	if d := s.domains[name]; d != nil {
		for n := range d.senders {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

func answer(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, name, message string) {
	answer(w, code, map[string]any{"error": map[string]string{"code": name, "message": message}})
}

func (d *domain) view() map[string]any {
	p := map[string]any{"provisioningState": "Succeeded", "domainManagement": "CustomerManaged"}
	if d.making > 0 {
		d.making--
		p["provisioningState"] = "Creating"
	} else {
		p["verificationRecords"] = map[string]any{
			"Domain": map[string]any{"type": "TXT", "name": d.name, "value": "ms-domain-verification=" + d.name, "ttl": 3600},
			"SPF":    map[string]any{"type": "TXT", "name": d.name, "value": "v=spf1 include:spf.protection.outlook.com -all", "ttl": 3600},
			"DKIM":   map[string]any{"type": "CNAME", "name": "selector1-azurecomm-prod-net._domainkey", "value": "selector1-azurecomm-prod-net._domainkey.azurecomm.net", "ttl": 3600},
			"DKIM2":  map[string]any{"type": "CNAME", "name": "selector2-azurecomm-prod-net._domainkey", "value": "selector2-azurecomm-prod-net._domainkey.azurecomm.net", "ttl": 3600},
			"DMARC":  map[string]any{"type": "TXT", "name": d.name},
		}
	}
	st := map[string]any{}
	for c, v := range d.states {
		st[c] = map[string]string{"status": v}
	}
	p["verificationStates"] = st
	return map[string]any{"id": Email + "/domains/" + d.name, "name": d.name, "location": "global", "properties": p}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.URL.Path == "/"+Tenant+"/oauth2/v2.0/token" {
		if r.FormValue("client_id") != Client || r.FormValue("client_secret") != Secret {
			answer(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client", "error_description": "AADSTS7000215: Invalid client secret provided."})
			return
		}
		answer(w, http.StatusOK, map[string]any{"access_token": "t0k", "expires_in": 3599})
		return
	}
	if r.Header.Get("Authorization") != "Bearer t0k" {
		fail(w, http.StatusUnauthorized, "AuthenticationFailed", "no token")
		return
	}
	if r.URL.Query().Get("api-version") != "2025-09-01" {
		fail(w, http.StatusBadRequest, "InvalidApiVersionParameter", "the api-version is not one of ours")
		return
	}
	s.Calls = append(s.Calls, r.Method+" "+r.URL.Path)
	var body struct {
		VerificationType string `json:"verificationType"`
		Location         string `json:"location"`
		Properties       struct {
			DomainManagement string    `json:"domainManagement"`
			LinkedDomains    *[]string `json:"linkedDomains"`
			Username         string    `json:"username"`
			DisplayName      string    `json:"displayName"`
		} `json:"properties"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	if r.URL.Path == Sending {
		if r.Method == http.MethodPatch && body.Properties.LinkedDomains != nil {
			for _, l := range *body.Properties.LinkedDomains {
				d := s.domains[l[strings.LastIndex(l, "/")+1:]]
				if d != nil && slices.ContainsFunc([]string{"Domain", "SPF", "DKIM", "DKIM2"}, func(c string) bool { return d.states[c] != "Verified" }) {
					fail(w, http.StatusBadRequest, "DomainValidationError", "Requested domain is not in a valid state for linking")
					return
				}
			}
			s.linked = *body.Properties.LinkedDomains
		}
		answer(w, http.StatusOK, map[string]any{"id": Sending, "properties": map[string]any{"provisioningState": "Succeeded", "linkedDomains": s.linked}})
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, Email+"/domains/")
	if !ok {
		fail(w, http.StatusNotFound, "ResourceNotFound", "no such resource")
		return
	}
	parts := strings.Split(rest, "/")
	d := s.domains[parts[0]]
	if d == nil && !(len(parts) == 1 && r.Method == http.MethodPut) {
		fail(w, http.StatusNotFound, "ResourceNotFound", "no such domain")
		return
	}
	switch {
	case len(parts) == 1 && r.Method == http.MethodPut:
		if body.Location != "global" || body.Properties.DomainManagement != "CustomerManaged" {
			fail(w, http.StatusBadRequest, "BadRequest", "a domain needs its location and management")
			return
		}
		d = &domain{name: parts[0], making: 1, senders: map[string]string{"donotreply": "DoNotReply"}, states: map[string]string{}}
		for _, c := range []string{"Domain", "SPF", "DKIM", "DKIM2", "DMARC"} {
			d.states[c] = "NotStarted"
		}
		s.domains[parts[0]] = d
		answer(w, http.StatusCreated, d.view())
	case len(parts) == 1 && r.Method == http.MethodGet:
		out := d.view()
		answer(w, http.StatusOK, out)
		for c, v := range d.states { // what was asked for is done by the next look
			if v == "VerificationRequested" {
				d.states[c] = "Verified"
				if s.Refuse[c] {
					d.states[c] = "VerificationFailed"
				}
			}
		}
	case len(parts) == 2 && parts[1] == "initiateVerification" && r.Method == http.MethodPost:
		c := body.VerificationType
		if d.states[c] == "" || c != "Domain" && d.states["Domain"] != "Verified" {
			fail(w, http.StatusBadRequest, "DomainNotVerified", "the domain is verified first")
			return
		}
		d.states[c] = "VerificationRequested"
		w.WriteHeader(http.StatusAccepted)
	case len(parts) == 2 && parts[1] == "senderUsernames" && r.Method == http.MethodGet:
		v := []any{}
		for n, title := range d.senders {
			v = append(v, map[string]any{"name": n, "properties": map[string]string{"username": n, "displayName": title}})
		}
		answer(w, http.StatusOK, map[string]any{"value": v})
	case len(parts) == 3 && parts[1] == "senderUsernames" && r.Method == http.MethodPut:
		if s.NoSenders {
			fail(w, http.StatusForbidden, "Forbidden", "The subscription may not register sender addresses yet")
			return
		}
		if body.Properties.Username != parts[2] {
			fail(w, http.StatusBadRequest, "BadRequest", "the username is not the resource's name")
			return
		}
		d.senders[parts[2]] = body.Properties.DisplayName
		answer(w, http.StatusOK, map[string]any{"name": parts[2]})
	case len(parts) == 3 && parts[1] == "senderUsernames" && r.Method == http.MethodDelete:
		delete(d.senders, parts[2])
		w.WriteHeader(http.StatusOK)
	default:
		fail(w, http.StatusMethodNotAllowed, "MethodNotAllowed", r.Method)
	}
}
