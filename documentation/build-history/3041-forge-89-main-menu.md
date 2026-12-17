### Forge 89: one main menu, with favorites

The workbench's side bar and Editors view became one `MainMenu` of sections (`documentation/Contributors.md` › *Built in forge 89*), and each workspace holds its favorites and the menu's state (`documentation/Workspaces.md` › *Built in forge 89*): `workspace.favorite` and `workspace.menu`, which need no version and do not raise it. Later parts: contribute a command or side view with a `section`; give a new kind of thing favorites with a `workbench.subjectOpener` and a `workbench.favoriteSource`. Tested by `TestFavorites` and `TestMenu`.
