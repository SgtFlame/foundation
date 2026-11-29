## Forge 26d-4 (rest): what the message list draws (2026-11-29)

The Nexus keeps each message's `startsDay`, `continues`, `replies`, `lastReplyAt` and `reactions` by triggers, so a virtual list row draws dividers, grouping, thread summaries and reaction chips from itself, and adds pins (`nexus.message.pin`, `nexusPin`) (`Nexus.md` › *Changed in forge 26d-4*). Later parts: a new message field a list needs is kept by a trigger as the app, never computed from other rows at render.
