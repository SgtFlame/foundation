### Forge 35a-4: the tree primitive for the Docs app

Built 2026-11-29 ([Docs.md](Docs.md) and [ServerUI.md](ServerUI.md) › *Changed in forge 35a-4*). `mui.tree` (component and renderer, its logic in `treeRows.ts`), `docs.tree`'s `open` param and `docs.search`'s `snippet`; the Docs app itself is forge's (`starter/apps/docsapp`). Later parts: a tree of records draws with `mui.tree` over a query that answers the open nodes' children at once (as `docs.tree` with `open` does), keeping the open nodes in the prefab's state; a change to what a drop means changes `treeRows.ts` and its test.
