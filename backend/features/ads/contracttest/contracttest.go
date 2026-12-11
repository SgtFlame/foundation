// Package contracttest is the suite every ads.reporting@1 type passes
// (forge 62j-6): the Ads test server here, Google Ads, Meta and LinkedIn
// Ads against their simulators in 62j-7.
package contracttest

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/ads"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/decimal"
)

// Caller calls one ads.reporting operation of the type under test.
type Caller func(op string, args any) (json.RawMessage, error)

// Options say what the suite may use.
type Options struct {
	// Account is an account the connection reads that has spend between
	// From and Until; the first account listed when empty.
	Account string
	// From and Until bound the days the suite reads; the last 30 days
	// when empty.
	From, Until string
	// Seed puts known spend at the network before the suite reads it
	// (the test server's control): it returns the account, a campaign of
	// it, a day and the amount spent that day. Nil checks only shapes.
	Seed func() (account, campaign, day, amount string, err error)
}

// Code is the connector error code of err, "" for another error.
func Code(err error) string {
	var ce *connectors.Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// Run runs the suite: check signs in; accounts.list gives accounts with a
// currency; campaigns.list gives the account's campaigns; spend.daily
// refuses a bad range or one past MaxDays, and gives days within the
// range, oldest first, with exact decimal amounts in the account's
// currency for campaigns it listed; a seeded day reads back exactly.
func Run(t *testing.T, call Caller, o Options) {
	t.Helper()
	must := func(op string, args any, into any) {
		t.Helper()
		raw, err := call(op, args)
		if err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		if err := json.Unmarshal(raw, into); err != nil {
			t.Fatalf("%s gave %s: %v", op, raw, err)
		}
	}
	var seeded struct{ account, campaign, day, amount string }
	if o.Seed != nil {
		a, c, d, amt, err := o.Seed()
		if err != nil {
			t.Fatalf("seed: %v", err)
		}
		seeded.account, seeded.campaign, seeded.day, seeded.amount = a, c, d, amt
		if o.Account == "" {
			o.Account = a
		}
		if o.From == "" {
			o.From, o.Until = d, d
		}
	}
	var ok struct{ OK bool }
	if must("check", map[string]any{}, &ok); !ok.OK {
		t.Fatalf("check did not say ok")
	}
	var accounts struct{ Accounts []ads.Account }
	must("accounts.list", map[string]any{}, &accounts)
	if len(accounts.Accounts) == 0 {
		t.Fatalf("accounts.list gave no account")
	}
	var account *ads.Account
	for i, a := range accounts.Accounts {
		if a.ID == "" || a.Name == "" || a.Currency == "" {
			t.Fatalf("account %d lacks an id, name or currency: %+v", i, a)
		}
		if a.Zone != "" {
			if _, err := time.LoadLocation(a.Zone); err != nil {
				t.Fatalf("account %s zone %q: %v", a.ID, a.Zone, err)
			}
		}
		if o.Account == "" || a.ID == o.Account {
			if account == nil {
				account = &accounts.Accounts[i]
			}
		}
	}
	if account == nil {
		t.Fatalf("accounts.list does not list %s", o.Account)
	}
	var campaigns struct{ Campaigns []ads.Campaign }
	must("campaigns.list", map[string]any{"account": account.ID}, &campaigns)
	known := map[string]bool{}
	for _, c := range campaigns.Campaigns {
		if c.ID == "" || c.Name == "" || c.Account != account.ID {
			t.Fatalf("campaign %+v lacks an id or name or is another account's", c)
		}
		known[c.ID] = true
	}
	if _, err := call("campaigns.list", map[string]any{}); Code(err) != connectors.CodeInvalid {
		t.Fatalf("campaigns.list without an account: %v, want invalid", err)
	}
	if o.From == "" {
		now := time.Now().UTC()
		o.From, o.Until = now.AddDate(0, 0, -29).Format(time.DateOnly), now.Format(time.DateOnly)
	}
	for name, args := range map[string]map[string]any{
		"no account":    {"from": o.From, "until": o.Until},
		"until < from":  {"account": account.ID, "from": "2026-12-02", "until": "2026-12-01"},
		"not a day":     {"account": account.ID, "from": "Dec 1", "until": "2026-12-01"},
		"past max days": {"account": account.ID, "from": "2026-01-01", "until": "2026-12-01"},
	} {
		if _, err := call("spend.daily", args); Code(err) != connectors.CodeInvalid {
			t.Fatalf("spend.daily with %s: %v, want invalid", name, err)
		}
	}
	var spend ads.Spend
	must("spend.daily", map[string]any{"account": account.ID, "from": o.From, "until": o.Until}, &spend)
	if spend.Account != account.ID {
		t.Fatalf("spend.daily answered for account %q", spend.Account)
	}
	prev := ""
	found := false
	for _, d := range spend.Days {
		if d.Day < o.From || d.Day > o.Until {
			t.Fatalf("day %s is outside %s to %s", d.Day, o.From, o.Until)
		}
		if d.Day < prev {
			t.Fatalf("days are not oldest first: %s after %s", d.Day, prev)
		}
		prev = d.Day
		if _, err := decimal.Parse(d.Amount); err != nil {
			t.Fatalf("amount %q is not a decimal", d.Amount)
		}
		if d.Currency != account.Currency {
			t.Fatalf("day %s is in %s, the account in %s", d.Day, d.Currency, account.Currency)
		}
		if !known[d.Campaign] {
			t.Fatalf("day %s names campaign %s, which campaigns.list did not list", d.Day, d.Campaign)
		}
		if d.Campaign == seeded.campaign && d.Day == seeded.day {
			found = true
			want, _ := decimal.Parse(seeded.amount)
			got, _ := decimal.Parse(d.Amount)
			if want.Cmp(got) != 0 {
				t.Fatalf("seeded %s on %s, read %s", seeded.amount, d.Day, d.Amount)
			}
		}
	}
	if o.Seed != nil && !found {
		t.Fatalf("spend.daily did not give the seeded day %s of %s: %+v", seeded.day, seeded.campaign, spend.Days)
	}
}
