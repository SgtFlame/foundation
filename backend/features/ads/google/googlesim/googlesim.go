// Package googlesim is a stand-in for the Google Ads API's REST interface
// (forge 62j-7), written from Google's reference: customers:
// listAccessibleCustomers and googleAds:search with the three GAQL
// queries ads.google sends (customer, campaign, campaign by segments.date),
// paging by pageToken, the developer-token and login-customer-id headers,
// and Google's error shape. For tests only.
package googlesim

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Token and DevToken are what the sim accepts.
const (
	Token    = "ya29.test"
	DevToken = "dev-test"
)

// PageSize is how many rows a page holds (Google's is 10 000).
var PageSize = 2

type account struct {
	id, name, currency, zone string
	manager                  bool
	viaManager               string // the manager the login-customer-id must name, if any
}

type campaign struct{ id, name, status, account string }

type day struct {
	micros              int64
	impressions, clicks int
	conversions         float64
}

// Server is the sim.
type Server struct {
	mu        sync.Mutex
	accounts  map[string]*account
	campaigns map[string]*campaign
	days      map[string]map[string]*day // campaign → day
	faults    map[string][]int
	expired   bool
	// Seen is every request's developer-token and login-customer-id.
	Seen []string
}

// New makes an empty sim.
func New() *Server {
	return &Server{accounts: map[string]*account{}, campaigns: map[string]*campaign{}, days: map[string]map[string]*day{}, faults: map[string][]int{}}
}

// AddAccount adds a customer; manager makes it a manager account.
func (s *Server) AddAccount(id, name, currency, zone string, manager bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accounts[id] = &account{id: id, name: name, currency: currency, zone: zone, manager: manager}
}

// ViaManager makes a customer readable only with login-customer-id set to
// the manager.
func (s *Server) ViaManager(id, manager string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accounts[id].viaManager = manager
}

// AddCampaign adds a campaign (status ENABLED, PAUSED or REMOVED).
func (s *Server) AddCampaign(account, id, name, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.campaigns[id] = &campaign{id: id, name: name, status: status, account: account}
}

// SetSpend sets a campaign's day.
func (s *Server) SetSpend(campaign, date string, micros int64, impressions, clicks int, conversions float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.days[campaign] == nil {
		s.days[campaign] = map[string]*day{}
	}
	s.days[campaign][date] = &day{micros: micros, impressions: impressions, clicks: clicks, conversions: conversions}
}

// Fail makes the next n calls of op ("list" or "search") answer status.
func (s *Server) Fail(op string, n, status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for range n {
		s.faults[op] = append(s.faults[op], status)
	}
}

// Expire makes the token expired; Renew makes it good again.
func (s *Server) Expire() { s.mu.Lock(); s.expired = true; s.mu.Unlock() }
func (s *Server) Renew()  { s.mu.Lock(); s.expired = false; s.mu.Unlock() }

func gerr(w http.ResponseWriter, code int, status, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": code, "message": msg, "status": status}})
}

