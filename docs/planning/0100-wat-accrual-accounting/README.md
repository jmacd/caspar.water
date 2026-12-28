# 0100 - Wat: accrual accounting and an annotated Class D report

**Partial** · First record: 2026-12-23 (UTC)

A contractor finishes work in December and receives payment in January.
Which year's expenses include the work? Where does the unpaid amount appear
on December 31? Which water bill includes it? The operator, the Commission
and a customer should be able to follow the same figures to three different
answers.

**Current decision, 2026-12-25 (UTC):** Continue in [Wat](../../../cmd/wat/README.md)
and its [bank statement editor](../../../cmd/wat/README.md#work-through-a-bank-statement).
The existing annual hledger journals are the books. The operator can edit
them by hand or in Wat. Keep supporting documents in the operator's own
`receipts/` folders and record readable paths in the entries they support.

Start with [one withdrawal and its invoice](execution.md#working-through-a-statement).
Extend `wat check` and **Check books** to explain missing evidence and
accrual exceptions. Keep the original payment, classifications and amounts
unless a reviewed correction calls for a change. This supersedes the
separate `wat2` workspace as the route to adoption.

## Documents

| Document | First record (UTC) | Purpose |
|---|---|---|
| [From the Wat prototype to monthly accrual books](plan.md) | 2026-12-23 | Original proposal, accounting objectives and acceptance criteria |
| [Accruals and receipt paths in Wat](execution.md) | 2026-12-23 | Current statement workflow, journal annotations, checks and the earlier `wat2` proposal |
| [Follow a December invoice through the report](annotated-report.md) | 2026-12-23 | A worked design for the report, account annotations and customer tour using invented figures |

## Starting point and outcome

[PR #88](https://github.com/jmacd/caspar.water/pull/88) merged the v1 prototype,
original proposal and worked report in [b68fb5f](https://github.com/jmacd/caspar.water/commit/b68fb5f38be6e0bf0b26b7ac43ad8fe56827a681).
[jmacd/watertown#246](https://github.com/jmacd/watertown/pull/246) supplied
effective posting dates, SQL input options and generic Sitegen tables and
charts. Both merged on 2026-12-23 (UTC).

At [the opening revision](https://github.com/jmacd/caspar.water/tree/a066a9c780d8b7cd236316b718bad6e3ea3ceb68),
the [Wat prototype](../../../cmd/wat/README.md) already had
[billing evidence](https://github.com/jmacd/caspar.water/commit/395e235608fa04b0ba067a08a67ace2460152f94),
[service history and dated shares](https://github.com/jmacd/caspar.water/commit/f1bb9dfd88239bc8d336234501f9b4f431148e1f),
[annual journals](https://github.com/jmacd/caspar.water/commit/9b2659de5bcf7a4ff3a4b6120af996e1fae7a3dc),
[posting locks](https://github.com/jmacd/caspar.water/commit/59ea7e153bb9f43f593486359022efe889318a04)
and [selected accruals](https://github.com/jmacd/caspar.water/commit/3a38fc478f9ab9e4e7fcc6076e3bf4c9f627287b).
The [account-renaming design](../../../cmd/wat/account-renaming-design.md)
explains why changes to historical evidence need explicit review.

The [local finance preview](https://github.com/jmacd/caspar.water/commit/9c0928da749131d3c4004005bbc46e3c9208e8ae)
demonstrated [independent checks on private aggregates](https://github.com/jmacd/caspar.water/commit/2317c75dba8a609a305d9ceea203d3168f2cc895).
The [draft site and launcher were removed](https://github.com/jmacd/caspar.water/commit/10e343ca87f356a31da814654411a97e9309cff4).
Wat retains the [closed-period JSON export](../../../cmd/wat/README.md#export-costs-and-financial-statements-for-closed-billing-periods).

**Prototype decision, 2026-12-23 (UTC):** Try a new Go CLI and fresh
workspace based on the journals already written. The [Wat v2 experiment](../../../cmd/wat2/README.md)
([77dedea](https://github.com/jmacd/caspar.water/commit/77dedeaca84c73fc7e874066e5c0ac2685ccfde1))
stages historical journals, links evidence and produces a separate reconstruction with
[reviewed timing adjustments](../../../cmd/internal/wat2/history_test.go).
New invoices use the Wat transaction editor, posting and as-of payables
with [Class D line contributions](../../../cmd/internal/wat2/invoice_test.go).
The [synthetic year rehearsal](../../../cmd/wat2/README.md#automated-rehearsals)
([25aa32d](https://github.com/jmacd/caspar.water/commit/25aa32dce63239ec53572436f8e8ffeea9836dbb))
reproduces the worked example's $4,180 operating expense and $230 year-end
payable from historical journals in either arrival order. The January
payment is in the historical input; the rehearsal checks the reconstructed
balances against [independent hledger assertions](../../../cmd/wat2/testdata/year/expected.journal).

The original Wat now has [mandatory accrual and receipt checks](../../../cmd/wat/README.md#accrual-and-receipt-checks),
including [payable balances and configurable monthly expense coverage](https://github.com/jmacd/caspar.water/commit/4a3277b275480d38f689e305195df16dfcf5f399).
Each successfully extracted bank PDF has one adjacent `-extract.json`.
[Amortization markers](https://github.com/jmacd/caspar.water/commit/79ed2a7b024371173e99d58e36aef33d34617f2b)
protect prepaid postings. The [F7 receipt picker](https://github.com/jmacd/caspar.water/commit/2564d1b990a298167ff367b18bdb21afb58e86fc)
links supporting files in place. The [synthetic cases](../../../cmd/internal/wat/accrual_test.go)
cover split payments, missing evidence and review in the original editor.
Drafting a missing obligation directly from a bank row, private corrections,
monthly close, the full annual report and publication remain open.

Related Watertown work: [0027 SQL-derived tables](https://github.com/jmacd/watertown/tree/3de995a9d2b17bd02195fcfbcc8b2b2afbb9ee09/docs/planning/0027-sql-derived)
· [0056 Sitegen and the Caspar site](https://github.com/jmacd/watertown/tree/3de995a9d2b17bd02195fcfbcc8b2b2afbb9ee09/docs/planning/0056-sitegen)
· [0104 External programs as factories](https://github.com/jmacd/watertown/tree/3de995a9d2b17bd02195fcfbcc8b2b2afbb9ee09/docs/planning/0104-exec-factory)

Previous: none yet · [Planning history](../README.md#december-2026) · Next: [0101 Deployment](../0101-deployment/README.md)
