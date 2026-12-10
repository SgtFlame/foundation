## Forge 50b-3: workflow templates

`Workflows.md` › *Built in forge 50b-3*:

- `workflows.Templates` and *Workflow templates* (`workflows.templates`);
- the query `workflows.templates` and the tool `workflows.fromTemplate`;
- the deal trigger's `stage`, `moved` and `won`.

A new template is a `Templates` entry whose trigger has a sample and whose empty settings are named in `fill`; `TestTemplates` checks it. A record trigger's `old` holds only the fields the change replaced: test a field's presence in it (`"stage" in old`) before comparing.