var (
	searchPath = regexp.MustCompile(`^/v\d+/customers/(\d+)/googleAds:search$`)
	between    = regexp.MustCompile(`segments\.date BETWEEN '(\d{4}-\d\d-\d\d)' AND '(\d{4}-\d\d-\d\d)'`)
)

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Seen = append(s.Seen, r.Header.Get("developer-token")+"|"+r.Header.Get("login-customer-id"))
	if r.Header.Get("Authorization") != "Bearer "+Token || s.expired {
		gerr(w, 401, "UNAUTHENTICATED", "Request had invalid authentication credentials.")
		return
	}
	if r.Header.Get("developer-token") != DevToken {
		gerr(w, 403, "PERMISSION_DENIED", "The developer token is not valid.")
		return
	}
	op := "search"
	if strings.HasSuffix(r.URL.Path, "customers:listAccessibleCustomers") {
		op = "list"
	}
	if f := s.faults[op]; len(f) > 0 {
		s.faults[op] = f[1:]
		status := map[int]string{429: "RESOURCE_EXHAUSTED", 500: "INTERNAL"}[f[0]]
		gerr(w, f[0], status, "fault")
		return
	}
	if op == "list" {
		if r.Method != http.MethodGet {
			gerr(w, 405, "INVALID_ARGUMENT", "GET only")
			return
		}
		var names []string
		for id := range s.accounts {
			names = append(names, "customers/"+id)
		}
		sort.Strings(names)
		_ = json.NewEncoder(w).Encode(map[string]any{"resourceNames": names})
		return
	}
	m := searchPath.FindStringSubmatch(r.URL.Path)
	if m == nil || r.Method != http.MethodPost {
		gerr(w, 404, "NOT_FOUND", "no such method")
		return
	}
	acc := s.accounts[m[1]]
	if acc == nil {
		gerr(w, 403, "PERMISSION_DENIED", "The caller does not have permission")
		return
	}
	if acc.viaManager != "" && r.Header.Get("login-customer-id") != acc.viaManager {
		gerr(w, 403, "PERMISSION_DENIED", "User doesn't have permission to access customer. Note: If you're accessing a client customer, the manager's customer id must be set in the 'login-customer-id' header.")
		return
	}
	var body struct{ Query, PageToken string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		gerr(w, 400, "INVALID_ARGUMENT", "bad body")
		return
	}
	q := body.Query
	var rows []map[string]any
	switch {
	case strings.Contains(q, "FROM customer"):
		rows = append(rows, map[string]any{"customer": map[string]any{"resourceName": "customers/" + acc.id, "id": acc.id, "descriptiveName": acc.name, "currencyCode": acc.currency, "timeZone": acc.zone, "manager": acc.manager}})
	case strings.Contains(q, "FROM campaign") && strings.Contains(q, "segments.date"):
		b := between.FindStringSubmatch(q)
		if b == nil {
			gerr(w, 400, "INVALID_ARGUMENT", "segments.date needs a finite range")
			return
		}
		type kv struct {
			date string
			c    *campaign
			d    *day
		}
		var all []kv
		for _, c := range s.campaigns {
			if c.account != acc.id {
				continue
			}
			for date, d := range s.days[c.id] {
				if date >= b[1] && date <= b[2] && (!strings.Contains(q, "metrics.cost_micros > 0") || d.micros > 0) {
					all = append(all, kv{date, c, d})
				}
			}
		}
		sort.Slice(all, func(i, j int) bool {
			if all[i].date != all[j].date {
				return all[i].date < all[j].date
			}
			return all[i].c.id < all[j].c.id
		})
		for _, x := range all {
			rows = append(rows, map[string]any{
				"campaign": map[string]any{"resourceName": "customers/" + acc.id + "/campaigns/" + x.c.id, "id": x.c.id, "name": x.c.name},
				"segments": map[string]any{"date": x.date},
				"metrics":  map[string]any{"costMicros": strconv.FormatInt(x.d.micros, 10), "impressions": strconv.Itoa(x.d.impressions), "clicks": strconv.Itoa(x.d.clicks), "conversions": x.d.conversions},
			})
		}
	case strings.Contains(q, "FROM campaign"):
		var cs []*campaign
		for _, c := range s.campaigns {
			if c.account == acc.id {
				cs = append(cs, c)
			}
		}
		sort.Slice(cs, func(i, j int) bool { return cs[i].id < cs[j].id })
		for _, c := range cs {
			rows = append(rows, map[string]any{"campaign": map[string]any{"resourceName": "customers/" + acc.id + "/campaigns/" + c.id, "id": c.id, "name": c.name, "status": c.status}})
		}
	default:
		gerr(w, 400, "INVALID_ARGUMENT", "the sim does not know this query: "+q)
		return
	}
	start := 0
	if body.PageToken != "" {
		start, _ = strconv.Atoi(body.PageToken)
	}
	end := min(start+PageSize, len(rows))
	out := map[string]any{"results": rows[min(start, len(rows)):end], "fieldMask": "x"}
	if end < len(rows) {
		out["nextPageToken"] = fmt.Sprint(end)
	}
	_ = json.NewEncoder(w).Encode(out)
}
