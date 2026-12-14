## Forge 62h-3a and 62h-3b: LinkedIn profiles and X

`Social.md` › *Built in forge 62h-3a* and *62h-3b*, `Connectors.md` › *Changed in forge 62h-3a*: the connector types `social.linkedin` (a person's own profile, Posts API, no counts) and `social.x` (X API v2 on the tenant's own X app), the OAuth providers `linkedin` and `x`, and the simulators `linkedinsim` and `xsim`. Later parts publish to them only through `social.publishing@1` (`gtm.post.schedule`), never their APIs; posting as a LinkedIn company page needs an app LinkedIn approves for its Community Management API, a provider of its own.
