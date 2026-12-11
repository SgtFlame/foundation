# Billing

The `billing` library app (`features/billing/app`, forge iteration 55): invoicing, payments and expenses for a small business, on a small ledger that is always right. Forge seeds it into every tenant after `gtm`. Its parts are built in slices (forge `plans/055-Invoicing.md` › *Slices*); this document grows with them.

## Built in forge 55a: exact money and the ledger

**Exact decimal** (`features/decimal`): values are exact rationals (`math/big`), written as decimal strings and rounded only where a scale and a mode are named (`halfUp`, the default, `halfEven`, `down`, `up`, `floor`, `ceiling`). Expressions get the functions `dec(x, scale?)`, `decAdd(a, b, …)`, `decSub`, `decMul(a, b, scale?, mode?)`, `decDiv(a, b, scale, mode?)`, `decRound(a, scale, mode?)`, `decSum(list, field?)`, `decCmp`, `decNeg` and `decAbs` (`decimal.Functions`) in the Expression node and every graph expression, workflows' `{{ }}` parameters and prefabs' `=` expressions; each returns a decimal string, so `decAdd(0.1, 0.2)` is `"0.3"`. Records keep decimal fields as strings already; a record formula still reads them as numbers.

**Entity types** (all `owner: app:billing`):

| Type | Id | What it is |
|---|---|---|
| `billingAccount` | its code (`4000`) | the chart of accounts: name, `type` (asset, liability, equity, income, expense), `active`; made from the template by the `billing.setup` tool |
| `billingPeriod` | `YYYY-MM` | a month: `status` open or closed, `entries` posted in it, who closed it and when |
| `billingEntry` | the command's target | a posted entry: date, period, memo, `total`, source (`sourceKind`, `sourceId`), `status` posted or reversed, `reverses`, `reversedBy` |
| `billingLine` | `<entry>-<n>` | a debit or a credit (scale 2) to one account, with the period and date |
| `billingBalance` | `<account>-<period>` | an account's debits, credits and net in a month |

Entries, lines, balances and periods are written only by the app's commands (`access.commands`, below); lines are never updated and no ledger record is deleted.

**Posting** (`billing.entry.post`, `cmd-billing-entry-post`): target the entry's id; args `{date, memo?, lines: [{account, debit?, credit?, memo?}], sourceKind?, sourceId?}`, or `{date, reverses, memo?}` to post the opposite of an entry's lines and mark it reversed. It is refused, with nothing written, when the entry exists, the date is not `YYYY-MM-DD`, there are fewer than two lines or more than 15, an amount is not a decimal, an account is missing or inactive, a line is not exactly one of a debit or a credit above zero, the debits and credits differ (exact decimal) or the month is closed. The entry, its lines, each account's balance in the month and the period (opened, or its `entries` counted up) commit as one batch: every posting changes its period, so a posting and the month's close are strictly ordered (plan question 1).

**Closing** (`billing.period.close`, target `YYYY-MM`): only the billing Owner (`owner` role) or the tenant's Owner; nothing posts in a closed month afterwards.

**Roles**: `owner` (everything, closing months; the installer's), `bookkeeper` (everything but closing), `viewer` (reads). **Tools**: `billing.setup` (the small-business chart, 20 accounts, where missing), `billing.trialBalance` (a month's balances, totals and whether they balance). **Query**: `billing.trialBalance {period}`.

**Tests**: Forge's `starter/crm` `TestBillingLedger` (posting, refusals, records written only by the command, reversal, closing) and `TestBillingLedgerProperty` (400 random entries, a quarter unbalanced by a cent or three, from eight workers across three months while one month closes: every trial balance is exactly zero, balances equal their lines, period counts equal their entries, nothing posts after the close); `decimal` `TestRound`, `TestFunctions`.

**Limits** (★): a command graph runs within 2 s and 200 steps (`livenodes.commandLimits`), so an entry holds at most 15 lines (one per account), and very many postings to one month at the same instant, can be refused by the time limit; postings to one month are decided one after another.

## Built in forge 55c: quotes, invoices and payments

