## Forge 62d-3: `mui.htmlView` width

`mui.htmlView` takes `width` (pixels): the sandboxed frame is drawn at that width, centred, never wider than its box (`ServerUI.md`). Forge's campaign editor uses it to preview an email at a phone's 375 px. A prefab cannot set a width through `sx` (theme tokens only), so a component that needs a fixed width takes it as a prop.
