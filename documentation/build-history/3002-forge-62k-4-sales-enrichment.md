## Forge 62k-4: the Sales app's enrichment

Forge's screens for enrichment (forge `CRMApp.md` › *Built in part 62k-4*), with three Foundation changes ([Enrichment.md](Enrichment.md) › *Changed in forge 62k-4*): `enrichtest.Resolver` wired as *Verify email*'s resolver, the crm enrichment jobs retrying a refused save, and `Records.upload` sending multipart (browser uploads had been refused since they were built). Any new client method that posts a `FormData` must set `Content-Type: multipart/form-data`, because the shared client defaults to JSON. Part 62k is done.
