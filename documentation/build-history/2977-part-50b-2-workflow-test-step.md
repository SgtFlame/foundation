## Forge 50b-2: testing a workflow's steps

`Workflows.md` › *Built in forge 50b-2*:

- the tool `workflows.testStep` (`fn-workflows-testStep`), which runs one step of the draft on what the step before it last gave and keeps its output as the step's `sample`;
- *Test input* (`workflows.testInput`);
- *Parameter value* (`workflows.paramValue`).

A step's `sample` is a list of items per output. Its tool calls are real (as the workflow's agent), so a test asks as any write does.
