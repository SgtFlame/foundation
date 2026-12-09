### Forge 47a-2: timeline windows

Built 2026-12-09 (`ServerUI.md` › *Changed in forge 47a-2*): `mui.timeline` with `entity` inside a prefab is windowed by `ui/Window.go`, with lanes and the span from one grouped aggregate. Later work: give a timeline `entity` and its query props rather than `rows` from a query, and read `milestone` and `seq` from its `move` event rather than reading the record again.
