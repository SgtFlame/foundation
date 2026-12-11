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
