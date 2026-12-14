// Package linkedinadssim is a stand-in for the parts of LinkedIn's
// Advertising API ads.linkedin reads (forge 62j-7), written from
// LinkedIn's reference: adAccounts and adCampaigns q=search paged by
// pageToken, single ad accounts, and adAnalytics q=analytics pivoted by
// CAMPAIGN, daily, over accounts, with the LinkedIn-Version and Rest.li
// headers it checks. For tests only.
package linkedinadssim

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Token is the access token the sim accepts.
const Token = "AQVtest"

// PageSize caps a page whatever pageSize asks.
var PageSize = 2

type account struct {
	id             int64
	name, currency string
}
type campaign struct {
	id      int64
	name    string
	status  string
	account int64
}
type day struct {
	cost                             string
	impressions, clicks, conversions int
}

// Server is the sim.
type Server struct {
	mu        sync.Mutex
	accounts  map[int64]*account
	campaigns map[int64]*campaign
	days      map[int64]map[string]*day
	faults    map[string][]int
	expired   bool
	// Versions is every request's LinkedIn-Version.
	Versions []string
}

// New makes an empty sim.
func New() *Server {
	return &Server{accounts: map[int64]*account{}, campaigns: map[int64]*campaign{}, days: map[int64]map[string]*day{}, faults: map[string][]int{}}
}

func (s *Server) AddAccount(id int64, name, currency string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accounts[id] = &account{id, name, currency}
}

// AddCampaign adds a campaign (status ACTIVE, PAUSED, ARCHIVED, COMPLETED, CANCELED, DRAFT).
func (s *Server) AddCampaign(account, id int64, name, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.campaigns[id] = &campaign{id, name, status, account}
}

// SetSpend sets a campaign's UTC day, cost a decimal string.
func (s *Server) SetSpend(campaign int64, date, cost string, impressions, clicks, conversions int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.days[campaign] == nil {
		s.days[campaign] = map[string]*day{}
	}
	s.days[campaign][date] = &day{cost, impressions, clicks, conversions}
}

// Fail makes the next n requests of an endpoint (accounts, account,
// campaigns, analytics) answer status.
func (s *Server) Fail(what string, n, status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for range n {
		s.faults[what] = append(s.faults[what], status)
	}
}

func (s *Server) Expire() { s.mu.Lock(); s.expired = true; s.mu.Unlock() }
func (s *Server) Renew()  { s.mu.Lock(); s.expired = false; s.mu.Unlock() }

func lerr(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "message": msg})
}

var (
	campaignsPath = regexp.MustCompile(`^/rest/adAccounts/(\d+)/adCampaigns$`)
	accountPath   = regexp.MustCompile(`^/rest/adAccounts/(\d+)$`)
	restliDate    = regexp.MustCompile(`^\(start:\(year:(\d+),month:(\d+),day:(\d+)\),end:\(year:(\d+),month:(\d+),day:(\d+)\)\)$`)
	accountsList  = regexp.MustCompile(`^List\(urn%3Ali%3AsponsoredAccount%3A(\d+)\)$`)
)

func (s *Server) page(w http.ResponseWriter, r *http.Request, items []map[string]any) {
	start, _ := strconv.Atoi(r.URL.Query().Get("pageToken"))
	end := min(start+PageSize, len(items))
	meta := map[string]any{}
	if end < len(items) {
		meta["nextPageToken"] = fmt.Sprint(end)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"elements": items[min(start, len(items)):end], "metadata": meta})
}

