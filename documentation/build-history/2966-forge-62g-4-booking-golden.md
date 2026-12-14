## Forge 62g-4: booking pages from the strategist, preview kept after bookings, person columns

`GTM.md` › *Changed in forge 62g-4*: the trigger `onBookingTaken` (with `ownChanges`) reads a page's preview again when a booking is made or its status changes; the 🧭 GTM strategist has `gtm.bookingPage` and `people.findPeople`. `ServerUI.md` › *Changed in forge 62g-4*: `mui.table` columns of `type: "person"` show a user id as the member's name. Later parts showing people in tables use that type rather than ids.
