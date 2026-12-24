// Package azuresim is a stand-in for Azure DNS in memory, written from its
// API reference (2018-05-01): zones and record sets with etags, If-Match
// and If-None-Match, pages, and Entra's token endpoint. For tests.
package azuresim

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// The account the simulator lets in.
const (
	Tenant, Client, Secret, Subscription = "entra-1", "client-1", "s3cret", "sub-1"
	Group, Elsewhere                     = "axiom-dns-global", "axiom-core-westus2"
)

// Server is one simulated subscription.
type Server struct {
	*httptest.Server
	mu    sync.Mutex
	sets  map[string]map[string]any // path in lower case → resource
	n     int
	Calls []string
	// Before runs before a request is answered, for a change made meanwhile.
	Before func(method, path string)
}

// Start starts a simulator; zones are made with AddZone.
func Start(t *testing.T) *Server {
	s := &Server{sets: map[string]map[string]any{}}
	s.Server = httptest.NewServer(s)
	t.Cleanup(s.Close)
	return s
}

// AddZone makes a zone in a resource group, as the portal would.
func (s *Server) AddZone(group, name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addZone(group, name)
}

func (s *Server) addZone(group, name string) string {
	path := "/subscriptions/" + Subscription + "/resourceGroups/" + group + "/providers/Microsoft.Network/dnszones/" + name
	s.put(path, map[string]any{"nameServers": []string{"ns1-01.azure-dns.com.", "ns2-01.azure-dns.net.", "ns3-01.azure-dns.org.", "ns4-01.azure-dns.info."}})
	s.put(path+"/NS/@", map[string]any{"TTL": 172800, "NSRecords": []map[string]string{{"nsdname": "ns1-01.azure-dns.com."}}})
	s.put(path+"/SOA/@", map[string]any{"TTL": 3600, "SOARecord": map[string]any{"host": "ns1-01.azure-dns.com."}})
	return path
}

// Put writes a resource as the portal would.
func (s *Server) Put(path string, properties map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.put(path, properties)
}

// Properties gives a resource's properties, nil when there is none.
func (s *Server) Properties(path string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.sets[strings.ToLower(path)]
	if r == nil {
		return nil
	}
	return r["properties"].(map[string]any)
}

func (s *Server) put(path string, properties map[string]any) map[string]any {
	s.n++
	parts := strings.Split(path, "/")
	typ := "Microsoft.Network/dnszones"
	if len(parts) > 9 {
		typ += "/" + strings.ToUpper(parts[9])
	}
	r := map[string]any{"id": path, "name": parts[len(parts)-1], "type": typ, "etag": fmt.Sprintf("etag-%d", s.n), "properties": properties}
	s.sets[strings.ToLower(path)] = r
	return r
}

func fail(w http.ResponseWriter, code int, name, message string) {
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": name, "message": message})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.Before != nil {
		s.Before(r.Method, r.URL.Path)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.URL.Path == "/"+Tenant+"/oauth2/v2.0/token" {
		if r.FormValue("client_id") != Client || r.FormValue("client_secret") != Secret {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_client", "error_description": "AADSTS7000215: Invalid client secret provided."})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "t0k", "expires_in": 3599})
		return
	}
	if r.Header.Get("Authorization") != "Bearer t0k" {
		fail(w, http.StatusUnauthorized, "AuthenticationFailed", "no token")
		return
	}
	if r.URL.Query().Get("api-version") != "2018-05-01" {
		fail(w, http.StatusBadRequest, "InvalidApiVersionParameter", "the api-version is not one of ours")
		return
	}
	s.Calls = append(s.Calls, r.Method+" "+r.URL.Path)
	key := strings.ToLower(r.URL.Path)
	have := s.sets[key]
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(key, "/recordsets"):
		if s.sets[strings.TrimSuffix(key, "/recordsets")] == nil {
			fail(w, http.StatusNotFound, "ResourceNotFound", "no such zone")
			return
		}
		s.list(w, r, strings.TrimSuffix(key, "recordsets"), 11)
	case r.Method == http.MethodGet && strings.HasSuffix(key, "/dnszones"):
		s.list(w, r, key+"/", 9)
	case r.Method == http.MethodGet:
		if have == nil {
			fail(w, http.StatusNotFound, "NotFound", "The resource was not found.")
			return
		}
		_ = json.NewEncoder(w).Encode(have)
	case r.Method == http.MethodPut || r.Method == http.MethodDelete:
		if m := r.Header.Get("If-Match"); m != "" && (have == nil || m != have["etag"]) || r.Header.Get("If-None-Match") == "*" && have != nil {
			fail(w, http.StatusPreconditionFailed, "PreconditionFailed", "The condition set in the request was not met.")
			return
		}
		if r.Method == http.MethodDelete {
			delete(s.sets, key)
			return
		}
		parts := strings.Split(r.URL.Path, "/")
		if len(parts) == 9 {
			s.addZone(parts[4], parts[8])
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(s.sets[key])
			return
		}
		var body struct {
			Properties map[string]any `json:"properties"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Properties["TTL"] == nil {
			fail(w, http.StatusBadRequest, "BadRequest", "The record set needs a TTL.")
			return
		}
		if txt, _ := body.Properties["TXTRecords"].([]any); parts[9] == "TXT" {
			for _, t := range txt {
				for _, v := range t.(map[string]any)["value"].([]any) {
					if len(v.(string)) > 255 {
						fail(w, http.StatusBadRequest, "BadRequest", "A string of a TXT record is longer than 255.")
						return
					}
				}
			}
		}
		_ = json.NewEncoder(w).Encode(s.put(r.URL.Path, body.Properties))
	default:
		fail(w, http.StatusMethodNotAllowed, "MethodNotAllowed", r.Method)
	}
}

// page is how many a list gives at once, so clients follow nextLink.
const page = 3

func (s *Server) list(w http.ResponseWriter, r *http.Request, prefix string, depth int) {
	var keys []string
	for k := range s.sets {
		if strings.HasPrefix(k, prefix) && len(strings.Split(k, "/")) == depth {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	skip := r.URL.Query().Get("$skiptoken")
	out := map[string]any{}
	value := []any{}
	for _, k := range keys {
		if k <= skip {
			continue
		}
		if len(value) == page {
			q := r.URL.Query()
			q.Set("$skiptoken", keys[slices.Index(keys, k)-1])
			out["nextLink"] = s.URL + r.URL.Path + "?" + q.Encode()
			break
		}
		value = append(value, s.sets[k])
	}
	out["value"] = value
	_ = json.NewEncoder(w).Encode(out)
}
