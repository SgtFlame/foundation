## Forge 26j-1, more: windowed lists scroll to a record (2026-11-29)

`mui.virtualList`/`mui.virtualGrid` take `scrollTo` (a record id): the window walks to it and the browser scrolls there once per id; the window's state keeps the rows on screen at `shown` for subject details. Later parts: open a list at a record with `scrollTo`, not by paging.
`scrollToIndex` and `indexAs` (forge 26d-4) do the same by index and give a row its index.
Opening a page no longer waits for a windowed list's count (forge 26d-4's 50 000 message check, `FOUNDATION_LARGE=1`).