// raw reads a query parameter as sent, still escaped.
func raw(r *http.Request, name string) string {
	for _, kv := range strings.Split(r.URL.RawQuery, "&") {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			return v
		}
	}
	return ""
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Versions = append(s.Versions, r.Header.Get("LinkedIn-Version"))
	if r.Header.Get("Authorization") != "Bearer "+Token || s.expired {
		lerr(w, 401, "Invalid access token")
		return
	}
	if r.Header.Get("X-Restli-Protocol-Version") != "2.0.0" || r.Header.Get("LinkedIn-Version") == "" {
		lerr(w, 400, "A version header is missing")
		return
	}
	what := ""
	var m []string
	switch {
	case r.URL.Path == "/rest/adAccounts":
		what = "accounts"
	case r.URL.Path == "/rest/adAnalytics":
		what = "analytics"
	default:
		if m = campaignsPath.FindStringSubmatch(r.URL.Path); m != nil {
			what = "campaigns"
		} else if m = accountPath.FindStringSubmatch(r.URL.Path); m != nil {
			what = "account"
		}
	}
	if what == "" {
		lerr(w, 404, "Not found")
		return
	}
	if f := s.faults[what]; len(f) > 0 {
		s.faults[what] = f[1:]
		lerr(w, f[0], "fault")
		return
	}
	var acc *account
	if m != nil {
		id, _ := strconv.ParseInt(m[1], 10, 64)
		if acc = s.accounts[id]; acc == nil {
			lerr(w, 404, "Not found")
			return
		}
	}
	accJSON := func(a *account) map[string]any {
		return map[string]any{"id": a.id, "name": a.name, "currency": a.currency, "status": "ACTIVE", "type": "BUSINESS"}
	}
	switch what {
	case "accounts":
		if r.URL.Query().Get("q") != "search" {
			lerr(w, 400, "q=search")
			return
		}
		var items []map[string]any
		for _, a := range s.accounts {
			items = append(items, accJSON(a))
		}
		sort.Slice(items, func(i, j int) bool { return items[i]["id"].(int64) < items[j]["id"].(int64) })
		s.page(w, r, items)
	case "account":
		_ = json.NewEncoder(w).Encode(accJSON(acc))
	case "campaigns":
		var items []map[string]any
		for _, c := range s.campaigns {
			if c.account == acc.id {
				items = append(items, map[string]any{"id": c.id, "name": c.name, "status": c.status, "account": fmt.Sprintf("urn:li:sponsoredAccount:%d", c.account)})
			}
		}
		sort.Slice(items, func(i, j int) bool { return items[i]["id"].(int64) < items[j]["id"].(int64) })
		s.page(w, r, items)
	case "analytics":
		q := r.URL.Query()
		dr := restliDate.FindStringSubmatch(raw(r, "dateRange"))
		al := accountsList.FindStringSubmatch(raw(r, "accounts"))
		if q.Get("q") != "analytics" || q.Get("pivot") != "CAMPAIGN" || q.Get("timeGranularity") != "DAILY" || dr == nil || al == nil {
			lerr(w, 400, "the sim takes q=analytics, pivot CAMPAIGN, DAILY, a Rest.li dateRange and one account")
			return
		}
		n := func(i int) int { v, _ := strconv.Atoi(dr[i]); return v }
		from := time.Date(n(1), time.Month(n(2)), n(3), 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
		until := time.Date(n(4), time.Month(n(5)), n(6), 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
		aid, _ := strconv.ParseInt(al[1], 10, 64)
		fields := q.Get("fields")
		var items []map[string]any
		for _, c := range s.campaigns {
			if c.account != aid {
				continue
			}
			for date, d := range s.days[c.id] {
				if date < from || date > until {
					continue
				}
				t, _ := time.Parse(time.DateOnly, date)
				ymd := map[string]any{"year": t.Year(), "month": int(t.Month()), "day": t.Day()}
				it := map[string]any{"pivotValues": []string{fmt.Sprintf("urn:li:sponsoredCampaign:%d", c.id)}, "dateRange": map[string]any{"start": ymd, "end": ymd}, "impressions": d.impressions, "clicks": d.clicks}
				if strings.Contains(fields, "costInLocalCurrency") {
					it["costInLocalCurrency"] = d.cost
				}
				if strings.Contains(fields, "externalWebsiteConversions") {
					it["externalWebsiteConversions"] = d.conversions
				}
				items = append(items, it)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"elements": items, "paging": map[string]any{"count": len(items), "start": 0, "links": []any{}}})
	}
}
