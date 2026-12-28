# Wat v2: historical journals and contractor invoices

**Prototype.** [Plan 0100](../../docs/planning/0100-wat-accrual-accounting/execution.md#working-through-a-statement)
continues in the [original Wat](../wat/README.md) and its existing books.
Use this experiment with sample data. Its separate workspace and copied
PDFs describe the prototype, not a migration procedure.

## Open your own workspace

Use a **fresh private directory**, separate from the [v1 books](../wat/README.md)
and the public repository. [Plan 0100](../../docs/planning/0100-wat-accrual-accounting/README.md)
starts historical reconstruction from the earlier hledger journals. A
separate workflow records new vendor invoices. Rehearse with copies and
keep an independent backup of the original records.

Build from the repository root with Go. Put `hledger` on `PATH` for
confirmation, posting, reports and checks. PDF text extraction uses
Poppler's `pdftotext` locally.

```sh
go install ./cmd/wat2
BOOKS="$HOME/wat-rehearsal"
wat2 --workspace "$BOOKS" init --operator "Example Operator"
wat2 --workspace "$BOOKS"
```

For existing Wat v2 books, run only the last command with `BOOKS` set to
the workspace directory. Use **i** for inbox, **m** to browse months,
**n** for paper invoices and **F1** for help. Select entries by name using
the arrow keys and **Enter**. In a history review, use **F3** to choose
a supporting PDF from the inbox or enter the paper locator. Each save
persists in this workspace. Confirming a new invoice saves the review;
posting has a separate confirmation.

`init` accepts a new or empty directory. `chart.yaml` selects local accounts
under 650.2 (operations), 650.1 (testing), 618 (volume-related chemicals)
and 231 (payable). `vendors.yaml` lists exact payee names for completion
and native hledger declarations. Set these up before recording invoices.

## Automated rehearsals

From the repository root, with `hledger` and Poppler's `pdftotext` on `PATH`:

```sh
go test -mod=readonly -count=1 -run '^TestRehearsal$' -v ./cmd/wat2
```

The [harness](rehearsal_test.go) uses the normal CLI, a simulated keyboard
and a fresh temporary workspace for each [scenario](rehearsal_cases_test.go).
Verbose output shows commands, editor screens and reports. To replay one
case, use `-run '^TestRehearsal$/^year$'` with the case name in place of `year`.

| Scenario | What happens |
|---|---|
| `terminal` | Open a persistent workspace, accept a journal and verify a review survives reopening. |
| `paper` | Import [three entries](testdata/first-month.journal), move an owner-paid cost into December and leave a power bill unresolved. At 120×32, save an incomplete paper invoice, reopen it, split the expense and post it once. |
| `year` | Import [2025 operations](testdata/year/operations.journal) and the [January payment](testdata/year/january.journal) in both orders. Resolve an April power bill and review December treatment. Both reconstructions must match. hledger checks the [dated balances](testdata/year/expected.journal) independently. |
| `pdf` | At 80×24, accept a January PDF before December's bill. Recognize a duplicate, read the archived source after removing the inbox copies, discard a one-cent error and verify that $470 due includes only $240 of new charges. This case skips locally if `pdftotext` is unavailable. |

To walk through the year by hand, copy **only** `operations.journal` and
`january.journal` from `cmd/wat2/testdata/year/` into a fresh workspace's
`inbox/`. Accept both, then open `month 2025-04` and `month 2026-01`.
Use `--paper "Power binder p4" --service-month 2025-04` for the first
question and `--paper "Treatment binder p12" --service-month 2025-12`
for the second. The historical reconstruction should show $4,180 in 2025
expenses and $230 owed at year-end. `expected.journal` contains verification
assertions for hledger, not input transactions.

## Start 2021 from the earlier journals

Copy the earlier **transaction files** into `$BOOKS/inbox/`. Use distinct
names such as `2021-manual.journal` and `2021-capital.journal`. Select
non-overlapping files. Leave generated masters, declarations, backups and
QuickBooks exports in the archive. The reader accepts standalone `.journal`
and `.ledger` files with full dates and regular USD postings.

```sh
wat2 --workspace "$BOOKS" inbox
# Substitute a journal's DOC-ID from the list.
wat2 --workspace "$BOOKS" inbox accept DOC-ID
wat2 --workspace "$BOOKS" inbox accept DOC-ID --apply
wat2 --workspace "$BOOKS" month 2021-01
wat2 --workspace "$BOOKS" month 2021-01 --all
```

Acceptance preserves the original bytes in `sources/` and indexes the
journal in `history.yaml`. One acceptance carries forward the entire file.
The default month view focuses on missing evidence, service timing and
adjustments. `--all` includes unchanged entries. An `H-...` key identifies
the source document and original transaction line. Reaccepting identical
bytes is harmless. Repeated transaction IDs and exact cross-file copies
block staging; review possible overlapping revisions before importing.

### Review only the differences

Inspect a payment with `history review H-ID`. For a January payment covering
December treatment, use the supporting PDF's ID from `inbox` directly, or
use `--paper "December binder p12"` instead. A historical receipt needs no
new invoice. Evidence and the service month can be saved separately.

```sh
wat2 --workspace "$BOOKS" history review H-ID
wat2 --workspace "$BOOKS" history review H-ID --pdf DOC-ID --service-month 2020-12
wat2 --workspace "$BOOKS" history review H-ID --pdf DOC-ID --service-month 2020-12 --apply
wat2 --workspace "$BOOKS" check
wat2 --workspace "$BOOKS" history journal > "$BOOKS/reconstruction.journal"
```

Use a separate output path outside `inbox/` and `books/`. The reconstruction
is a **candidate journal**, separate from `generated/books.journal` and
`payables`. Review it directly with hledger. It includes unresolved original
transactions as written. `check` validates the candidate separately; it
does not certify that all supporting documents have been found.

The original payment remains intact. For an earlier service month, Wat adds
the expense and a 231 credit at month end, then reverses those two postings
on the payment date. The net payment clears 231, with one expense and one
bank or owner-funded movement. Same-month confirmation only adds evidence
and timing metadata. Adjustments currently cover the configured treatment
expenses paid directly from 131 or 218. Review prepayments, mixed funding,
existing accruals and other account-specific schedules separately.

## Start a new invoice from a PDF or paper

Copy a treatment invoice into `$BOOKS/inbox/`. Leave other documents queued.
Use the document ID from `inbox` in place of the example below.

```sh
wat2 --workspace "$BOOKS" inbox
wat2 --workspace "$BOOKS" inbox accept DOC-0123456789abcdef
wat2 --workspace "$BOOKS" inbox accept DOC-0123456789abcdef --apply
wat2 --workspace "$BOOKS" month 2025-12
wat2 --workspace "$BOOKS" invoice review INV-0001
```

Accepting saves the original PDF by content hash and starts a draft.
Renaming a file or accepting the same bytes again returns the existing
invoice. The inbox copy stays in place. Use `accept DOC-ID --manual --apply`
for an image-only PDF. The month includes drafts awaiting a service month.

For a **paper invoice** or a rehearsal, start in the same editor with a
locator instead:

```sh
wat2 --workspace "$BOOKS" invoice paper "December binder p12"
```

## Review and record

Use **F3** for source text or the paper locator, **Tab** to move, and
**Enter** in an account field to browse or accept a completion. Type part of
an account name or number. The balance updates as you edit. **F1** lists
shortcuts; **Esc** returns to the form or cancels.

For the [December example](../../docs/planning/0100-wat-accrual-accounting/annotated-report.md#where-did-the-230-go),
enter `2025-12-31` as the recognition date, `Example Operator` as payee,
`December treatment` as description and `2025-12` as service month. Enter
invoice number in Reference, issue date and due date when known. With
`0.00` brought forward and `0.00` credits, enter `230.00` total due.
Use **Add posting** for the extra debit. Posting order is immaterial.

| Account | USD |
|---|---:|
| `Expense:650.200:Operations:Operator` | `200.00` |
| `Expense:618.000:Chemical:Chlorine` | `30.00` |
| `Liability:231.001:Payable:Treatment` | `-230.00` |

**F2** shows the proposed entry. Compare it to the source, then **F2**
confirms and saves the review. When blocked, F2 saves a pending draft for
later. Keep credits, multi-month charges and uncertain classifications
pending. A positive balance forward must match earlier open charges for
that vendor; only new charges create expense and payable.

```sh
wat2 --workspace "$BOOKS" invoice post INV-0001
wat2 --workspace "$BOOKS" invoice post INV-0001 --apply
wat2 --workspace "$BOOKS" payables --as-of 2025-12-31
wat2 --workspace "$BOOKS" check
```

Only `post --apply` records the entry. The expected December result is
$230 owed (Schedule A line 17.2) and a signed 231 balance of -$230.
The expense contributes $200 to B-2 line 11 and $30 to line 5. These are
contributions to the 2025 form, not a complete annual report.

## Reopen and recover

The reviewed text in `review/INV-0001.draft` becomes `INV-0001.posted`
after the entry is written to `books/2025/invoices.journal`. Preserve
both records and `sources/` together. `check` verifies the links, amounts
and strict hledger payee checks, and rebuilds `generated/books.journal`.
Changes to a confirmed entry or PDF require investigation.

If a write is interrupted, check for an active writer before removing a
stale `.wat2-lock`. Reopen the workspace and repeat `invoice post INV-ID
--apply` to finish filing an already recorded entry. Replacements retain
hidden `.wat2-save-*.backup` copies alongside the affected files.
