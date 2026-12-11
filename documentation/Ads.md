# Ad reporting

Read-only ad network reporting (forge 62j-6): what an ad network spent, so the go-to-market app counts actual ad spend in its cost per customer. It never creates, changes or pauses an ad.

## Built in forge 62j-6

- **`ads.reporting@1`** (`features/ads`): `accounts.list` (accounts with their currency and zone), `campaigns.list {account}` and `spend.daily {account, from, until}` (each campaign's spend, impressions, clicks and conversions per day in the account's zone, at most 93 days, only days with spend, oldest first; amounts are exact decimal strings in the account's currency), and `check`. All are `read`; `ads.Range` checks `spend.daily`'s arguments the same way in every type.
- **The Ads test server** (`ads/adstest`): the builtin type `adstest.ads` keeps pretend ad networks in memory (connections naming the same `network` share one) and is scripted through `adstest.control@1`: `account`, `campaign`, `spend` (a campaign's day; an amount of 0 with no counts removes it), `fail` (the next calls of an operation fail with an error code) and `state`. `adstest.call` and the live query `adstest.state` drive it, for `forge adstest`.
- **The suite** (`ads/contracttest.Run`): check, accounts with a currency, campaigns of the account, `spend.daily` refusing a bad range or one past 93 days, days inside the range, oldest first, in the account's currency, for listed campaigns, and a seeded day read back exactly. Every type passes it; Google Ads, Meta and LinkedIn Ads do against their simulators in 62j-7.
- **Wiring**: `wiring/ads.go`. A test fixture that seeds Forge's starter registers `ads.Contribute`, since the Go to market app's `gtmAdAccount` names the contract.
