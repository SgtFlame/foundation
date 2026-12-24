### Forge 77a-1: a client that stays signed in (2026-12-24)

`features/live/liveclient` renews its session, shares one kept outside it (`Keeper`), opens a dropped connection again and sends a command again under its id; the bus answers a command sent again with the target it first made (`Live.md` › *Changed in forge 77a-1*).
