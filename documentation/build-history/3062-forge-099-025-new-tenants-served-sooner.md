### Forge 099-025: a new tenant's jobs run within seconds (2026-12-22)

`jobs.Runner.Start` looks for new tenants every `Options.Discover` (5 s), as `Discover` always said, instead of every twelfth of it (a minute). A tenant made after the runner first listed them, such as the global tenant on a server's first start, had no triggers for up to a minute, so roles that apps grant by trigger came that late ([Jobs.md](../Jobs.md)). Later parts: anything that makes a tenant and then relies on its apps' triggers waits for what the trigger does, never for a fixed time.
