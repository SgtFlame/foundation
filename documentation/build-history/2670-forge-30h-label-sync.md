## Forge 30h: label sync (2026-11-29)

A board's labels become the project's `taskLabel`s (each keeping the tracker's id in `outsideId`), and a card's labels and its task's follow each other through the import, pull and push graphs, with labels part of the conflict check and the `synced` snapshot (`Tasks.md` › *Built in forge 30h*). Later parts: a tracker type must give label ids that stay the same, and a new synced field goes in the three sync graphs together, as labels did.
