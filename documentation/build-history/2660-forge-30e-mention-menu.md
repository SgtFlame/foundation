## Forge 30e: the @ member menu (2026-11-29)

`mui.textField` takes `mentions` (`[{value, label}]`) and shows a menu while an `@` is being typed (`renderers/mui/mentions.ts`: `mentionQuery`, `mentionOptions`, `pickMention`, covered by `yarn test`), writing `@<value> ` on a pick (`ServerUI.md` › *Changed in forge 30e*). Later parts: give a message or comment box its people through `mentions` rather than asking for typed ids.
