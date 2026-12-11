// Package metaadssim is a stand-in for the parts of Meta's Marketing API
// ads.meta reads (forge 62j-7), written from Meta's reference: /me,
// /me/adaccounts, /act_<id>, /act_<id>/campaigns and /act_<id>/insights at
// level campaign with time_increment 1, paged by paging.next, and Graph's
// error shape. For tests only.
package metaadssim

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"sync"
)

// Token is the access token the sim accepts.
const Token = "EAAtest"

// PageSize is how many items a page holds.
var PageSize = 2

type account struct{ id, name, currency, zone string }
type campaign struct{ id, name, status, account string }
type day struct {
	spend               string
	impressions, clicks int
	actions             map[string]int
}

// Server is the sim.
type Server struct {
	mu        sync.Mutex
	base      string
	accounts  map[string]*account
	campaigns map[string]*campaign
	days      map[string]map[string]*day
	faults    map[string][]int // by edge: me, adaccounts, account, campaigns, insights
	expired   bool
}

// New makes an empty sim; SetBase gives it its own address for paging links.
func New() *Server {
	return &Server{accounts: map[string]*account{}, campaigns: map[string]*campaign{}, days: map[string]map[string]*day{}, faults: map[string][]int{}}
}

// SetBase sets the address paging links start with.
func (s *Server) SetBase(u string) { s.mu.Lock(); s.base = u; s.mu.Unlock() }

// AddAccount adds an ad account (id without act_).
func (s *Server) AddAccount(id, name, currency, zone string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accounts[id] = &account{id, name, currency, zone}
}

// AddCampaign adds a campaign (effective_status ACTIVE, PAUSED, ARCHIVED, DELETED…).
func (s *Server) AddCampaign(account, id, name, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.campaigns[id] = &campaign{id, name, status, account}
}

// SetSpend sets a campaign's day: spend a decimal string, actions by type.
func (s *Server) SetSpend(campaign, date, spend string, impressions, clicks int, actions map[string]int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.days[campaign] == nil {
		s.days[campaign] = map[string]*day{}
	}
	s.days[campaign][date] = &day{spend, impressions, clicks, actions}
}

// Fail makes the next n requests of an edge answer a Graph error code
// (190 expired token, 17 throttled, 100 bad parameter, 1 unknown).
func (s *Server) Fail(edge string, n, code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for range n {
		s.faults[edge] = append(s.faults[edge], code)
	}
}

// Expire makes the token expired; Renew makes it good again.
func (s *Server) Expire() { s.mu.Lock(); s.expired = true; s.mu.Unlock() }
func (s *Server) Renew()  { s.mu.Lock(); s.expired = false; s.mu.Unlock() }

func gerr(w http.ResponseWriter, code int) {
	status, typ, msg := 400, "OAuthException", "An unknown error occurred"
	switch code {
	case 190:
		msg = "Error validating access token: Session has expired"
	case 17:
		msg = "User request limit reached"
	case 100:
		typ, msg = "GraphMethodException", "Invalid parameter"
	case 1:
		status = 500
	case 803:
		status, msg = 404, "Some of the aliases you requested do not exist"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": msg, "type": typ, "code": code, "fbtrace_id": "sim"}})
}

var path = regexp.MustCompile(`^/v\d+\.\d+/(me|me/adaccounts|act_(\d+)(?:/(campaigns|insights))?)$`)

func (s *Server) page(w http.ResponseWriter, r *http.Request, items []map[string]any) {
	after, _ := strconv.Atoi(r.URL.Query().Get("after"))
	end := min(after+PageSize, len(items))
	out := map[string]any{"data": items[min(after, len(items)):end]}
	if end < len(items) {
		q := r.URL.Query()
		q.Set("after", fmt.Sprint(end))
		out["paging"] = map[string]any{"cursors": map[string]any{"after": fmt.Sprint(end)}, "next": s.base + r.URL.Path + "?" + q.Encode()}
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+Token || s.expired {
		gerr(w, 190)
		return
	}
	m := path.FindStringSubmatch(r.URL.Path)
	if m == nil || r.Method != http.MethodGet {
		gerr(w, 803)
		return
	}
	edge := m[1]
	switch {
	case m[3] != "":
		edge = m[3]
	case m[2] != "":
		edge = "account"
	case edge == "me/adaccounts":
		edge = "adaccounts"
	}
	if f := s.faults[edge]; len(f) > 0 {
		s.faults[edge] = f[1:]
		gerr(w, f[0])
		return
	}
	acc := s.accounts[m[2]]
	if m[2] != "" && acc == nil {
		gerr(w, 803)
		return
	}
	accJSON := func(a *account) map[string]any {
		return map[string]any{"id": "act_" + a.id, "account_id": a.id, "name": a.name, "currency": a.currency, "timezone_name": a.zone}
	}
	switch edge {
	case "me":
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "10001"})
	case "account":
		_ = json.NewEncoder(w).Encode(accJSON(acc))
	case "adaccounts":
		var ids []string
		for id := range s.accounts {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		var items []map[string]any
		for _, id := range ids {
			items = append(items, accJSON(s.accounts[id]))
		}
		s.page(w, r, items)
	case "campaigns":
		var items []map[string]any
		for _, c := range s.campaigns {
			if c.account == acc.id {
				items = append(items, map[string]any{"id": c.id, "name": c.name, "effective_status": c.status})
			}
		}
		sort.Slice(items, func(i, j int) bool { return items[i]["id"].(string) < items[j]["id"].(string) })
		s.page(w, r, items)
	case "insights":
		q := r.URL.Query()
		var tr struct{ Since, Until string }
		if q.Get("level") != "campaign" || q.Get("time_increment") != "1" || json.Unmarshal([]byte(q.Get("time_range")), &tr) != nil || tr.Since == "" || tr.Until < tr.Since {
			gerr(w, 100)
			return
		}
		var items []map[string]any
		for _, c := range s.campaigns {
			if c.account != acc.id {
				continue
			}
			for date, d := range s.days[c.id] {
				if date < tr.Since || date > tr.Until {
					continue
				}
				it := map[string]any{"campaign_id": c.id, "campaign_name": c.name, "spend": d.spend, "impressions": strconv.Itoa(d.impressions), "clicks": strconv.Itoa(d.clicks), "date_start": date, "date_stop": date}
				if len(d.actions) > 0 {
					var acts []map[string]any
					for k, v := range d.actions {
						acts = append(acts, map[string]any{"action_type": k, "value": strconv.Itoa(v)})
					}
					it["actions"] = acts
				}
				items = append(items, it)
			}
		}
		sort.Slice(items, func(i, j int) bool {
			a, b := items[i], items[j]
			if a["date_start"] != b["date_start"] {
				return a["date_start"].(string) < b["date_start"].(string)
			}
			return a["campaign_id"].(string) < b["campaign_id"].(string)
		})
		s.page(w, r, items)
	default:
		gerr(w, 803)
	}
}
