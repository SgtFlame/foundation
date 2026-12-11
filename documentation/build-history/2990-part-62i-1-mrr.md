### Part 62i-1: subscription MRR and movements

Built in forge 62i-1 (`documentation/GTM.md` › *Built in forge 62i-1*).

- `gtmMrr` and `gtmMrrMovement` are kept from billing's subscriptions only by `gtm.mrr.apply` (job `gtm-mrrApply`, trigger `onSubscriptionMrr`, keyed by subscription; stale and unchanged applies are refused).
- Billing keeps `rate` and `interval` on `billingSubscription`. `billing.subscribeLink` without a trial no longer sends `trialDays: 0`.
- The tools are `gtm.revenue` (MRR, ARR, ARPA, movements, net new MRR, logo churn, trial conversion) and `gtm.cohorts`.

**For later parts**
- Read revenue from `gtmMrr` and `gtmMrrMovement`, never from Stripe or billing's invoices.
- Forge's starter seeds billing before gtm, since gtm's revenue trigger reads billing's subscriptions.
