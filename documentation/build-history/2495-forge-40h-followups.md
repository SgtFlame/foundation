### After forge 40h: CRM follow-ups (Foundation side)
- `records/data` expands `user` fields as relations to `user` (`Records.md` › *Changed after forge 40h*).
- `mui.text` `time`/`timeFormat`, the people picker for `user` fields, the funnel drawn as bands (`ServerUI.md` › *Changed after forge 40h*).
- The `crm` library's `crm.pipelineTotals` names each owner in `groups[].name`.
- **Later work**: show times with `mui.text`'s `time` (never formatted on the server); a free-solo MUI `Autocomplete` whose labels arrive late needs a `key` that changes with them, or it keeps the first text it showed.
