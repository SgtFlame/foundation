// Package linkedin is the ads.linkedin connector type (forge 62j-7):
// ads.reporting@1 on LinkedIn ad accounts (Campaign Manager), through
// LinkedIn's Advertising API (LinkedIn-Version Version), signed in with
// LinkedIn (the linkedin OAuth provider, scopes r_ads and
// r_ads_reporting with openid and profile for the account's name, the ads scopes an app gets once LinkedIn approves it for the
// Advertising API).
//
//   - accounts.list: /rest/adAccounts?q=search for the accounts the person
//     may read, with their currency.
//   - campaigns.list: /rest/adAccounts/<id>/adCampaigns?q=search.
//   - spend.daily: /rest/adAnalytics?q=analytics pivoted by CAMPAIGN,
//     daily, over the account; costInLocalCurrency becomes an exact decimal
//     in the account's currency, external website conversions the
//     conversions, and names come from the account's campaigns. LinkedIn
//     counts days in UTC.
//
// Lists page by pageToken.
package linkedin

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/ads"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	oauthproviders "github.com/SgtFlame/foundation/backend/features/connectors/oauth/providers"
)

// TypeID is the connector type.
const TypeID = "ads.linkedin"

// Version is the LinkedIn-Version header the type speaks (YYYYMM; each
// version is served for a year).
const Version = "202611"

// Scopes ads.linkedin asks for.
var Scopes = []string{"openid", "profile", "r_ads", "r_ads_reporting"}

// Type is ads.linkedin.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{ads.ContractRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(`{"type":"object","properties":{}}`),
		OAuth: &connectors.OAuth{Provider: oauthproviders.LinkedIn, Scopes: Scopes},
		Meta:  connectors.Meta{Title: "LinkedIn ads", Description: "LinkedIn Campaign Manager ad accounts read through LinkedIn's Advertising API, signed in with LinkedIn (the app needs LinkedIn's approval for the Advertising API): implements ads.reporting@1 (the ad accounts the person may read, their campaigns and each campaign's daily cost, impressions, clicks and conversions). Read only: it never changes a campaign.", Tags: []string{"ads", "advertising", "linkedin"}},
	}
}

// Options are for tests: API the API's address (https://api.linkedin.com
// when empty) and HTTP the client.
type Options struct {
	API  string
	HTTP *http.Client
}

func (o Options) base() string {
	if o.API != "" {
		return strings.TrimRight(o.API, "/")
	}
	return "https://api.linkedin.com"
}

// Impl is the adapter implementation.
func Impl(o Options) adapter.Impl {
	return adapter.Impl{Type: TypeID, Open: func(ctx adapter.Context, conn adapter.Connection) (adapter.Session, error) {
		return Open(conn, o)
	}}
}

// Open opens a connection's session.
func Open(conn adapter.Connection, o Options) (*Session, error) {
	var st struct {
		AccessToken string `json:"accessToken"`
	}
	if len(conn.Settings) > 0 {
		if err := json.Unmarshal(conn.Settings, &st); err != nil {
			return nil, connectors.Errorf(connectors.CodeInvalid, "the connection's settings are not valid: %v", err)
		}
	}
	if st.AccessToken == "" {
		return nil, connectors.Errorf(connectors.CodeAuth, "the connection is not signed in with LinkedIn").NotRetryable()
	}
	hc := &http.Client{Timeout: 60 * time.Second}
	if o.HTTP != nil {
		hc = o.HTTP
	}
	return &Session{o: o, token: st.AccessToken, hc: hc}, nil
}

// Session is one connection's sign-in.
type Session struct {
	o     Options
	token string
	hc    *http.Client
}

func (x *Session) Close() error { return nil }

// AccountID turns urn:li:sponsoredAccount:123 or 123 into 123; "" for
// what is not one.
func AccountID(s string) string {
	id := strings.TrimPrefix(strings.TrimSpace(s), "urn:li:sponsoredAccount:")
	if _, err := strconv.ParseUint(id, 10, 64); err != nil {
		return ""
	}
	return id
}

func apiError(status int, retryAfter string, raw []byte) *connectors.Error {
	var e struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &e)
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(status)
	}
	return ads.StatusError(status, retryAfter, "LinkedIn: "+msg)
}

// get requests path?query (query already in Rest.li form) with the
// connection's token and LinkedIn's version headers.
func (x *Session) get(path, query string, into any) error {
	u := x.o.base() + path
	if query != "" {
		u += "?" + query
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return connectors.Errorf(connectors.CodeInvalid, "%v", err)
	}
	req.Header.Set("Authorization", "Bearer "+x.token)
	req.Header.Set("LinkedIn-Version", Version)
	req.Header.Set("X-Restli-Protocol-Version", "2.0.0")
	res, err := x.hc.Do(req)
	if err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "LinkedIn cannot be reached: %v", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if res.StatusCode >= 300 {
		return apiError(res.StatusCode, res.Header.Get("Retry-After"), raw)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "LinkedIn's answer cannot be read: %v", err)
	}
	return nil
}

// search reads every page of a q=search finder.
func (x *Session) search(path, query string, each func(json.RawMessage)) error {
	token := ""
	for range 200 {
		q := query + "&pageSize=100"
		if token != "" {
			q += "&pageToken=" + url.QueryEscape(token)
		}
		var page struct {
			Elements []json.RawMessage `json:"elements"`
			Metadata struct {
				NextPageToken string `json:"nextPageToken"`
			} `json:"metadata"`
		}
		if err := x.get(path, q, &page); err != nil {
			return err
		}
		for _, e := range page.Elements {
			each(e)
		}
		if page.Metadata.NextPageToken == "" {
			return nil
		}
		token = page.Metadata.NextPageToken
	}
	return nil
}

