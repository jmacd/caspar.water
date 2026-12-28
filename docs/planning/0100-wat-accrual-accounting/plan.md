# From the Wat prototype to monthly accrual books

Proposal, 2026-12-23 (UTC) · [Effort 0100](README.md) · [Worked report and customer tour](annotated-report.md)

**Update, 2026-12-25 (UTC):** The [current execution decision](execution.md#working-through-a-statement)
keeps `cmd/wat`, the existing journals and the operator's receipt paths.
It replaces the proposed hashed PDF copies and separate invoice journal
below. The accounting and reporting objectives still apply.

**Start with the report we need to explain.** A customer can ask why a cost
appears on a bill. The bookkeeper can ask which work, invoice and payment
support it. A reviewer can ask how the same cost reached a particular line
in the California Public Utilities Commission (CPUC) annual report. Answer
all three from the same books, with different access to the evidence.

There are three deliverables: improve the `cmd/wat` prototype, bring the
developing **real dataset** in the separate private `./wat/` repository
forward, and build a report people can read and explore. Completing the
software leaves the accounting work and publication review to do.

## What governs the books

[Standard Practice U-39-W, General Accounting Instructions 2.A-C, p. B13][usoa]
requires double-entry accrual accounting, monthly posting, a calendar-year
close and records that substantiate the entries. Local subdivisions must
preserve the formal accounts. The Commission's [Rolling Green audit, findings
5-7][audit] illustrates the practical questions: **when** did the utility
incur the expense, **which account** did it use, and **what supports it**?
Those questions belong in Wat's review screens as well as in the report.

Keep three distinct periods:

| Decision | Date and evidence | Result |
|---|---|---|
| What did we earn or incur? | Work performed, goods used or coverage provided in the accounting month | Revenue, expense, assets and obligations |
| What changed hands? | Bank booking date or documented owner payment | Cash movement or other settlement, matched to the obligation |
| What did we assess customers? | Inclusive service interval, applicable policy, connections and shares at the billing cutoff | Charges to the responsible services and a record of the calculation |

Use the effective posting date across **all** journals. A schedule stored
under its source year can contain entries for the preceding or following
year. A closed bank statement, a closed accounting month and an applied
customer assessment establish different facts. None substitutes for another.
Classifying a cost under U-39-W does not authorize recovery through rates.

## Capture the obligation and settle it once

Keep the file-first workflow: original documents, reviewed facts in readable
text, and ordinary hledger postings. The journals establish the financial
balances. Derive outstanding invoices and their age from postings and
applications; avoid a second editable paid/unpaid flag.

1. **Collect.** Extend the [statement inbox](../../../cmd/internal/wat/statement.go)
   pattern to vendor documents. Copy new originals by content hash from a
   read-only inbox. Keep the original, source name and extraction together,
   for example `sources/invoices/<hash>/{original.pdf,extracted.yaml}`.
   A rescan can have a new hash: also check vendor, invoice number, service
   dates and amounts for duplicates or revisions.
2. **Review.** Capture vendor, invoice and service dates, line descriptions,
   amounts, current charges, credits, balance forward and total due. Keep a
   page or paper-file reference. Prefer local text extraction. Optional AI
   proposes facts for difficult layouts or scans; show the evidence beside
   them. Validate totals in cents, surface failures and let the operator
   correct the draft. A confident payee reading is not evidence of a split.
3. **Recognize.** Preview a balanced entry with a stable invoice ID, service
   month and supporting reference. Charge applicable expense, prepaid or
   plant accounts and credit the vendor payable (usually 231). Exclude
   balances forward from new costs. Check for an existing accrual before
   posting. If already paid and expensed, link the evidence and review
   differences rather than adding an invoice on top.
4. **Settle.** On a statement row, offer **Invoice** (proposed F7) for the
   identified vendor. Show open charges, allocations and residuals. Propose
   a unique supported match; ask the operator to resolve competing matches,
   installments, credits or one check covering several invoices. Debit the
   payable and credit the bank once. Preserve the statement row and original
   amount. Reject duplicate applications and unexplained over-allocation.
   A bank row can arrive first: keep it pending or review a supported direct
   posting. Matching a later invoice must not repeat that expense.

