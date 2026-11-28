## Forge 28k: Microsoft 365 calendars

Built 2026-11-28 (`Calendar.md` › *Built in forge 28k*, `Connectors.md` › *Changed in forge 28k*). The connector type `calendar.microsoft` implements `calendar.events@1` on Microsoft Graph, signed in with Microsoft. Graph's calendar view delta gives occurrences, which the type folds back into series with their exceptions and cancelled occurrences, keeping the series it saw in its cursor. Changes arrive as change notification subscriptions per calendar, renewed in place before their three days end. `microsoft/graphtest` is an in-memory Graph written from its reference. In connectors, a hook can answer a service's check of its URL (`adapter.Challenger`), callbacks carry their query string, and `graph-client-state` is a callback scheme.

What later parts must do:
- A service that checks a hook URL before pushing (Slack's `url_verification` in 26f) answers through `adapter.Impl.Challenge`, never through `Receive`.
- Microsoft's other Graph types (Teams in 26i, Mail) reuse `graph-client-state`, the `?<scope>=` hook URL for what a notification leaves out, and the in-place renewal.
- Iteration 28 waits only for 28m (the scheduler in Nexus), which needs iteration 26's channels and mention triggers.
