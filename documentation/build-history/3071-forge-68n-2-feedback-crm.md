### Forge 68n-2: a post in the CRM

Built 2026-12-22 (`documentation/Nexus.md` › *Changed in forge 68n-2*). `features/nexus/feedback/crm.go`: the live calls `nexus.feedback.crmLook` and `addToCrm`, which log a post as a note on its author's contact in the caller's own tenant, found by the email of the author's account, and make the contact on a press when there is none. The primitive `feedback.crm` and its panel in the workbench. Nothing is written in the space's tenant. Forge holds the pages.
