### Part 62j-7: Google Ads, Meta and LinkedIn Ads

Built in forge 62j-7 (`documentation/Ads.md` › *Built in forge 62j-7*): `ads.google` (Google Ads API v26, developer token), `ads.meta` (Graph v27.0) and `ads.linkedin` (LinkedIn-Version 202611), each passing `ads/contracttest` against a simulator, wired in `wiring/ads.go`; the google, meta and linkedin OAuth providers declare the ads scopes. A new ad network only implements the contract and passes the suite. Rest.li query values (`dateRange`, `List(...)`) are written by hand, never through `url.Values`.