type adAccount struct {
	ID       json.Number `json:"id"`
	Name     string      `json:"name"`
	Currency string      `json:"currency"`
}

func (x *Session) campaigns(id string) ([]ads.Campaign, error) {
	out := []ads.Campaign{}
	err := x.search("/rest/adAccounts/"+id+"/adCampaigns", "q=search", func(e json.RawMessage) {
		var c struct {
			ID     json.Number `json:"id"`
			Name   string      `json:"name"`
			Status string      `json:"status"`
		}
		if json.Unmarshal(e, &c) == nil && c.ID != "" {
			out = append(out, ads.Campaign{ID: c.ID.String(), Name: c.Name, Status: ads.Status(c.Status), Account: id})
		}
	})
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, err
}

func restliDate(d string) string {
	t, _ := time.Parse(time.DateOnly, d)
	return fmt.Sprintf("(year:%d,month:%d,day:%d)", t.Year(), int(t.Month()), t.Day())
}

func (x *Session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	switch op {
	case "check", "accounts.list":
		out := []ads.Account{}
		err := x.search("/rest/adAccounts", "q=search&search=(status:(values:List(ACTIVE,DRAFT,CANCELED)))", func(e json.RawMessage) {
			var a adAccount
			if json.Unmarshal(e, &a) == nil && a.ID != "" {
				out = append(out, ads.Account{ID: a.ID.String(), Name: a.Name, Currency: strings.ToLower(a.Currency), Zone: "UTC"})
			}
		})
		if err != nil {
			return nil, err
		}
		if op == "check" {
			return json.RawMessage(`{"ok":true}`), nil
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
		return json.Marshal(map[string]any{"accounts": out})
	case "campaigns.list":
		var in struct{ Account string }
		_ = json.Unmarshal(args, &in)
		id := AccountID(in.Account)
		if id == "" {
			return nil, connectors.Errorf(connectors.CodeInvalid, "campaigns.list needs a LinkedIn ad account id")
		}
		cs, err := x.campaigns(id)
		if err != nil {
			return nil, err
		}
		for i := range cs {
			cs[i].Account = in.Account
		}
		return json.Marshal(map[string]any{"campaigns": cs})
	case "spend.daily":
		account, days, err := ads.Range(args)
		if err != nil {
			return nil, err
		}
		id := AccountID(account)
		if id == "" {
			return nil, connectors.Errorf(connectors.CodeInvalid, "%q is not a LinkedIn ad account id", account)
		}
		var acc adAccount
		if err := x.get("/rest/adAccounts/"+id, "", &acc); err != nil {
			return nil, err
		}
		cs, err := x.campaigns(id)
		if err != nil {
			return nil, err
		}
		names := map[string]string{}
		for _, c := range cs {
			names[c.ID] = c.Name
		}
		q := "q=analytics&pivot=CAMPAIGN&timeGranularity=DAILY" +
			"&dateRange=(start:" + restliDate(days[0]) + ",end:" + restliDate(days[len(days)-1]) + ")" +
			"&accounts=List(" + url.QueryEscape("urn:li:sponsoredAccount:"+id) + ")" +
			"&fields=dateRange,pivotValues,costInLocalCurrency,impressions,clicks,externalWebsiteConversions"
		var res struct {
			Elements []struct {
				PivotValues []string `json:"pivotValues"`
				DateRange   struct {
					Start struct{ Year, Month, Day int } `json:"start"`
				} `json:"dateRange"`
				CostInLocalCurrency        string `json:"costInLocalCurrency"`
				Impressions                any    `json:"impressions"`
				Clicks                     any    `json:"clicks"`
				ExternalWebsiteConversions any    `json:"externalWebsiteConversions"`
			} `json:"elements"`
		}
		if err := x.get("/rest/adAnalytics", q, &res); err != nil {
			return nil, err
		}
		out := ads.Spend{Account: account, Days: []ads.Day{}}
		for _, e := range res.Elements {
			amt := ads.Amount(e.CostInLocalCurrency)
			if !ads.Positive(amt) || len(e.PivotValues) == 0 {
				continue
			}
			c := strings.TrimPrefix(e.PivotValues[0], "urn:li:sponsoredCampaign:")
			s := e.DateRange.Start
			out.Days = append(out.Days, ads.Day{Day: fmt.Sprintf("%04d-%02d-%02d", s.Year, s.Month, s.Day), Campaign: c, CampaignName: names[c], Amount: amt, Currency: strings.ToLower(acc.Currency),
				Impressions: ads.Int(e.Impressions), Clicks: ads.Int(e.Clicks), Conversions: ads.Int(e.ExternalWebsiteConversions)})
		}
		sort.SliceStable(out.Days, func(i, j int) bool {
			if out.Days[i].Day != out.Days[j].Day {
				return out.Days[i].Day < out.Days[j].Day
			}
			return out.Days[i].Campaign < out.Days[j].Campaign
		})
		return json.Marshal(out)
	}
	return nil, connectors.Errorf(connectors.CodeNotSupported, "ads.linkedin has no operation %s", op)
}
