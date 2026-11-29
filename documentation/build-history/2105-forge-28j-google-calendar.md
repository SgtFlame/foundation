## Forge 28j: Google Calendar

Built 2026-11-28 (`Calendar.md` › *Built in forge 28j*, `Connectors.md` › *Changed in forge 28j*). The connector type `calendar.google` implements `calendar.events@1` on the Google Calendar API, signed in with Google. Google pushes changes through channels that the type's Registrar opens on every readable calendar and on the calendar list. `google/googletest` is an in-memory Google Calendar API written from Google's reference. In connectors, hook registrations that expire are renewed by the reconcile pass, sessions are opened again before their access token expires, and `google-channel` is a callback scheme.

What later parts must do:
- A Registrar whose service drops hooks sets `Registration.ExpiresAt`, and `Update` renews them. Nothing else is needed: the reconcile pass asks for the update a day before.
- An OAuth type reads `accessToken` from its settings at `Open` and keeps it for the session. The runtime opens a new session before the token expires.
- Microsoft (28k) reuses `calendar/providers`, passes the same suite, and adds its own callback scheme for Graph's `clientState` if `hmac-sha256` does not fit.
