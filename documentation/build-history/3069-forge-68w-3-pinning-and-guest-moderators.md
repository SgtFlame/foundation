### Forge 68w-3: pinning, and guests who moderate (2026-12-22)

`space.pin` is a moderator's and an owner's, and `nexus.message.pin` asks it; the `channelGuest` role holds what a guest moderator's commands write; `records.get` reads an empty id as null ([Nexus.md](../Nexus.md) › *Changed in forge 68w-3*). A later command a guest may send with a space permission needs its records in `channelGuest` too, or the permission is held and the write refused.
