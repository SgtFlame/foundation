### Part 62j-6: ad spend

Built in forge 62j-6 (`documentation/Ads.md`, `documentation/GTM.md` › *Built in forge 62j-6*): the read-only contract `ads.reporting@1`, the Ads test server `adstest.ads` and the suite `ads/contracttest`; the Go to market app's `gtmAdAccount` and `gtmAdSpend`, kept by the keyed `gtm-adSpendSync` job, and actual ad spend in `gtm.roi`. Later ad network types (62j-7) only implement the contract and pass the suite. A connector's `auth` error marks the whole connection failed until it is updated: test an account's own error with a non-retryable code such as `notFound`.
