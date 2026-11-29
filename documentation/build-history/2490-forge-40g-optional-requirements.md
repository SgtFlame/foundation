## Forge 40g: optional requirements

Built 2026-11-29 (`Apps.md` › *Changed in forge 40g*). A manifest's `requires.optionalApps` lets its parts name another app's types and queries without needing that app installed. A trigger that reads an optional app's types (`Version.TriggerNeeds`, or the trigger's `needs`) runs only while that app is installed, and the jobs runner reconciles it when the optional app is installed or removed.

Later work must follow this rule: an app that only enriches itself from another app (the CRM logging Nexus messages, Tasks taking action items from Mail) names it in `optionalApps`, not `apps`, and keeps whatever reads it in triggers.

Forge 40h's walk fixed two browser bugs in `@foundation/common`:
- `mui.chart`'s funnel drew nothing. Its slices kept their value in `y`, which Recharts spreads over each trapezoid's geometry; the value is now `v`.
- The renderer's icon map lacked `call`, `chat` and `groups`.
