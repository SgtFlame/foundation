// Package google is the ads.google connector type (forge 62j-7):
// ads.reporting@1 on Google Ads, through the Google Ads API's REST
// interface (version Version), signed in with Google (the google OAuth
// provider, scope adwords) and the tenant's own developer token.
//
//   - accounts.list: customers:listAccessibleCustomers, then each customer's
//     name, currency and time zone by a GAQL search; manager accounts are
//     left out (their clients are listed when the sign-in reaches them).
//   - campaigns.list: SELECT campaign.id, campaign.name, campaign.status
//     FROM campaign.
//   - spend.daily: campaigns segmented by segments.date between from and
//     until with metrics.cost_micros > 0; cost_micros becomes an exact
//     decimal in the account's currency, conversions round to whole ones.
//
// An account id may be given as Google shows it (123-456-7890) or as
// digits. A manager account the sign-in reaches its clients through goes
// in loginCustomerId.
package google

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/ads"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	oauthproviders "github.com/SgtFlame/foundation/backend/features/connectors/oauth/providers"
)

// TypeID is the connector type.
const TypeID = "ads.google"

// Version is the Google Ads API version the type speaks (each is served
// for about a year).
const Version = "v26"

// Scope is the OAuth scope Google Ads needs.
const Scope = oauthproviders.GoogleAdwords

// SettingsSchema is ads.google's settings.
const SettingsSchema = `{"type":"object","properties":{
  "developerToken":{"type":"secret","title":"Developer token","description":"The Google Ads API developer token from the tenant's manager account's API Center (basic access or better reads production accounts)"},
  "loginCustomerId":{"type":"string","title":"Manager account","description":"The manager account's id (123-456-7890) when the sign-in reaches the ad accounts through it; empty when it reaches them directly"}},"required":["developerToken"]}`

// Type is ads.google.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{ads.ContractRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(SettingsSchema),
		OAuth: &connectors.OAuth{Provider: oauthproviders.Google, Scopes: []string{Scope}},
		Meta:  connectors.Meta{Title: "Google Ads", Description: "Google Ads accounts read through the Google Ads API, signed in with Google and the tenant's developer token: implements ads.reporting@1 (the ad accounts the sign-in reaches, their campaigns and each campaign's daily cost, impressions, clicks and conversions). Read only: it never changes a campaign.", Tags: []string{"ads", "advertising", "google"}},
	}
}

// Settings are what a connection resolves to.
type Settings struct {
	AccessToken     string `json:"accessToken"`
	DeveloperToken  string `json:"developerToken"`
	LoginCustomerID string `json:"loginCustomerId"`
}

// Options are for tests: API the API's address
// (https://googleads.googleapis.com when empty) and HTTP the client.
type Options struct {
	API  string
	HTTP *http.Client
}

func (o Options) base() string {
	if o.API != "" {
		return strings.TrimRight(o.API, "/")
	}
	return "https://googleads.googleapis.com"
}

// Impl is the adapter implementation.
func Impl(o Options) adapter.Impl {
	return adapter.Impl{Type: TypeID, Open: func(ctx adapter.Context, conn adapter.Connection) (adapter.Session, error) {
		return Open(conn, o)
	}}
}

// Open opens a connection's session.
func Open(conn adapter.Connection, o Options) (*Session, error) {
	var st Settings
	if len(conn.Settings) > 0 {
		if err := json.Unmarshal(conn.Settings, &st); err != nil {
			return nil, connectors.Errorf(connectors.CodeInvalid, "the connection's settings are not valid: %v", err)
		}
	}
	if st.AccessToken == "" {
		return nil, connectors.Errorf(connectors.CodeAuth, "the connection is not signed in with Google").NotRetryable()
	}
	if st.DeveloperToken == "" {
		return nil, connectors.Errorf(connectors.CodeAuth, "the connection has no Google Ads developer token").NotRetryable()
	}
	hc := &http.Client{Timeout: 60 * time.Second}
	if o.HTTP != nil {
		hc = o.HTTP
	}
	return &Session{o: o, st: st, hc: hc}, nil
}

// Session is one connection's sign-in.
type Session struct {
	o  Options
	st Settings
	hc *http.Client
}

func (x *Session) Close() error { return nil }

// CustomerID turns 123-456-7890 into 1234567890; "" for what is not a
// customer id.
func CustomerID(s string) string {
	id := strings.ReplaceAll(strings.TrimSpace(s), "-", "")
	for _, r := range id {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return id
}

// apiError maps a Google error ({error: {code, message, status}}).
func apiError(status int, retryAfter string, raw []byte) *connectors.Error {
	var e struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	msg := e.Error.Message
	if msg == "" {
		msg = http.StatusText(status)
	}
	if e.Error.Status == "RESOURCE_EXHAUSTED" {
		status = http.StatusTooManyRequests
	}
	return ads.StatusError(status, retryAfter, "Google Ads: "+msg)
}

func (x *Session) do(method, path string, body any, into any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, x.o.base()+"/"+Version+path, rd)
	if err != nil {
		return connectors.Errorf(connectors.CodeInvalid, "%v", err)
	}
	req.Header.Set("Authorization", "Bearer "+x.st.AccessToken)
	req.Header.Set("developer-token", x.st.DeveloperToken)
	if id := CustomerID(x.st.LoginCustomerID); id != "" {
		req.Header.Set("login-customer-id", id)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := x.hc.Do(req)
	if err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "Google Ads cannot be reached: %v", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if res.StatusCode >= 300 {
		return apiError(res.StatusCode, res.Header.Get("Retry-After"), raw)
	}
	if into != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, into); err != nil {
			return connectors.Errorf(connectors.CodeUnavailable, "Google Ads' answer cannot be read: %v", err)
		}
	}
	return nil
}

