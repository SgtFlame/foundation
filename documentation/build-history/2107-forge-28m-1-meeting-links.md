## Forge 28m-1: what led to a meeting

Built 2026-11-29 (`Calendar.md` › *Changed in forge 28m*). The `calendar` library app keeps a meeting's conversations on the event (`calEvent.ledBy`, `[{entity, id, title}]`, filled by `calendar.choose` from the Hold's subject and by `calendar.answerInvitation`'s new `from`) and its notes (`calEvent.notes`, markdown). Subject details that name a list or an object reach the chat as JSON. The calendar sharing roles read working hours, so an agent can propose times again.

What later parts must do:
- Give a Hold's `subject` a `title`, and a channel message's a `channel`, so the meeting tab can name and open it (28m-2's scheduler does).
- Pass `from` to `calendar.answerInvitation` wherever an invitation came in a conversation.
- Read what led to a meeting from `ledBy`, never by reading another app's records from Calendar.
