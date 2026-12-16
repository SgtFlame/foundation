### Part 62f-5: uploaded images on landing pages

Built for forge 62f-5 (`documentation/GTM.md` › *Changed in forge 62f-5*): the gtm app's `gtmAsset`, `landinghtml.AssetPrefix`, `AssetID`, `Assets` and `Options.Assets`, `gtmlanding.Links` and `ContributeLinks` (superseding `ContributeJoins`, kept), `ReadAssets`, `PreviewURLs`, `PublicURLs`, the public route `/p/<tenant>/<slug>/i/<asset>` (`Deps.Assets`, `Deps.Files`).

Later parts must: reach an uploaded image from a page or an email only as `asset:<id>` resolved when drawn, never by copying a file's address into the design; and serve one publicly only when something published names it.
