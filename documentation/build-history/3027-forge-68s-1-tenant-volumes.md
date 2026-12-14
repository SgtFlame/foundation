### Part 68s-1: Volumes in every tenant

Built for forge 68s-1 (`documentation/MultiTenant.md` › *Changed in forge 68s-1*): per-tenant knowledge base roots `<kb-root>/tenants/<id>`, moved once from the single-tenant layout by `kbservice.MoveToTenants` (marker `.tenants`, resumable); kb, volume and collab services resolve the principal's root (`RootFor`) or the file's (`TenantOfFile`); the index keeps a LanceDB store per tenant (`lancestore.Tenants`, `indeximpl.WithStores`) and the `library` source searches the caller's; `kbhandlers.InTenant`, `kbservice.InTenant` and the Volumes command's tenant-1 check are gone; repository mirrors stay in tenant 1's root.

Later parts must: resolve every Volume path through `RootFor`/`TenantOfFile`, never the configured root; put test files under `kbservice.TenantRoot(base, 1)`; run background work on a file as its tenant (`docs.Saved.Tenant`).
