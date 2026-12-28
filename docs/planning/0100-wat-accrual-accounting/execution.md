# Executing Plan 0100 in Wat

Current direction, 2026-12-25 (UTC) · [Effort 0100](README.md) · [Accounting objectives](plan.md#what-governs-the-books) · [Worked report](annotated-report.md)

## Working through a statement

**Start with the bank row in front of you.** Keep the [statement queue](../../../cmd/wat/README.md#work-through-a-bank-statement),
the transaction form and the option to edit hledger text by hand. The
operator has already classified two years of transactions. Start with those
entries, including the owner-funded ones. QuickBooks remains a reference
for questions the journals and receipts cannot answer.

The [original Wat controls](../../../cmd/wat/README.md#accrual-and-receipt-checks)
attach documents with F7. The posting date determines the expense month;
the payment debits the payable account.
The [statement importer](../../../cmd/internal/wat/statement.go) uses the PDF
in place. The target workflow below also calls for a shortcut to draft a
missing obligation from a statement row. For now, use **Record a transaction**
or edit the manual journal, then return to the row.

1. Open a January statement. A $230 withdrawal identifies the treatment
   operator. Look for a recorded obligation before creating an expense.
2. If the December invoice is already recorded, check the payable balance.
   Otherwise find the invoice under `receipts/`, review the work and its
   dates, and draft the December accrual. If evidence is missing, leave
   the row pending, continue the statement and return later.
3. Preview the accrual in the ordinary transaction form. Save it to
   December's `manual.journal`, then return to the same January row.
   If interrupted, use journal search to find the saved invoice.
4. Review the payment against the obligation. Preserve the statement
   account, booking date, signed amount and row identity. Save once in
   the existing bank journal, then advance to the next pending row.
5. Run **Check books** or `wat check`. Resolve the exceptions in the
   journal or editor. January operator coverage remains a separate question:
   paying for December tells us nothing about January's work.

An invoice can arrive first. Record the same manual accrual and leave the
payable open until settlement. Either order should produce the same two
transactions and the same balances.

### What the operator sees in the journals

Illustrative names, paths, IDs and fingerprint below. Each file gets one
`receipt` line. The statement line includes the PDF fingerprint and the
one-based row in the saved extraction.

`books/2025/manual.journal`:

```journal
2025-12-31 Example Operator | December treatment
    ; id: treatment-2025-12
    ; receipt: "receipts/operator/December 2025.pdf"
    Expense:650.200:Operations:Operator   $200.00
    Expense:618.000:Chemical:Chlorine      $30.00
    Liability:231.001:Payable:Treatment  $-230.00
```

`books/2026/bank-checking.journal`:

```journal
2026-01-15 Example Operator | Payment for December
    ; id: payment-2026-01-15
    ; receipt: "receipts/bank/January 2026.pdf" 0123456789abcdef0123456789abcdef row=17
    Liability:231.001:Payable:Treatment   $230.00
    Bank:131.200:Checking                $-230.00
```

The invoice explains the cost. The statement proves the cash movement.
Both entries use the same payable. A check can clear several invoices;
several checks can reduce one balance. Compute outstanding cents from
postings through the requested date. A supplier's balance forward never
creates a second expense.

### Keep evidence where it was filed

- Resolve paths relative to the directory containing `wat.yaml`. Thus
  `receipts/operator/December 2025.pdf` means the same thing in every
  [annual journal](../../../cmd/wat/README.md#yearly-journals), from any
  working directory. Preserve spaces and case. The operator chooses the
  folder structure. Wat reads the originals in place.
- Use **F7 Receipts** for recursive search from the transaction form. Distinguish
  selecting a statement for extraction from choosing a receipt as evidence.
  A folder containing both must never send every PDF to the bank parser.
  Show the selected path before save. Manual entries and TUI entries use
  the same syntax and checks.
- Quote paths containing spaces. Preserve every link on form and text
  round trips. Keep optional notes in `memo`, separate from `approval`
  for service actions requiring authorization.
  Reject absolute paths, escapes from `receipts/`, symlinks and unsupported
  journal delimiters with an actionable message. Never silently shorten a
  filename or rewrite a tag.
- Use a content fingerprint to verify a reviewed file, independent of its
  name. A hand-entered path can be checked for readability immediately;
  detecting a subsequent change requires a recorded baseline. The picker
  records the first 16 bytes of SHA-256 after the path. The operator approves relinking.
- Preserve the bank PDF fingerprint and row number on the same line.
  Keep verified rows and suggestions in one adjacent file, for example
  `casparwater-2021-11.pdf-extract.json`. Keep the accounting checkpoint
  in `reconciliations/`. Reopening a linked statement
  verifies the named original before reusing extracted rows. A missing or
  changed original must never trigger silent re-extraction or reassignment.
  Require `receipts/` links. There is no fallback to a copied PDF. Preserve
  the private baseline and respect finished reconciliation locks.

### What `check` should report

The [CLI report](../../../cmd/internal/wat/payee.go) and
[Check books](../../../cmd/internal/wat/check_ui.go) always run the
[same audit](../../../cmd/internal/wat/accrual.go). Report all accrual
exceptions together, with journal locations and actionable reasons. For example:

```text
books/2026/bank-checking.journal:42  2026-01-15  Example Operator  $230.00
  Direct charge to Expense:650.200:Operations:Operator.
  Find the obligation or record the service-period accrual, then clear 231.
```

Check the economic event, not just the account prefix. Routing vendor
bills through a payable is a local control. A bank withdrawal with a
direct expense debit fails even when split across accounts.
The [CPUC accrual principle](plan.md#what-governs-the-books) concerns when
the expense was incurred. It does not make every withdrawal a liability
payment.

| Event | Check |
|---|---|
| Contractor invoice | Require support for current charges. Keep separately priced treatment chemicals distinct from labor. |
| Recurring costs | Configure `monthly_expenses` for operator, tax, insurance and electricity. Require at least one debit per account or parent per completed month, using effective posting dates. |
| Vendor payment | Check receipts and the end-of-day balance of each account selected by `accrual_checks.payables`. Report payments exceeding the accrued balance. |
| Open payable | An unpaid supported credit is valid and carries forward across year boundaries. |
| Power | Check coverage per electric service. Distinguish actual bills, reviewed estimates and unresolved periods. Reuse the [historical PG&E approach](#pge-when-older-bills-are-unavailable) when older bills cannot be recovered. |
| Insurance and plant taxes | Select prepaid debits requiring receipts with `accrual_checks.prepayments`. Reuse [recognition schedules](../../../cmd/wat/README.md#spread-a-saved-prepaid-posting-over-calendar-months). Funding a prepaid asset (174) or settling accrued taxes (236) is distinct from monthly expense. |
| Transfers, plant and owner funding | Preserve genuine bank transfers, asset purchases and documented owner contributions or reimbursable amounts. Review the funding side separately from the service date. |
| Customer money | Keep assessments, receipts against 141, deposits and unapplied credits distinct. A receipt does not earn the revenue again. |

**Audit first.** A failed check reports exceptions and leaves journals,
receipts, locks and issued assessments alone. Older exceptions must not
prevent opening Wat or correcting an unrelated entry. Keep syntax errors
and existing reconciliation protections in force. Save verifies receipt
links on the selected transaction. The full accrual audit is mandatory
in both check interfaces.

### Delivery and acceptance

1. **Audit the current books.** Start with readable receipt paths and
   direct bank-to-expense exceptions. Include both the failing and the
   valid split cases. Keep the existing chart, payee and evidence checks.
2. **Use receipts in place.** Select an existing statement and a contractor
   invoice from different subdirectories. Save, reopen and follow both links.
   Exercise names with spaces, a changed file, a missing file and a reviewed
   rename. Verify no new copy of either original was created.
3. **Recognize and settle once.** Extend the existing operator accrual
   helper to the statement row. Rehearse the two arrival orders above,
   partial payments, one check covering two invoices and interrupted saves.
   Use the [synthetic year's balances](../../../cmd/wat2/testdata/year/expected.journal)
   as independent checks: $4,180 of 2025 operating expenses, $230 owed
   December 31 and zero outstanding after January 15. The payment adds
   no January expense.
4. **Review history in place.** Follow the [private baseline and restore
   procedure](plan.md#bring-the-private-books-forward). On the review copy,
   start with 2021 and work forward by exception. Keep IDs, bank rows,
   funding decisions and prior assessments. For an already expensed
   payment, reclassify the counterposting under review or make a linked
   correction; never append an accrual on top of the same expense.
   Respect [finished reconciliations](../../../cmd/wat/README.md#reconcile-and-finish-a-statement)
   and reopen explicitly where required. Explain every difference before
   the operator adopts any changes.
5. **Close and report.** Continue the [monthly and annual review](plan.md#close-each-month-then-review-the-year)
   and [Class D crosswalk](annotated-report.md#the-report-contract). Keep
   accounting close, statement reconciliation and customer billing separate.
   Only approved aggregates and public explanations reach the site.

## Earlier proposal: Wat v2

The 2026-12-23 proposal below records the experiment. The statement workflow
above replaces its separate workspace, PDF copies and reconstruction step.
Its worked examples and account-specific evidence questions remain useful.

<details>
<summary>Executing Plan 0100 with Wat v2 (historical proposal)</summary>

Proposal, 2026-12-23 (UTC) · [Effort 0100](README.md) · [Accounting objectives](plan.md#what-governs-the-books) · [Worked report](annotated-report.md)

## Working through a month

**Accept the mail, then open the month.** The inbox is where documents
arrive. The month is where the operator works. The operator can start with
whatever is available and come back to the same unresolved items.

1. **Accept new items.** Scan once for statements, invoices, receipts and
   other evidence, including documents spanning different months. Show new,
   duplicate, unreadable and unclassified items. Accepting a document saves
   its source and starts review; it makes no financial posting. Keep uncertain
   dates and document types visible for assignment.
2. **Open a month.** Gather charges for work performed in that month, bank
   activity booked in it, open obligations carried in, and expected recurring
   charges. Show links to related items in other months. Start with exceptions,
   not a requirement to finish one document type before opening another.
3. **Follow a withdrawal.** Look for outstanding invoices or an existing
   accrual for the identified vendor. Where an invoice is expected but
   missing, choose **Find invoice**. Keep the bank row pending and put the
   vendor, date, amount and bank-row reference on a persistent follow-up
   list. Record a note or paper locator, move on, and resume after another
   inbox pass. Use the [account's evidence rule](#evidence-by-account) to
   decide whether to look for an invoice, review coverage or match a transfer.
4. **Resolve and return.** When a document arrives, show the candidate
   withdrawal beside its current charges and outstanding balance. Confirm
   the service period and classification, then review the application.
   Resolve the follow-up from the confirmed link, not from a filename or
   equal amount. Preserve the operator's place in the month.
5. **Review the month.** Surface both directions: paid items missing support
   and incurred costs still unpaid or not yet invoiced. Also check expected
   activity absent from both sources. A supported open payable carries
   forward. An unexplained withdrawal or unreviewed coverage gap blocks
   completion. Keep working on other months while evidence is outstanding.

Illustrative January worklist, before the December invoice has been found:

```text
January 2026                                      Open
Jan 15   Example Operator   $230.00 withdrawal     Find invoice
         Pump power         service dates missing Review coverage
         Operator service   January unverified     Check coverage
```

The $230 withdrawal might pay for December. Resolving it must leave the
January service question open. A late invoice for a reviewed month triggers
an explicit review of that month, its estimates and affected reports.

### Evidence by account

Configure what to look for by local account and, where needed, by service
or meter. The payee helps locate records. The work or use determines the
account. An invoice with several kinds of charges can satisfy several rules.

| Activity | What the monthly review asks |
|---|---|
| Contract work (650) | Which invoice or paper record supports the work, amount and service period? Check regular operator coverage separately from extras and one-off repairs. |
| Pump power (615) | Which dates of electricity use are covered for each active service? Show gaps and overlaps even if there is one payment every month. Review office electricity separately under 681. |
| Insurance (684) and plant property tax (408.1) | Does the policy or tax bill support the schedule, and has the applicable expense been recognized once this month? Reuse that evidence across months. |
| Transfers between bank accounts (131) | Do both sides of the transfer agree? Match the movements without creating an expense or an invoice task. |

#### PG&E when older bills are unavailable

Give the operator a timeline of payments and service coverage for each
electric account. A January bank debit establishes the amount paid and
when it cleared. It may cover December usage, part of January or a prior
balance. Keep the payment and the coverage question separate.

- **Reconstruct earlier periods.** Look for billing history, usage exports,
  paper records or other supporting material. Show bank-only periods together
  so the operator can document a shared estimation method and its date range
  once, then review monthly amounts and exceptions. Preserve the supporting
  references, assumptions, reviewer and date. Leave unsupported periods open
  for review rather than inventing a bill or treating a missing month as zero.
- **Collect bills going forward.** Drop each available PG&E PDF or export
  in the inbox. Extract the electric service, usage interval, current charges,
  credits and balance forward. Review the allocation across month ends,
  especially December 31. Match payments separately. A missing expected
  bill prompts follow-up without requiring manual entry of every receipt.
- **When better evidence arrives**, compare it with the estimate for the
  same service and dates. Show the difference and any affected closes or
  assessments. Approve a linked correction once; retain the original payment.

The worklist should distinguish **documented**, **reviewed estimate** and
**unresolved** coverage. A reviewed estimate stays labeled as such. Agree
on acceptable support for closing and reporting before adopting the books.

## First useful result

**Show me what we owe at December 31, why we owe it, and where the cost
will appear in the Class D report.** Answer from one invoice in a fresh
workspace. The bank statement, an applied customer bill and a complete
year of records can all be absent.

In v1 the [statement editor](../../../cmd/internal/wat/statement.go)
starts with a bank amount and proposes counterpostings. The
[cost export](../../../cmd/internal/wat/billing_costs.go) starts with
closed billing periods. In v2, either document can start the investigation.
The work determines the expense period, the bank records settlement, and
the billing policy determines customer charges.

## Historical reconstruction: keep the earlier entries

The first QuickBooks reconstruction supplied information that is now in
the journals. Start 2021 with those journals. The unit of intake is a
file, the unit of review is an exception, and the unit of reconciliation
is the original transaction. Keep its source file, line, ID when present,
annotations, account choices, amounts and funding side.

Use the [historical journal workflow](../../../cmd/wat2/README.md#start-2021-from-the-earlier-journals)
to stage the files outside the live invoice books. Show unsupported costs
and timing questions in their months. Attach a receipt or paper locator
directly to an existing payment. A bank statement establishes the movement;
use service evidence to establish the cost period.

For example, retain the January treatment payment, accrue the December
expense against 231 and reverse the accrual on the payment date. Compare
the result with the baseline: December expense and payables rise by the
same amount, January expense falls, and the original bank or owner payment
appears exactly once. An earlier journal that already recorded the payable
needs no second accrual. Explain any other accounting correction separately.

## New activity: one reviewed vendor invoice

The [operator walkthrough](../../../cmd/wat2/README.md) uses a separate Go
command and package, `cmd/wat2` and `cmd/internal/wat2`. The CLI opens
Wat's transaction editor for invoice review. Keep `cmd/wat` usable with
its original books. Acceptance preserves the evidence; review confirms
the facts; only `invoice post --apply` writes the financial entry.

### Build in this order

| Work | Operator-visible result | Acceptance condition |
|---|---|---|
| 1. Workspace and chart | Initialize a new book with its own format identifier, CPUC chart, local accounts and vendors. | Refuse a v1 or nonempty destination. An empty book opens and checks without bank, customer, model or Pond configuration. |
| 2. Inbox and month | Accept one text PDF locally or transcribe one paper bill with a source locator. Open its service month. Keep other document types queued until supported. | A repeat scan finds the same item. Another scan of the same bill under a different hash prompts duplicate review. Missing or unreadable evidence has a visible reason and retry action. |
| 3. Review and preview | Confirm vendor, service dates, current charges, credits, prior balance and invoice total. Show each proposed classification and the resulting payable. | A single labor charge is valid. An unexplained difference, duplicate or uncertain classification blocks posting. Previous balances contribute no new expense. |
| 4. Record and reopen | Write one balanced hledger transaction to the recognition year's `invoices.journal`. Rebuild the queue and open items from files. | An unchanged retry returns the recorded entry. Changed source facts, an ID collision or stale inputs stop the write. Reopening reproduces the same cents and evidence links. |
| 5. Explain and reconcile | Show the open vendor item as of a date, its source and its contribution to the relevant report lines. | The item list reconciles to 231, the journal passes strict hledger checks, and the December example below works without a billing cutoff. |

For this slice, support positive current charges for one vendor and one
service month in USD. Start with the treatment operator's invoice layout
and one paper equivalent. Store general invoice facts, not a vendor's fee
schedule. An unsupported credit note, multi-period charge or uncertain
capital purchase stays in review with its source intact.

### What persists

```text
<new private workspace>/
  wat.yaml                         workspace identity and accounting settings
  chart.yaml                       reviewed CPUC and local posting accounts
  vendors.yaml                     declared vendor names
  inbox/                           incoming documents, read without modification
  sources/<document-hash>/         original PDF, read locally for source text
  review/INV-0001.draft            proposed or confirmed invoice in journal syntax
  review/INV-0001.posted           same confirmed record after posting
  books/2025/invoices.journal      posted obligations
  generated/books.journal          reproducible declarations and includes
```

Separate **document identity** (content hash), **invoice identity** (stable
ID) and **financial event** (journal transaction ID). A paper locator can
stand in for a digital original. Compare vendor, invoice reference, dates
and amounts before accepting a rescan or revision. A vendor may omit an
invoice number. Never infer that equal monthly amounts are one invoice.

The reviewed record retains the invoice date, service interval, due date
when known, source page or paper reference, line items, account paths,
recognition date and operator decisions. Record unknown facts explicitly.
Validate current charges separately from the supplier's total due. For
example, $195 brought forward plus $240 of new charges explains $435 due;
only $240 can create a new obligation. Show any unmatched $195 as an
opening-item investigation. Keep the invoice pending if the reconciliation
is unexplained.

Use exact cents. Review saves facts without moving money. Posting references
the invoice ID and the reviewed evidence revision. Derive posted, open,
part-paid and settled states from journal entries and applications as of
the requested date. Detect edits to posted evidence and require a reviewed
correction. A missing source or a failed read must never look like an empty
queue or a zero balance.

Keep recognition to one authoritative journal write after the review record
is durable. Validate the proposed books, check for concurrent changes, and
use a recoverable replacement. Regenerate disposable files from authoritative
inputs. A retry after interruption must discover any successful posting
before it can append another.

### Acceptance example: December before January

Use the [illustrative $230 invoice](annotated-report.md#where-did-the-230-go)
as a public fixture. Assume zero opening balances for these items. The
operator approves December work and separately priced, volume-related
treatment chemicals:

```journal
2025-12-31 Example Operator | December treatment
    ; id: invoice-INV-0001
    ; invoice: INV-0001
    Expense:650.200:Operations:Operator   $200.00
        ; service-month: 2025-12
    Expense:618.000:Chemical:Chlorine      $30.00
    Liability:231.001:Payable:Treatment  $-230.00
```

| Question | Expected result |
|---|---|
| What did December cost? | $200 under 650.2 plus $30 under 618. The expense is $230; cash movement is $0. |
| What remains unpaid? | One $230 item. The signed ledger balance is -$230; report $230 owed on Schedule A line 17.2. |
| Where does the expense appear? | In the 2025 form, B-2 line 11 increases $200 and line 5 increases $30. Line 32 and B line 5 each reflect the same $230 increase. |
| What can the operator inspect? | From either subtotal or the payable, follow the posting to INV-0001 and the reviewed source lines. |

These are **contributions** to report cells, not the complete example year's
totals. The first demonstration ends here. Keep banking, customer billing,
full workbook generation, AI services and the website out of its prerequisites.

## What follows the invoice

Advance on demonstrated accounting results rather than on feature count.
These are dependencies for the rest of 0100, not parallel implementations.

1. **Settle an open item.** First record a reviewed settlement against the
   invoice ID, then let imported statement rows supply the same operation.
   On January 15 debit 231 and credit 131 for $230. January expense stays
   zero and a December 31 query still shows $230 owed. Preserve one bank
   movement across partial payments and one payment covering multiple
   invoices. Reject over-allocation, duplicates and ambiguous matches.
   Repeat the example in reverse: accept the January statement first, flag
   the missing invoice, quit, accept the December invoice and resume January.
   Require identical balances and exactly one expense and one payment in
   both arrival orders. An existing expense or accrual gets linked or
   corrected before a later invoice can post.
2. **Make the inbox useful at scale.** Add vendor layouts, scans, corrections
   and multi-period allocations. Prefer local parsing; optional AI proposes
   uncertain facts for review. Use confirmed vendor identity and open items
   before payee-specific prompts. Check numbers identify evidence, not
   accounts. Preserve an explicit manual path when an invoice is unavailable.
3. **Close a month.** Reconcile cash and outstanding items. Demonstrate the
   [PG&E case](#pge-when-older-bills-are-unavailable): a January payment
   alone leaves December coverage unresolved. Review an estimate, then
   supply a bill spanning year-end. Repeating the import must leave one
   payment and one corrected expense allocation. Also review owner payments,
   prepaid releases and accruals. Changed inputs invalidate the affected review visibly.
4. **Rebuild customer and annual accounting.** Keep service responsibility,
   receivables, credits and deposits separate. Reproduce 0100's cross-year
   bill from effective expense dates and the applicable billing policy.
   Resolve unbilled revenue, plant, depreciation and opening balances with
   the operator and accountant before approving a calendar year. Preserve
   original assessments and explain reconstruction differences separately.
5. **Deliver the report and tour.** Complete the [year-specific crosswalk](annotated-report.md#the-report-contract)
   and reconcile every applicable line to financial or operational evidence.
   Demonstrate the $4,180 annual expense and $180 example share from the
   full synthetic dataset. Check private Watertown SQL results independently
   against hledger. Give Sitegen only approved aggregates and public text.
   Require separate approvals for the private books, filing and publication.

## Using the real records

Treat the v1 archive as an assumption for planning. Before using real data,
the operator verifies an independent backup and restore, retains the matching
v1 code and records which original sources survived. Keep v2 outside the
archive and public repository. Stage historical transactions at their
original dates, separately from the opening position.

First rehearse on a well-documented invoice in a disposable private workspace.
For the actual reconstruction, agree on the first accounting date and support
for opening assets, liabilities and capital. Empty files do not imply zero
economic balances. Work forward through the monthly exceptions. Reconcile
the candidate against the original journals by period and service, tracing
each difference to a reviewed change. Keep estimates, missing documentation
and differences in a private review register. Resolve exceptions explicitly
before adoption. The archive stays independently readable throughout.

The Go CLI and plain files are the initial operating environment. Reuse v1
code selectively for well-understood tasks such as strict hledger validation
and currency handling. Keep accounting decisions independent of the CLI
and filesystem paths. A later Watertown `exec` integration can supply
transactional multi-file saves without changing invoice identity or ledger
semantics.

</details>