**Entity types** (all `owner: app:billing`; customers are the CRM's companies and contacts, so `billing` requires `crm`):

| Type | Id | What it is |
|---|---|---|
| `billingSettings` | `business` | one record made by `billing.setup`: name, address, billing email, home `currency` (usd), `termsDays` (30), `quoteDays` (30), `incomeAccount`, `stripeConnection` (a `payments.stripe@1` connection), `payReturnUrl` (where a customer lands after paying), `footer`; only the billing Owner or the tenant's Owner changes it |
| `billingItem` | any | a product or service: name, rate, unit, default tax rate, income account, `active` |
| `billingTaxRate` | any | a tax: name, `percent`, the liability account it credits (2100), `active` |
| `billingQuote` | any | a quote: `number` (`Q-1001…`, autoNumber plus formula), customer, contact, date, `expires`, lines, totals, `status` (draft, sent, accepted, declined, expired), the `invoice` its acceptance made (an id, not a relation: the invoice already relates back) |
| `billingInvoice` | any | an invoice: `number` (`INV-1001…`), customer, contact, date, `due`, lines, `subtotal`, `tax`, `total`, `paid`, `credited`, `balance`, `status` (draft, open, partial, paid, void), `quote`, `entry`, `issuedAt`, `paidAt`, the Pay now link (`checkoutUrl`, `checkoutSession`), `reminders`, `remindedAt` |
| `billingPayment` | `p-<key>` (or a new id) | money received: invoice, customer, amount, date, `method` (stripe, bank, cash, check, other), reference, the account it debited, its entry |
| `billingCreditNote` | any | an amount taken off an issued invoice, with its reason and entry |

Invoices, quotes, payments and credit notes are written only by the app's commands (`access.commands`).

**Lines and totals** (`billing.invoice.save`, `billing.quote.save`): a line's rate, description and tax rate default from its item; its amount is quantity × rate and its tax amount × percent, each rounded to the cent half up in exact decimal; the totals are their sums; the due date is the date plus the terms. A save is refused when the document is no longer a draft, the customer is missing, a line names a missing or inactive item or tax rate, a number is not a decimal, or there are more than 50 lines. `billing.quote.accept` makes a draft invoice `<quote>-inv` with the quote's lines in the same commit, and `billing.invoice.void` voids a draft (an issued invoice is credited instead).

**Posting** goes through `billing.entry.post` with `effects`, so a document and its journal entry commit as one batch: `issue` (the tool `billing.issueInvoice`: Accounts receivable 1100 debited by the total against each line's income account and each tax rate's account, the invoice opened with its balance), `apply` (a payment or a credit lowers the balance and sets the status to partial or paid, refused above what is owed) and `record` (the payment or credit note record). `billing.recordPayment` debits Bank (1000), or Stripe balance (1050) for method stripe; with a `key` it is recorded once (`p-<key>`, asked again it answers `duplicate: true`). `billing.issueCreditNote` debits the income account and credits receivables.

**Pay now** (55c-2): while the settings name a Stripe connection and a `payReturnUrl`, the trigger `onInvoiceOpen` (an invoice issued, or its balance moved by a payment or credit) enqueues `billing-checkoutLink` as the app, one job per invoice and balance in cents. That job makes a payment-mode Checkout session through `payments.stripe@1` `checkout.create`, keyed by the invoice and the balance, with the invoice as `clientReference`. It keeps the session on the invoice with `billing.invoice.setCheckout`, which refuses a link made for a balance that has since moved. The trigger `onCheckoutCompleted` takes a paid one-off session and enqueues `billing-checkoutPaid` once per session. That job records the payment through `fn-billing-recordPayment` (method stripe, key the session's id), and only for the connection the settings name. A session that comes twice therefore records one payment.

**Reminders**: `billing.sendReminder` drafts a polite reminder for an open or partly paid invoice: to its contact, with what is owed, how late it is and its Pay now link. A person reviews and sends it. Called again with `sent: true`, it counts the reminder (`billing.invoice.remind`: `reminders`, `remindedAt`). Once a day, `onReminders` notifies the maker of each overdue invoice not reminded in the last seven days, once per invoice and week late. Nothing goes to a customer without a person.

**Tools**: `issueInvoice`, `recordPayment`, `issueCreditNote`, `findInvoice` (by number, customer or status, overdue included, with the balance owed), `createInvoice` (a draft from a customer's name and lines, items by name), `sendReminder`.

**Tests**: Forge's `starter/crm` `TestBillingInvoices` covers drafts priced from items, refusals, issuing, keyed and duplicate payments, overpaying, a credit note, the trial balance, quotes, voiding and the viewer. `TestBillingPayNow` covers the Pay now link, a payment on the Stripe test server recorded once, a link that follows a partial payment, and reminder drafts.

**Limits** (★): the daily reminder pass reads at most 5 000 invoices. Stripe Checkout takes the invoice's whole balance in one line, without its tax broken out. A refund on Stripe is not yet posted back.

## Built in forge 55d: subscriptions and recurring invoices

**Subscriptions through Stripe** (55d-1):

- **Items billed every period.** A `billingItem` now has `interval` (`none`, `day`, `week`, `month`, `year`). The trigger `onItemChanged` fires when a recurring item is made, or when its rate or period changes. It enqueues `billing-itemPrice` as the app, one job per item, rate in cents and period. That job makes the item's Stripe product once (`product.create`, keyed `billing-prod-<item>`). It then makes a recurring price for the rate (`price.create`, keyed by item, cents and period). It keeps both on the item (`stripeProduct`, `stripePrice`, `stripeRate`, `stripeInterval`) with `billing.item.setStripe`, which refuses a price whose rate or period has since moved. Stripe prices never change, so a new rate gets a new price on the same product.
- **The subscribe link.** The tool `billing.subscribeLink {customer, item, quantity?, trialDays?, email?}` runs as the caller. It makes a subscription-mode Checkout session on the item's current price, with seats and an optional trial (at most 730 days). It is keyed by customer, item, price, quantity, trial and day, so asking again the same day gives the same link. Its metadata `{company, item}` carries onto the Stripe subscription. It refuses an item sold once, or one whose price is still being made.
- **Subscriptions.** `billingSubscription` (id Stripe's `sub_…`) holds customer, item, status (`trialing`, `active`, `pastDue`, `unpaid`, `canceled`, `incomplete`, `incompleteExpired`, `paused`), quantity, price, `stripeCustomer`, `currentPeriodEnd`, `cancelAtPeriodEnd`, `trialEnd`, `endedAt` and `lastEventAt`. Only `billing.subscription.apply` writes it.
- **Applying Stripe's events.** The triggers `onSubscriptionCreated`, `onSubscriptionUpdated` and `onSubscriptionDeleted` enqueue `billing-subscriptionApply` as the app. Each event is a job of its own (id `billing-sev-<event>`), and the jobs are keyed by subscription (`billing-sub-<id>`), so one subscription's events run in turn. The job counts only events on the settings' connection. It takes the company and item from the metadata, or else finds the item that has the subscription's price. `billing.subscription.apply` refuses an event older than `lastEventAt`, and never brings back a canceled subscription. So an event that comes twice or out of order changes nothing.
- **Paid periods.** `onStripeInvoicePaid` takes a paid Stripe invoice of a subscription for more than nothing (a trial's first invoice is for 0). It enqueues `billing-stripeInvoicePaid` once per Stripe invoice, with the subscription's key, so it runs after the subscription's own events. That job waits, retrying, until the subscription is kept. It then drafts invoice `si-<in_…>` (one line: the item and period at the amount Stripe took), issues it (`fn-billing-issueInvoice`) and records Stripe's payment on it (`fn-billing-recordPayment`, method stripe, key `stripe-<in_…>`). Steps already done are passed over, and an invoice not yet readable to issue retries the job.
- **The customer portal.** `billing.portalLink {subscription}` opens Stripe's customer portal for the subscription's Stripe customer. Changes made there come back as events.

**Recurring invoices** (55d-2), billed by Axiom, not Stripe:

- **Schedules.** A `billingRecurring` record holds a customer, contact, lines (as `billing.invoice.save` takes them), notes, `rrule` (RFC 5545), `start`, `autoIssue` (on by default) and `active`. The app keeps `next`, `made`, `lastInvoice`, `lastDate` and `askedAt`.
- **The run.** `billing-recurringRun` expands the rule with *Expand recurrence* from `next` (the start, before the first run), so COUNT and UNTIL count from the series' start. The first date on or after it is the one due. A date still to come is only kept as `next`. A due date becomes invoice `rec-<schedule>-<yyyymmdd>`, issued when `autoIssue` is on. Then `billing.recurring.advance` moves `next` on: it refuses a schedule that has already moved on, and a rule that has ended makes the schedule inactive.
- **When it runs.** Once a day, `onRecurringDue` enqueues the run for each active schedule that is due, once per schedule and date (`billing-rec-<schedule>-<date>`) and one at a time per schedule. A schedule behind by several dates catches up one date a day. `billing.invoiceRecurring` (through `billing.recurring.billNow`, which enqueues in its own commit) bills the due date now with the same job id, so the date is billed once whoever asks first.

**Tests**: Forge's `starter/crm` `TestBillingSubscriptions` runs against the Stripe test server. It covers prices made and remade, refusals, the subscribe link, a trial, a renewal invoiced and paid once, a failed renewal, a stale event, the portal, and cancel at the end of the period. `TestBillingRecurring` covers a monthly schedule with COUNT billed date by date (asked twice, billed once) until it ends, drafts with `autoIssue` off, and nothing billed before it is due.

**Limits** (★):
- A subscription has one item. A Stripe invoice becomes one line at the amount taken, with no tax broken out.
- A failed renewal only marks the subscription past due; nobody is told yet.
- The subscribe and portal links run as the caller, who needs to be able to use the Stripe connection.
- Recurring dates are days in UTC.
