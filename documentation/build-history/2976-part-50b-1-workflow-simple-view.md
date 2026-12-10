## Forge 50b-1: what the workflows' simple view reads

`Workflows.md` › *Built in forge 50b-1*:

- the live queries `workflows.chain` (*Step chain*, `workflows.Chain`: steps in run order with depth, insertion point and insertable variables with samples) and `workflows.catalog`;
- the primitive `mui.variableInput` (`ServerUI.md` › *Changed in forge 50b-1*).

A later part that shows a workflow's steps reads them through `workflows.chain` rather than ordering connections itself. A step's `sample` (the first item of its last output) is what its variables' samples show, so *Test step* (50b-2) should keep its output there.
