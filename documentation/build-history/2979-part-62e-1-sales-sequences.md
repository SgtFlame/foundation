## Forge 62e-1: sales sequences

`GTM.md` › *Built in forge 62e-1* and `Workflows.md` › *Built in forge 62e-1*:

- the gtm types `gtmSequence`, `gtmEnrollment` and `gtmMailbox`, the commands `gtm.enroll` and `gtm.enrollment.exit`, the tools `gtm.newSequence`, `gtm.enroll` and `gtm.sequences`;
- the workflows trigger kind `trigger.sequence`, the triggers `onEnrollment` and `onSequenceRunEnded` and the role *Sequence keeper*.

A sequence is a workflow: later parts add steps (62e-2's `gtm.sequenceEmail`) and exits (62e-3), never a second engine. Enroll only through `gtm.enroll`, which numbers each round and names its run, and end an enrollment only through `gtm.enrollment.exit` (people and the app) or the run ending; the workflows app starts and cancels the run from the enrollment. A trigger on records the app writes itself (`wfExecution`) needs `ownChanges`.
