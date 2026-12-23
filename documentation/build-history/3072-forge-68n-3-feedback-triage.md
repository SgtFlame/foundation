### Forge 68n-3: a triage agent for feedback

Built 2026-12-22 (`documentation/Nexus.md` › *Changed in forge 68n-3*). `features/nexus/feedback/triage.go`: the live calls `nexus.feedback.check`, `dismiss` and `setTriage`; `makeTask` takes a summary and other posts. The entity type `nexusTriage`, the commands `triage.*`, the trigger `onFeedbackTopic`, the job `nexus-triageRun` and the editable prompt `nexus-feedbackTriage`. The primitive `feedback.triage` and the panel's parts. An agent kept by the app with a field of its own (`triageSpace`) is guarded by its access rules, so people cannot take it over. Forge holds the pages.

A press of *Add to CRM* at the same moment as another could make the author's contact twice, or be told that several contacts had the address, when the first contact appeared between two looks (found by the 68n-2 test under load, fixed with 68n-3): the contact's own id, made from the author's account, now settles it.
