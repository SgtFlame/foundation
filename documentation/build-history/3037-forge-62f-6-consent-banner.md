### Part 62f-6: Axiom's own consent banner

Built for forge 62f-6 (`documentation/GTM.md` › *Changed in forge 62f-6*): the gtm settings `trackingBanner`, `bannerText` and `bannerPolicy`, `gtmtrack.Settings.Banner` and `gtmtrack.Config` (the snippet's configuration), and the banner in `snippet.js` with its `_axc` choice cookie.

Later parts must: put anything new in the snippet's configuration through `gtmtrack.Config`, and set a person-supplied string in the snippet's DOM only with `textContent`.
