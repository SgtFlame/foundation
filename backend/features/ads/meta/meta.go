// Package meta is the ads.meta connector type (forge 62j-7):
// ads.reporting@1 on Meta's ad accounts (Facebook and Instagram ads),
// through the Marketing API (Graph version Version), signed in with
// Facebook Login (the meta OAuth provider, scope ads_read).
//
//   - accounts.list: /me/adaccounts with account_id, name, currency and
//     timezone_name.
//   - campaigns.list: /act_<id>/campaigns with effective_status.
//   - spend.daily: /act_<id>/insights at level campaign, time_increment 1,
//     between from and until; spend is a decimal string in the account's
//     currency; conversions are the offsite conversion and lead actions.
//
// Every list follows paging.next. An account id may be given with or
// without act_.
package meta

import (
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
const TypeID = "ads.meta"

// Version is the Graph API version the type speaks (each is served for
// about two years).
const Version = "v27.0"

// Scope is the permission reading ad accounts needs.
const Scope = "ads_read"

// Type is ads.meta.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{ads.ContractRef}, Source: connectors.SourceBuiltin, Settings: json.RawMessage(`{"type":"object","properties":{}}`),
		OAuth: &connectors.OAuth{Provider: oauthproviders.Meta, Scopes: []string{Scope}},
		Meta:  connectors.Meta{Title: "Meta ads", Description: "Facebook and Instagram ad accounts read through Meta's Marketing API, signed in with Facebook: implements ads.reporting@1 (the ad accounts the person may read, their campaigns and each campaign's daily spend, impressions, clicks and conversions). Read only: it never changes a campaign.", Tags: []string{"ads", "advertising", "meta", "facebook", "instagram"}},
	}
}

// Options are for tests: API the API's address (https://graph.facebook.com
// when empty) and HTTP the client.
type Options struct {
	API  string
	HTTP *http.Client
}