// row is one GAQL result row, camelCase as the REST interface gives it.
type row struct {
	Customer struct {
		ID              string `json:"id"`
		DescriptiveName string `json:"descriptiveName"`
		CurrencyCode    string `json:"currencyCode"`
		TimeZone        string `json:"timeZone"`
		Manager         bool   `json:"manager"`
	} `json:"customer"`
	Campaign struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"campaign"`
	Segments struct {
		Date string `json:"date"`
	} `json:"segments"`
	Metrics struct {
		CostMicros  string `json:"costMicros"`
		Impressions any    `json:"impressions"`
		Clicks      any    `json:"clicks"`
		Conversions any    `json:"conversions"`
	} `json:"metrics"`
}

// search runs a GAQL query on a customer, every page.
func (x *Session) search(customer, query string) ([]row, error) {
	var out []row
	token := ""
	for range 100 {
		body := map[string]any{"query": query}
		if token != "" {
			body["pageToken"] = token
		}
		var page struct {
			Results       []row  `json:"results"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := x.do(http.MethodPost, "/customers/"+url.PathEscape(customer)+"/googleAds:search", body, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Results...)
		if page.NextPageToken == "" {
			return out, nil
		}
		token = page.NextPageToken
	}
	return out, nil
}

func (x *Session) customer(id string) (ads.Account, bool, error) {
	rows, err := x.search(id, "SELECT customer.id, customer.descriptive_name, customer.currency_code, customer.time_zone, customer.manager FROM customer")
	if err != nil || len(rows) == 0 {
		return ads.Account{}, false, err
	}
	c := rows[0].Customer
	return ads.Account{ID: id, Name: c.DescriptiveName, Currency: strings.ToLower(c.CurrencyCode), Zone: c.TimeZone}, c.Manager, nil
}

func (x *Session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	switch op {
	case "check":
		var r struct{}
		if err := x.do(http.MethodGet, "/customers:listAccessibleCustomers", nil, &r); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"ok":true}`), nil
	case "accounts.list":
		var r struct {
			ResourceNames []string `json:"resourceNames"`
		}
		if err := x.do(http.MethodGet, "/customers:listAccessibleCustomers", nil, &r); err != nil {
			return nil, err
		}
		out := []ads.Account{}
		for _, rn := range r.ResourceNames {
			a, manager, err := x.customer(strings.TrimPrefix(rn, "customers/"))
			if err != nil {
				if ce, ok := err.(*connectors.Error); ok && (ce.Code == connectors.CodeAuth || ce.Code == connectors.CodeNotFound) {
					continue // a customer the sign-in lists but may not read
				}
				return nil, err
			}
			if !manager && a.ID != "" {
				out = append(out, a)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
		return json.Marshal(map[string]any{"accounts": out})
	case "campaigns.list":
		var in struct{ Account string }
		_ = json.Unmarshal(args, &in)
		id := CustomerID(in.Account)
		if id == "" {
			return nil, connectors.Errorf(connectors.CodeInvalid, "campaigns.list needs a Google Ads customer id")
		}
		rows, err := x.search(id, "SELECT campaign.id, campaign.name, campaign.status FROM campaign ORDER BY campaign.id")
		if err != nil {
			return nil, err
		}
		out := []ads.Campaign{}
		for _, r := range rows {
			out = append(out, ads.Campaign{ID: r.Campaign.ID, Name: r.Campaign.Name, Status: ads.Status(r.Campaign.Status), Account: in.Account})
		}
		return json.Marshal(map[string]any{"campaigns": out})
	case "spend.daily":
		account, days, err := ads.Range(args)
		if err != nil {
			return nil, err
		}
		id := CustomerID(account)
		if id == "" {
			return nil, connectors.Errorf(connectors.CodeInvalid, "%q is not a Google Ads customer id", account)
		}
		acc, _, err := x.customer(id)
		if err != nil {
			return nil, err
		}
		rows, err := x.search(id, "SELECT campaign.id, campaign.name, segments.date, metrics.cost_micros, metrics.impressions, metrics.clicks, metrics.conversions FROM campaign WHERE segments.date BETWEEN '"+days[0]+"' AND '"+days[len(days)-1]+"' AND metrics.cost_micros > 0 ORDER BY segments.date")
		if err != nil {
			return nil, err
		}
		out := ads.Spend{Account: account, Days: []ads.Day{}}
		for _, r := range rows {
			amt := ads.Micros(r.Metrics.CostMicros)
			if !ads.Positive(amt) {
				continue
			}
			out.Days = append(out.Days, ads.Day{Day: r.Segments.Date, Campaign: r.Campaign.ID, CampaignName: r.Campaign.Name, Amount: amt, Currency: acc.Currency,
				Impressions: ads.Int(r.Metrics.Impressions), Clicks: ads.Int(r.Metrics.Clicks), Conversions: ads.Int(r.Metrics.Conversions)})
		}
		sort.SliceStable(out.Days, func(i, j int) bool {
			if out.Days[i].Day != out.Days[j].Day {
				return out.Days[i].Day < out.Days[j].Day
			}
			return out.Days[i].Campaign < out.Days[j].Campaign
		})
		return json.Marshal(out)
	}
	return nil, connectors.Errorf(connectors.CodeNotSupported, "ads.google has no operation %s", op)
}
