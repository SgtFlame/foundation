### Forge 23e-5b: bus diagram and collapse (2026-12-20)

Two primitives for forge's run view: `mui.busDiagram` (a machine with its containers on a bridge, each box tinted by tone, with progress and a pulse while active) and `mui.collapse` (children and preformatted text folded behind a summary) ([ServerUI.md](../ServerUI.md) › *Changed in forge 23e-5b*). Later parts: draw machines and their state with `mui.busDiagram` bound to records, never a picture; fold long output with `mui.collapse`'s `text`.
