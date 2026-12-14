## Forge 62g-2: the public booking page

`features/gtm/book`: `/book/<token>` (token `b<tenant>.<page>.<mac>` on the preferences key), its times, booking and cancel-link routes acting as the gtm app, KV rate limits, and *Booking link* (`gtm.bookingLink`); `gtmBooking.cancelUrl`, which the follow-up's emails carry ([GTM.md](../GTM.md) › *Built in forge 62g-2*). The routes read free times by running the app's `gtm.bookingSlots` tool from Go (`tools.Available`), so the page and the app agree on what is free.
