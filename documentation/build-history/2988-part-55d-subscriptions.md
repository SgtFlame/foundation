### Part 55d: subscriptions and recurring invoices

Built in forge 55d (`documentation/Billing.md` › *Built in forge 55d*).

**Subscriptions**
- `billingItem.interval` gives a recurring item a Stripe product and price (`billing-itemPrice`, `billing.item.setStripe`).
- `billingSubscription` is kept from Stripe's subscription events by `billing.subscription.apply`, in order: stale events are refused, and a canceled subscription stays canceled.
- Paid periods become issued, paid invoices `si-<in_…>` (`billing-stripeInvoicePaid`).
- The tools are `subscribeLink` and `portalLink`.

**Recurring invoices**
- `billingRecurring` schedules bill each date of an RRULE as invoice `rec-<schedule>-<yyyymmdd>` (`billing-recurringRun`, `billing.recurring.advance`).
- The daily `onRecurringDue` and the tool `invoiceRecurring` (`billing.recurring.billNow`) start the runs.

**For later parts**
- Jobs that follow one Stripe subscription share the key `billing-sub-<id>`.
- A job that saves a record and then calls a graph that reads it retries with *Fail* (retryable) until the record is readable.
- A Function graph cannot hold *Enqueue job*: send a command that enqueues it.
