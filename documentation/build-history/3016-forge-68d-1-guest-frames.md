### Part 68d-1: guest frames and the allow list

Built in forge 68d-1 (`documentation/Live.md`, `ServerUI.md` and `Nexus.md` › *Changed in forge 68d-1*): a guest's one live connection (`GET /api/v1/guest/live`, `livehandlers.Guest`, `ServeArgs.Guests`, `identity.IsGuest`) whose frames name their `tenant` and run as the guest there (`Conn.ArgsFor`, 403 `not_a_guest`, read per frame); the allow list (`live.Command|Query|Call|Extension.Guests`, `ui.Page.Guests`, `live.NotForGuests`, 403 `not_for_guests`); manifest `guests: true` on queries and pages and `Manifest.ForGuests` for commands; Nexus's `channelGuest` role kept by `onGuestMember`.

Later parts must: mark for guests (`Guests: true`, a manifest's `guests: true`) only what a guest needs, never open a whole feature; and add `tenant` to every frame the guest client sends.
