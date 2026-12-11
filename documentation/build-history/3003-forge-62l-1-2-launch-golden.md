## Forge 62l-1 and 62l-2: the launch golden test

Iteration 62's golden test is Forge's (`gtm-launch`, `TestGTMLaunch`); it changed the `gtm` app ([GTM.md](GTM.md) › *Built in forge 62l-1 and 62l-2*): `gtm.plan.draft` takes `campaigns`, a booking keeps the tracking visitor and joins the visit (`onVisitorBooked`, touch kind `booking`), the tracking snippet tags booking links, and `gtm-onContact` runs on the app's own changes. A trigger that must also see records its own app writes sets `ownChanges`.