Keep payee-specific prompts as a fallback for missing documentation.
Present **invoice**, **prior accrual**, **inferred** or **unresolved** as
the basis of each suggestion. An ambiguous match needs review. Never derive
vendor identity, service month or an allocation from a check number. A
single operator charge is valid; never invent chemicals to force a split.
Refreshing a suggestion changes no approved posting. Keep a visible failure
and retry path for unprocessed documents.

### How much entry work is necessary?

| Source | Proposed treatment |
|---|---|
| PG&E | Retain the electronic bill, usage export or other support. Import or review the service interval and amount without keying a receipt for every payment. Check for missing periods and overlapping bills. For a straddling bill, document the usage allocation or estimate and subsequent correction. Pump power belongs in 615; office lighting belongs in 681. |
| Operator and laboratories | Start with the treatment operator's digital invoices. Record regular operations in 650.2, review separately stated sampling/testing against 650.1, and keep extra visits distinct from regular service coverage. Record separately stated volume-related treatment chemicals in 618; examine fixed charges against 664. Retain bundled costs according to the contract-work instructions. |
| Contractors and professionals | Classify the work, not just the vendor. Distinguish repairs (650), separately priced materials, professional fees (682), and qualifying plant additions or replacements. Route uncertain capital items for review before billing. |
| Paper or incomplete history | Accept a scan, photograph or manual transcription with a physical locator. When documentation is missing, identify a reconstruction as an estimate with its basis, preparer, review date and resolution. Seek better support; unresolved evidence remains visible. |
| Insurance and plant taxes | Reuse the prepaid (174) and payable schedules. Verify coverage, pre-funding accruals, clearing entries and remaining balances. Keep taxes accrued (236) separate from insurance payable (231). |

These are proposed operating policies. Review classification exceptions
against [U-39-W, accounts 615-650][costs] and [682-684][professional] before
changing historical postings or the billable account selection.

### Files and control of writes

Keep `manual.journal`, `bank-*.journal`, `synthetic.journal`,
`statements.journal` and operator-maintained `capital.journal` in
`books/YYYY/`. Propose `invoices.journal` for approved vendor charges, by
recognition year. Introduce it only with corresponding updates to
[discovery and write permissions](../../../cmd/internal/wat/config.go),
the generated master, snapshot checks, backups and the private financial
query. Every posting must be included exactly once. `generated/books.journal`
remains disposable. An invoice link is evidence, never another ledger copy.

Preserve preview, explicit approval, stale-input checks and recovery copies.
Report partial saves and how to recover before retry. Continue on ordinary
files; if Wat runs under Watertown, `exec` owns multi-file commit and abort.
Changing the primary store requires a separate export, backup and restoration
decision.

## Close each month, then review the year

The proposed **accounting close** adds a dated review to the existing
[bank reconciliation and billing workflows](../../../cmd/wat/README.md).
Show each exception with the amount, source, reason and action. An unpaid
supported invoice is normal; a payment with no identified obligation needs
explanation.

- Reconcile the bank and outstanding items. Tie aged receivables and payables
  to 141 and 231 respectively. Retain closed-service balances, deposits,
  unapplied credits and owner-funded activity in their own roles.
- Check recurring service coverage, duplicates, pending invoices and unmatched
  payments. Record supported costs incurred but not yet billed. Link each
  estimate to its reversal or true-up so an actual bill replaces the estimate
  exactly once. Review prepaid, tax and insurance roll-forwards.
- Review revenue earned versus assessed and collected. Wat currently posts
  at assessment. Agree on a documented treatment of service earned across
  December 31 before implementing unbilled revenue and its reversal. Protect
  the actual assessments and individual customer histories from double billing.
- Review plant at original cost, acquisition adjustments, construction in
  progress, additions, retirements and contributed plant. Reconcile the plant
  register and accumulated depreciation (108) to the books. Obtain reviewed
  service dates, lives, rates and treatment of contributions before proposing
  depreciation (403); see [instructions 3-5][plant]. Keep the company purchase
  distinct from a schedule of depreciable assets.

