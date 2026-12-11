// Package ads is the read-only contract for ad networks (forge 62j-6):
// ads.reporting@1, which the Ads test server implements now and Google Ads,
// Meta and LinkedIn Ads in 62j-7, so the go-to-market app counts ad spend
// the same way from every network. It never creates, changes or pauses an
// ad. The test server is ads/adstest and the suite every type passes is
// ads/contracttest.
package ads

import (
	"encoding/json"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// The contract's reference.
const (
	ContractID  = "ads.reporting"
	ContractRef = "ads.reporting@1"
)

// MaxDays is how many days one spend.daily call may ask about.
const MaxDays = 93

// Account is an ad account the connection may read.
type Account struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Currency string `json:"currency"`
	Zone     string `json:"zone,omitempty"`
}

// Campaign is an ad campaign of an account.
type Campaign struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Account string `json:"account"`
}

// Day is one campaign's numbers for one day. Amount is an exact decimal in
// the account's currency; a count the network does not give is left out.
type Day struct {
	Day          string `json:"day"`
	Campaign     string `json:"campaign"`
	CampaignName string `json:"campaignName,omitempty"`
	Amount       string `json:"amount"`
	Currency     string `json:"currency"`
	Impressions  *int   `json:"impressions,omitempty"`
	Clicks       *int   `json:"clicks,omitempty"`
	Conversions  *int   `json:"conversions,omitempty"`
}

// Spend is spend.daily's result: the days with spend, oldest first.
type Spend struct {
	Account string `json:"account"`
	Days    []Day  `json:"days"`
}

// Range reads spend.daily's arguments: account, from and until (days,
// until not before from, at most MaxDays apart), and the days asked for.
func Range(args json.RawMessage) (account string, days []string, err error) {
	var in struct{ Account, From, Until string }
	if err := json.Unmarshal(args, &in); err != nil {
		return "", nil, connectors.Errorf(connectors.CodeInvalid, "the arguments cannot be read: %v", err)
	}
	if in.Account == "" {
		return "", nil, connectors.Errorf(connectors.CodeInvalid, "spend.daily needs an account")
	}
	from, err1 := time.Parse(time.DateOnly, in.From)
	until, err2 := time.Parse(time.DateOnly, in.Until)
	if err1 != nil || err2 != nil {
		return "", nil, connectors.Errorf(connectors.CodeInvalid, "from and until are days like 2026-12-01")
	}
	if until.Before(from) {
		return "", nil, connectors.Errorf(connectors.CodeInvalid, "until %s is before from %s", in.Until, in.From)
	}
	n := int(until.Sub(from).Hours()/24) + 1
	if n > MaxDays {
		return "", nil, connectors.Errorf(connectors.CodeInvalid, "spend.daily takes at most %d days, not %d", MaxDays, n)
	}
	for d := from; !d.After(until); d = d.AddDate(0, 0, 1) {
		days = append(days, d.Format(time.DateOnly))
	}
	return in.Account, days, nil
}

// AccountSchema is an account's JSON Schema.
const AccountSchema = `{"type":"object","description":"An ad account","properties":{
  "id":{"type":"string","description":"The account's id at the network"},
  "name":{"type":"string","description":"Its name"},
  "currency":{"type":"string","description":"The ISO 4217 currency its spend is in, lower case, like usd"},
  "zone":{"type":"string","description":"The IANA time zone its days are counted in"}},"required":["id","name","currency"]}`

// CampaignSchema is a campaign's JSON Schema.
const CampaignSchema = `{"type":"object","description":"An ad campaign","properties":{
  "id":{"type":"string","description":"The campaign's id at the network"},
  "name":{"type":"string","description":"Its name, often carrying the UTM campaign"},
  "status":{"type":"string","description":"active, paused, ended or removed"},
  "account":{"type":"string","description":"The account it belongs to"}},"required":["id","name","status","account"]}`

// DaySchema is one campaign-day's JSON Schema.
const DaySchema = `{"type":"object","description":"One campaign's spend for one day","properties":{
  "day":{"type":"string","description":"The day, 2006-01-02, in the account's zone"},
  "campaign":{"type":"string","description":"The campaign's id"},
  "campaignName":{"type":"string","description":"The campaign's name"},
  "amount":{"type":"string","description":"What was spent, an exact decimal in the account's currency"},
  "currency":{"type":"string","description":"The currency, lower case"},
  "impressions":{"type":"integer","description":"Times the ads were shown"},
  "clicks":{"type":"integer","description":"Clicks on the ads"},
  "conversions":{"type":"integer","description":"Conversions the network counted"}},"required":["day","campaign","amount","currency"]}`

