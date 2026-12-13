### Forge 68i-1: a guest's request waits for the team

`nexus.message.approve` refuses guests, so a channel agent's write that a guest asked for waits for a member of the team; `TestGuestAsksSpaceAgent` covers a channel agent answering a guest end to end. The `block`, `save` and `military_tech` icons joined `iconMap.ts`.

Later parts must: decide approvals of anything an outsider or guest asked for as a member only, reading `guest` from *Current user*.
