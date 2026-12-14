### Part 62i-2: lifecycle and workflows from revenue

Built in forge 62i-2 (`documentation/GTM.md` › *Built in forge 62i-2*).

- gtm's `onRevenueMovement` makes a company's contacts customers on new or reactivated MRR and churned once nothing of theirs counts.
- Workflows' `trigger.revenue {on}` fires on MRR movements (`onRevenue`) and on a subscription turning `pastDue` (`onPastDue`); templates *Failed payment follow-up* and *Win back a churned customer*.

**For later parts**
- Start revenue automation from `trigger.revenue`, never from billing's or Stripe's events directly.