func obj(props string, required ...string) json.RawMessage {
	r := ""
	if len(required) > 0 {
		b, _ := json.Marshal(required)
		r = `,"required":` + string(b)
	}
	return json.RawMessage(`{"type":"object","properties":{` + props + `}` + r + `}`)
}

// Contract is ads.reporting@1.
func Contract() connectors.Contract {
	retryable := []string{connectors.CodeRateLimited, connectors.CodeUnavailable}
	return connectors.Contract{
		ID: ContractID, Version: 1,
		Meta: connectors.Meta{Title: "Ad reporting", Description: "Reads what an ad network spent, read only (Google Ads, Meta, LinkedIn Ads): the ad accounts the connection may read, their campaigns, and each campaign's spend, impressions, clicks and conversions per day. It never creates, changes or pauses an ad. Every network implements it, so marketing's cost per customer counts ad spend the same way everywhere.", Tags: []string{"ads", "advertising", "spend", "marketing", "reporting"}},
		Operations: []connectors.Operation{
			{
				ID: "accounts.list", Title: "List ad accounts", Description: "The ad accounts the connection may read, with their currency and time zone.",
				Effect: connectors.EffectRead, Args: obj(``),
				Result:   obj(`"accounts":{"type":"array","items":`+AccountSchema+`,"description":"The accounts"}`, "accounts"),
				Examples: []connectors.Example{{Args: json.RawMessage(`{}`), Result: json.RawMessage(`{"accounts":[{"id":"123-456-7890","name":"Axiom","currency":"usd","zone":"America/Chicago"}]}`)}},
				Errors:   append([]string{connectors.CodeAuth}, retryable...),
			},
			{
				ID: "campaigns.list", Title: "List campaigns", Description: "An account's campaigns, whatever their status.",
				Effect: connectors.EffectRead,
				Args:   obj(`"account":{"type":"string","description":"The ad account's id"}`, "account"),
				Result: obj(`"campaigns":{"type":"array","items":`+CampaignSchema+`,"description":"The campaigns"}`, "campaigns"),
				Examples: []connectors.Example{{Args: json.RawMessage(`{"account":"123-456-7890"}`),
					Result: json.RawMessage(`{"campaigns":[{"id":"c-1","name":"launch-week","status":"active","account":"123-456-7890"}]}`)}},
				Errors: append([]string{connectors.CodeInvalid, connectors.CodeNotFound, connectors.CodeAuth}, retryable...),
			},
			{
				ID: "spend.daily", Title: "Read daily spend", Description: "Each campaign's spend, impressions, clicks and conversions per day from from to until (days in the account's zone, at most 93), only days with spend, oldest first. Amounts are exact decimals in the account's currency. The last two days may still change at the network.",
				Effect: connectors.EffectRead,
				Args: obj(`"account":{"type":"string","description":"The ad account's id"},
  "from":{"type":"string","description":"The first day, 2006-01-02"},
  "until":{"type":"string","description":"The last day, 2006-01-02; at most 93 days after from"}`, "account", "from", "until"),
				Result: obj(`"account":{"type":"string","description":"The account"},
  "days":{"type":"array","items":`+DaySchema+`,"description":"Campaign-days with spend, oldest first"}`, "account", "days"),
				Examples: []connectors.Example{{Args: json.RawMessage(`{"account":"123-456-7890","from":"2026-12-01","until":"2026-12-02"}`),
					Result: json.RawMessage(`{"account":"123-456-7890","days":[{"day":"2026-12-01","campaign":"c-1","campaignName":"launch-week","amount":"42.50","currency":"usd","impressions":5100,"clicks":87,"conversions":3}]}`)}},
				Errors: append([]string{connectors.CodeInvalid, connectors.CodeNotFound, connectors.CodeAuth}, retryable...),
			},
			{
				ID: "check", Title: "Check", Description: "Signs in: whether the connection's credentials work.",
				Effect: connectors.EffectRead, Args: obj(``),
				Result:   obj(`"ok":{"type":"boolean","description":"Always true: a failure is an error"}`, "ok"),
				Examples: []connectors.Example{{Args: json.RawMessage(`{}`), Result: json.RawMessage(`{"ok":true}`)}},
				Errors:   []string{connectors.CodeAuth, connectors.CodeUnavailable},
			},
		},
	}
}

// Contribute registers ads.reporting@1.
func Contribute(reg *extensions.Registry) {
	connectors.ContributeBuiltins(reg, "ads", []connectors.Contract{Contract()}, nil)
}