func (o Options) base() string {
	if o.API != "" {
		return strings.TrimRight(o.API, "/")
	}
	return "https://graph.facebook.com"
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
		return nil, connectors.Errorf(connectors.CodeAuth, "the connection is not signed in with Facebook").NotRetryable()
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

// AccountID turns act_123 or 123 into 123; "" for what is not one.
func AccountID(s string) string {
	id := strings.TrimPrefix(strings.TrimSpace(s), "act_")
	if id == "" {
		return ""
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return id
}

// apiError maps a Graph error ({error: {message, type, code}}): 190 an
// expired or revoked token, 10 and 200-299 a missing permission, 4, 17,
// 32, 613 and 80000-80014 throttling, 100 a bad parameter.
func apiError(status int, retryAfter string, raw []byte) *connectors.Error {
	var e struct {
		Error struct {
			Message string `json:"message"`
			Code    int    `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	msg := e.Error.Message
	if msg == "" {
		msg = http.StatusText(status)
	}
	switch c := e.Error.Code; {
	case c == 190, c == 102, c == 10, c >= 200 && c < 300:
		status = http.StatusUnauthorized
	case c == 4, c == 17, c == 32, c == 613, c >= 80000 && c <= 80014:
		status = http.StatusTooManyRequests
	case c == 100 && status < 500:
		status = http.StatusBadRequest
	}
	return ads.StatusError(status, retryAfter, "Meta: "+msg)
}

func (x *Session) get(u string, into any) error {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return connectors.Errorf(connectors.CodeInvalid, "%v", err)
	}
	req.Header.Set("Authorization", "Bearer "+x.token)
	res, err := x.hc.Do(req)
	if err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "Meta cannot be reached: %v", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if res.StatusCode >= 300 {
		return apiError(res.StatusCode, res.Header.Get("Retry-After"), raw)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "Meta's answer cannot be read: %v", err)
	}
	return nil
}

// list reads every page of an edge. Paging links are followed only on the
// API's own host.
func (x *Session) list(path string, q url.Values, each func(json.RawMessage)) error {
	q.Set("limit", "500")
	u := x.o.base() + "/" + Version + path + "?" + q.Encode()
	for range 200 {
		var page struct {
			Data   []json.RawMessage `json:"data"`
			Paging struct {
				Next string `json:"next"`
			} `json:"paging"`
		}
		if err := x.get(u, &page); err != nil {
			return err
		}
		for _, d := range page.Data {
			each(d)
		}
		if page.Paging.Next == "" || !strings.HasPrefix(page.Paging.Next, x.o.base()+"/") {
			return nil
		}
		u = page.Paging.Next
	}
	return nil
}

type adAccount struct {
	AccountID    string `json:"account_id"`
	Name         string `json:"name"`
	Currency     string `json:"currency"`
	TimezoneName string `json:"timezone_name"`
}

func (a adAccount) contract() ads.Account {
	return ads.Account{ID: a.AccountID, Name: a.Name, Currency: strings.ToLower(a.Currency), Zone: a.TimezoneName}
}

// conversion tells whether an action counts as a conversion.
func conversion(actionType string) bool {
	return strings.HasPrefix(actionType, "offsite_conversion.") || actionType == "lead" || actionType == "onsite_conversion.lead_grouped"
}

func (x *Session) Call(ctx adapter.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	switch op {
	case "check":
		var me struct {
			ID string `json:"id"`
		}
		if err := x.get(x.o.base()+"/"+Version+"/me?fields=id", &me); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"ok":true}`), nil
	case "accounts.list":
		out := []ads.Account{}
		err := x.list("/me/adaccounts", url.Values{"fields": {"account_id,name,currency,timezone_name"}}, func(d json.RawMessage) {
			var a adAccount
			if json.Unmarshal(d, &a) == nil && a.AccountID != "" {
				out = append(out, a.contract())
			}
		})
		if err != nil {
			return nil, err
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
		return json.Marshal(map[string]any{"accounts": out})
	case "campaigns.list":
		var in struct{ Account string }
		_ = json.Unmarshal(args, &in)
		id := AccountID(in.Account)
		if id == "" {
			return nil, connectors.Errorf(connectors.CodeInvalid, "campaigns.list needs a Meta ad account id")
		}
		out := []ads.Campaign{}
		err := x.list("/act_"+id+"/campaigns", url.Values{"fields": {"id,name,effective_status"}}, func(d json.RawMessage) {
			var c struct {
				ID              string `json:"id"`
				Name            string `json:"name"`
				EffectiveStatus string `json:"effective_status"`
			}
			if json.Unmarshal(d, &c) == nil {
				out = append(out, ads.Campaign{ID: c.ID, Name: c.Name, Status: ads.Status(c.EffectiveStatus), Account: in.Account})
			}
		})
		if err != nil {
			return nil, err
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
		return json.Marshal(map[string]any{"campaigns": out})
	case "spend.daily":
		account, days, err := ads.Range(args)
		if err != nil {
			return nil, err
		}
		id := AccountID(account)
		if id == "" {
			return nil, connectors.Errorf(connectors.CodeInvalid, "%q is not a Meta ad account id", account)
		}
		var acc adAccount
		if err := x.get(x.o.base()+"/"+Version+"/act_"+id+"?fields=account_id,name,currency,timezone_name", &acc); err != nil {
			return nil, err
		}
		tr, _ := json.Marshal(map[string]string{"since": days[0], "until": days[len(days)-1]})
		out := ads.Spend{Account: account, Days: []ads.Day{}}
		err = x.list("/act_"+id+"/insights", url.Values{
			"level": {"campaign"}, "time_increment": {"1"}, "time_range": {string(tr)},
			"fields": {"campaign_id,campaign_name,spend,impressions,clicks,actions,date_start"},
		}, func(d json.RawMessage) {
			var r struct {
				CampaignID   string `json:"campaign_id"`
				CampaignName string `json:"campaign_name"`
				Spend        string `json:"spend"`
				Impressions  any    `json:"impressions"`
				Clicks       any    `json:"clicks"`
				DateStart    string `json:"date_start"`
				Actions      []struct {
					ActionType string `json:"action_type"`
					Value      any    `json:"value"`
				} `json:"actions"`
			}
			if json.Unmarshal(d, &r) != nil {
				return
			}
			amt := ads.Amount(r.Spend)
			if !ads.Positive(amt) {
				return
			}
			day := ads.Day{Day: r.DateStart, Campaign: r.CampaignID, CampaignName: r.CampaignName, Amount: amt, Currency: strings.ToLower(acc.Currency),
				Impressions: ads.Int(r.Impressions), Clicks: ads.Int(r.Clicks)}
			if r.Actions != nil {
				n := 0
				for _, a := range r.Actions {
					if conversion(a.ActionType) {
						if v := ads.Int(a.Value); v != nil {
							n += *v
						}
					}
				}
				day.Conversions = &n
			}
			out.Days = append(out.Days, day)
		})
		if err != nil {
			return nil, err
		}
		sort.SliceStable(out.Days, func(i, j int) bool {
			if out.Days[i].Day != out.Days[j].Day {
				return out.Days[i].Day < out.Days[j].Day
			}
			return out.Days[i].Campaign < out.Days[j].Campaign
		})
		return json.Marshal(out)
	}
	return nil, connectors.Errorf(connectors.CodeNotSupported, "ads.meta has no operation %s", op)
}