Record the period, reviewed inputs, exceptions and sign-off. A subsequent
change marks affected closes and downstream reports stale. Reopen, explain
and recheck explicitly. Keep prior snapshots and issued statements. Require
all twelve months accounted for, year-end adjustments, prior-year continuity
and the [form reconciliations](annotated-report.md#the-report-contract)
before calling a year complete. Flag partial operating years and document
opening balances. A trial balance alone proves neither completeness nor
classification.

The **billing close** consumes recognized costs under the policy in effect
for that interval. Keep the current 14-share calculation, dated eligibility,
move-out rules and variance evidence reproducible. Report differences between
original bills and reconstructed amounts separately. Never issue a replacement
bill or change an outstanding balance merely because a report was rebuilt.

## Bring the private books forward

Treat `./wat/` as books in use. Budget reconstruction and review as a
separate workstream, including time to find paper invoices and investigate
differences. Keep the migration register and amounts private.

1. **Freeze a baseline.** With Wat stopped, inventory authoritative files,
   original QuickBooks exports, bank PDFs, other source systems, registry,
   configuration, charts, evidence, reconciliations, issued statements and
   prior filings. Record software and data revisions, file hashes, coverage
   gaps, monthly balances and existing billing results. Restore an independent
   backup to a separate private review copy before conversion.
2. **Reconstruct in order.** Establish the opening position, including
   acquisition and pre-existing obligations. Start with 2021, then carry
   reviewed closing balances into each following year. For each vendor and
   month mark what is supported, estimated, missing, already recognized,
   settled or disputed. Also pilot the digital invoice workflow on a later
   well-documented month; never infer earlier prices from later invoices.
3. **Propose changes in the copy.** Match original bank movements to existing
   expenses, payables and releases before creating anything. Retain IDs and
   references. Review reclassifications, timing differences and corrections
   separately. Preserve bank evidence and finished reconciliation locks; use
   explicit reopening when required. Treat a changed filing as a separate
   correction decision.
4. **Compare and accept.** For every period reconcile cash, unpaid invoices,
   customer balances by service, plant, income and report lines to baseline.
   Explain differences in cents, including billing reconstruction and rounding.
   Keep genuine debts and refunds distinct from reconstruction adjustments.
   Require operator review of the diff, documented unresolved items, a
   repeatable dry run with no duplicates and a demonstrated rollback. Only
   the operator authorizes adopting the reviewed books. Retain the baseline.

## Delivery and acceptance

| Step | Evidence to review before proceeding |
|---|---|
| 1. Define the report and take inventory | Pin the chosen year's official workbook and instructions. Map every schedule and identify missing private records. Review the [worked tour](annotated-report.md) using synthetic data before redesigning the site. |
| 2. Follow one invoice through Wat | A December charge paid in January, a bill carrying a prior balance and a partial payment reconcile to the penny regardless of import order. An uncertain split stays pending. |
| 3. Rehearse a monthly close | Demonstrate a power estimate and true-up, a prepaid release, a customer move and an unresolved invoice. Changing supporting data invalidates the close visibly. |
| 4. Reconstruct and close a year | The operator accepts the private comparison and restore exercise. Every applicable financial line reconciles to the books, other schedules have reviewed sources, and the next year's openings agree or have footnotes. |
| 5. Review the report and tour | A reviewer completes the official workbook and a customer follows a bill to the same approved totals. Independently approve the redacted publication before deploying anything. |

Decisions to settle with the operator and a utility accountant before the
first close: evidence thresholds and true-up policy, revenue across cutoffs,
plant valuation and depreciation, treatment of historical corrections and
the applicable ownership schedules. Record the authority for each decision
and the first period it governs.

[usoa]: https://www.cpuc.ca.gov/-/media/cpuc-website/divisions/water-division/reports/standard-practice/sp-u-39-w.pdf#page=14
[plant]: https://www.cpuc.ca.gov/-/media/cpuc-website/divisions/water-division/reports/standard-practice/sp-u-39-w.pdf#page=15
[costs]: https://www.cpuc.ca.gov/-/media/cpuc-website/divisions/water-division/reports/standard-practice/sp-u-39-w.pdf#page=45
[professional]: https://www.cpuc.ca.gov/-/media/cpuc-website/divisions/water-division/reports/standard-practice/sp-u-39-w.pdf#page=49
[audit]: https://www.cpuc.ca.gov/-/media/cpuc-website/divisions/utility-audits--risk--and-compliance-division/reports/water_and_sewer/2020/water_and_sewer_2020-04-10_rollinggreenswater_wa.pdf
