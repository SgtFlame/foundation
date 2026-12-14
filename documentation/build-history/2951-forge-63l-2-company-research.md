## Forge 63l-2: company research

The `crm` app researches a company from its website ([CRM.md](../CRM.md) › *Built in forge 63l-2*): new `crmCompany` fields and the `crmCompanyNews` type, `crm.company.research` and the app-only `crm.company.saveResearch`, the job `crm-researchCompany` over `web.pages@1` and the agent graph `crm-researcher`, the triggers `crm-onResearchAsked`, `crm-onCompanyCreated`, `crm-onResearchDay` and `crm-onCompanyNews`, the tools `crm.researchCompany` and `crm.callPrep`, and the settings `researchOnCreate`, `researchMonthly` and `researchMonths`. Depends on 63l-1.

For later parts:
- A job a person's command starts runs as that person; when its result must be written by the app alone, have the command change the record and a trigger (with `ownChanges`) enqueue the job, as `crm-onResearchAsked` does.
- An installed tool's `passages` reach the caller as segments; its content carries only their count.
- 63l-3 draws the research on the company tab and lets a person accept or dismiss `researchSuggestions` (by `record.update`, which leaves `researchSources` as it is).
