## Forge 62e-2: sequence emails

`GTM.md` › *Built in forge 62e-2* and `Apps.md` › *Changed in forge 62e-2*:

- `gtmSequenceSend`, the email step `gtm.sequenceEmail`, the trigger `onSequenceSend` and the job `gtm-sequenceSend` (window, daily cap, threading, consent checked again), the role *Sequence sender*;
- a manifest tool's graph that declares the On call input `callKey` gets the call's idempotency key (a workflow step's `<step>-<item>`), hidden from the model.

A tool that writes from a workflow step names what it writes by its `callKey`, so a step tried again writes once. Count what a shared resource may still do (a mailbox's daily cap) inside jobs keyed by that resource, which run one at a time, rather than with a counter.
