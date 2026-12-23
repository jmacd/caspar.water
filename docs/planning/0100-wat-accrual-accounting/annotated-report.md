# Follow a December invoice through the report

Design example, 2026-12-23 (UTC) · [Effort 0100](README.md) · [Accounting plan](plan.md)

**Illustrative figures only.** A water system receives a December invoice
for $200 of operations and $30 of treatment chlorine. It pays $230 in
January. Start with either [the year-end report](#where-did-the-230-go)
or [a customer's bill](#how-did-this-affect-my-bill). Both paths should
lead to the same explanation.

## Where did the $230 go?

Open **2025 / Schedule B / line 5 / 401 Operating Expenses**. The year's
amount is **$4,180**. Select it to open [Schedule B-2, page 16][b2].
The following excerpt keeps the form's line numbers and labels. In the
full view every line stays in place, including those with no activity.

| Line | Acct. No. | Account | Amount current year |
|---:|---:|---|---:|
| 4 | 615 | Power | $1,350 |
| 5 | 618 | [Other Volume Related Expenses](#why-is-chlorine-separate) | $90 |
| 6 | | Total volume related expenses | $1,440 |
| 11 | 650 | [Contract Work](#what-does-650-mean) | $2,500 |
| 14 | | Total non-volume related expenses | $2,500 |
| 15 | | Total plant operation and maintenance exp. | $3,940 |
| 25 | 684 | Insurance | $240 |
| 31 | | Net administrative and general expense | $240 |
| 32 | | **Total Operating Expenses** | **$4,180** |

The invoice contributes **$200 to line 11** and **$30 to line 5**. The
utility owed the supplier $230 on December 31, so the same invoice also
contributes **$230 to [Schedule A, line 17.2, Accounts Payable][a-credit]**.
That line answers "What did we still owe?" Adding it to expenses would
count the same work twice.

### What does 650 mean?

**650 Contract Work** records work bought from outside providers. Open
line 11 to see which kinds of work made up the $2,500:

| Formal account | What the system bought | Year | December invoice |
|---|---|---:|---:|
| 650.1 Contract Water Quality and Testing Work | Laboratory testing | $100 | $0 |
| 650.2 Other Contract Work | Monthly operations | $2,400 | $200 |

`Expense:650.200:Operations:Operator` is a local ledger name. `Expense`
identifies a cost, `650.200` places this work under CPUC **650.2**, and
`Operations:Operator` says which work the utility tracks separately. The
Class D form combines **650.1** and **650.2** on **650**. The $200 is part
of each successive total, never an additional charge.

The [account instructions, p. B45][contract] distinguish contract work
from employee labor. A repair and a new pump installation can come from the
same contractor. Follow **Repair or investment?** to compare this year's
repair expense with plant additions in A-1 and depreciation in A-2.

### Why is chlorine separate?

The supplier priced a treatment chemical separately. This example treats
it as a volume-related cost under [618, p. B44][power]. Materials bundled
into a contract price follow 650; review non-volume charges under 664.
The invoice detail, rather than the supplier name, explains the split.
Follow **Power** on line 4 to compare another volume-related cost: pump
electricity goes to 615, office lighting to 681.

### Why doesn't January show the same expense?

| Date | Debit (what increased or was paid down) | Credit (what funded it) |
|---|---|---|
| Dec 31 | 650.2 Operations $200 and 618 Chlorine $30 | 231 Accounts Payable $230 |
| Jan 15 | 231 Accounts Payable $230 | 131 Cash $230 |

December shows the work. January shows cash leaving the bank and the debt
falling by the same amount. Follow **What we owe** back to Schedule A, or
**What customers owe** to [A line 32.1, 141][a-debit] and [B-1, 460][b1]
for the distinction between billing for water and collecting payment.

## How did this affect my bill?

Choose the **October 2025 through March 2026** service period. An annual
report and a six-month bill cover different dates and different costs.
Show the calculation as a reconciliation, with links back to the report:

| Step | Illustrative amount |
|---|---:|
| 2025 B-2 line 32, all operating expenses | $4,180 |
| Less January through September 2025, outside the bill | -$3,040 |
| October through December 2025, including the $230 invoice | $1,140 |
| Add January through March 2026 operating expenses | $1,230 |
| Add eligible property tax for the six months, [B-3, 408.1][b3] | $150 |
| **Costs shared under the example policy, zero markup** | **$2,520** |
| **One of 14 shares** | **$180** |

Here all operating expenses in the interval qualify. In a real calculation
show exclusions, credits, markup and rounding explicitly. Nine billed shares
would allocate $1,620 and leave $900 unbilled. A two-share connection would
receive a $360 assessment. An individual's prior balance and payments belong
on their private statement. The tour explains the calculation without
identifying any household.

The December invoice appears once in the $1,140. The January check contributes
**$0** to the $1,230. Property tax enters through B-3 rather than B-2.
Link to the policy and authority actually in effect at the cutoff. Label a
reconstruction separately from the amount originally assessed.

## The report contract

Use the [2025 Class D template][form] as a design fixture. For each reporting
year retain that year's official workbook, instructions and revision. Create
a crosswalk keyed by **year, schedule, line and column** with the printed
title, applicable CPUC account, local paths or other source, dates, sign,
unit, calculation, evidence and review status. Control accounts and
subtotals are rollups, never additional source postings.

| Form area | Source and reconciliation |
|---|---|
| Cover, general information, excess capacity and non-tariffed services | Reviewed utility facts, authorizations and disclosures; identify the person responsible for each answer. |
| A, A-1 through A-10 | Year-end balances including prior years. Reconcile plant additions and retirements, depreciation reserves, applicable capital, retained earnings and debt schedules. A line 42.1 must equal A line 37.2. |
| B, B-1 through B-5 | Calendar-year activity. B-1 line 27 feeds B line 2; B-2 line 32 feeds B line 5. Tie 403 to A-2, taxes to B-3, non-utility results to B-4 and interest to B-5. Reconcile B line 20 to the applicable capital or earnings roll-forward. |
| C through K | Supply, deliveries, staff, advances, meters, connections, storage and pipe. Use reviewed operational records and unit conversions; reconcile G and I. A billing share is not a service connection. |
| L, M, inserts and declaration | Track loan and facility-fee schedules where applicable, supporting explanations, outstanding questions and authorized signature. |

Follow [the form instructions][instructions]: populate supplemental schedules
first, preserve locked formulas, and explain differences between prior closing
and opening balances. Calculate in cents, then reconcile whole-dollar form
inputs and calculated totals explicitly. Track **zero**, **none**,
**not applicable** and **missing evidence** separately. An unresolved answer
blocks filing readiness. The private work product is a reviewed workbook,
matching PDF and supporting schedules for the authorized signer. Filing and
publication are separate approvals.

## How the tour should work

- **Read the form.** Default to the selected year's schedules, in official
  order, with recognizable headings, line numbers, units and cross-references.
  Show period, coverage, revision, rounding and draft/filed status. Print a
  clean report with the annotations collapsed.
- **Explain this line.** Each account number and amount has a stable link.
  Expand a short plain-language definition, the source instruction and page,
  how Caspar uses the account, what goes elsewhere, and an example. Distinguish
  a Commission instruction from a local policy. Show the arithmetic, credits,
  previous-year comparison and links to related balance-sheet and bill lines.
- **Follow a question.** Offer paths such as "Why did my share change?",
  "Does a payment count twice?" and "What did we invest in?" Carry the year,
  billing interval and selected line through tables and charts. Provide
  previous, next and return-to-report links, keyboard navigation, readable
  narrow layouts and a table equivalent for every chart.
- **Ask for detail.** A reader can cite the year, schedule, line and report
  revision. An operator can reproduce that subtotal and review a proposed
  redacted explanation. Only a private review can continue to individual
  postings, original documents, customer histories and payment matches.

## Build and release

Use the retired preview's [private Watertown SQL query][private-query] as a
reference for the [independent hledger comparison](../../../cmd/internal/wat/finance_query.go).
Calculate reporting-year activity and balances independently of
[closed billing periods](../../../cmd/internal/wat/billing_costs.go). Tie
nonfinancial cells to reviewed operational sources. Reject missing, duplicate,
unmapped or disagreeing cells. The [old allowlist][preview-accounts] included
640 Materials but omitted 618 Other Volume Related Expenses. Review both
accounts across the query, sample and presentation before publishing figures.

Build a separate public dataset from approved cells only. As in the
[draft Sitegen stage][public-figures], give the renderer only those values
and public content. Keep table and chart components generic. Withhold sensitive cells
and review small groups and differences between totals for re-identification.
Use visibly labeled examples when detail would identify a person. Keep
private fields out of HTML, downloads, tooltips, URLs, search indexes and
build inputs, rather than hiding them in the browser.

**Acceptance:** the same approved amount agrees across workbook, report,
account detail and the corresponding part of the billing calculation.
A reader can explain the $230 example from either starting point. A reviewer
can reproduce it privately. A stale source, unexplained difference or failed
disclosure review stops release. Review the design on synthetic data first.

[private-query]: https://github.com/jmacd/caspar.water/blob/9c0928da749131d3c4004005bbc46e3c9208e8ae/site/finances/private.yaml
[preview-accounts]: https://github.com/jmacd/caspar.water/blob/9c0928da749131d3c4004005bbc46e3c9208e8ae/cmd/finance-preview/main.go#L53
[public-figures]: https://github.com/jmacd/caspar.water/blob/9c0928da749131d3c4004005bbc46e3c9208e8ae/site/finances/figures.yaml
[form]: https://www.cpuc.ca.gov/-/media/cpuc-website/divisions/water-division/reports/annual-reports/2025-annual-report-template---class-d.pdf
[instructions]: https://www.cpuc.ca.gov/-/media/cpuc-website/divisions/water-division/reports/annual-reports/2025-annual-report-template---class-d.pdf#page=3
[a-debit]: https://www.cpuc.ca.gov/-/media/cpuc-website/divisions/water-division/reports/annual-reports/2025-annual-report-template---class-d.pdf#page=6
[a-credit]: https://www.cpuc.ca.gov/-/media/cpuc-website/divisions/water-division/reports/annual-reports/2025-annual-report-template---class-d.pdf#page=7
[b1]: https://www.cpuc.ca.gov/-/media/cpuc-website/divisions/water-division/reports/annual-reports/2025-annual-report-template---class-d.pdf#page=15
[b2]: https://www.cpuc.ca.gov/-/media/cpuc-website/divisions/water-division/reports/annual-reports/2025-annual-report-template---class-d.pdf#page=16
[b3]: https://www.cpuc.ca.gov/-/media/cpuc-website/divisions/water-division/reports/annual-reports/2025-annual-report-template---class-d.pdf#page=17
[power]: https://www.cpuc.ca.gov/-/media/cpuc-website/divisions/water-division/reports/standard-practice/sp-u-39-w.pdf#page=45
[contract]: https://www.cpuc.ca.gov/-/media/cpuc-website/divisions/water-division/reports/standard-practice/sp-u-39-w.pdf#page=46
