### Forge 60c: a ticket's messages outside (2026-12-22)

The `support` app keeps each message that came in or went out as a `supDelivery` ([Support.md](../Support.md) › *Changed in forge 60c*), made in the ticket's own commit under a key from outside, so nothing is taken in twice. A later channel (a chat bridge, the portal) sends `support.ticket.receive` and `support.delivery.set` as its own app and never writes tickets itself. *Reply text* (`text.reply`) takes the quoted history off a plain text message, and `record.fieldValue` shows a list of files as links.
