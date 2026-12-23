# Wat design: renaming a ledger account without losing history

**Status: billing, recognition, bank reconciliation and final-service billing run on the converted review copy.** This document concerns hledger posting
accounts such as `Expense:682.000:Legal:Business`, not the name of a person in
the account registry.

## Decision

**If Wat needs to remember a posting account, store its full path as searchable
text.** An operator should be able to stop Wat, change that text in the private
books, and review an ordinary Git diff. The journals themselves should read
consistently across the whole history, including when opened without Wat.
No rename command, alias registry, opaque account ID, or database is required.

**Convert the existing books once; keep one evidence format.** The amount of
existing evidence is small enough to review in a private Git diff. After the
cutover, Wat reads and writes only the readable format. The pre-conversion Git
revision and its matching Wat version preserve the old history.

A **rename** replaces one full path with one previously unused path for the
same ledger account. Its CPUC classification, billing eligibility, ownership,
and economic meaning stay the same. Renumbering a local account within the
same formal CPUC account can qualify. Moving only some payments, merging two
existing accounts, switching an expense from outside to inside the bill, or
transferring debt to another service is **not** a rename. Those are separate
accounting decisions. The CPUC number alone is not a unique ledger identity:
multiple services can have distinct receivables under `141`.

## What depends on an account name today

| Record | Current behavior | Proposed treatment |
|---|---|---|
| `wat.yaml`, hledger postings, service ledger paths in `registry.yaml`, billing policies, approved QuickBooks mappings | The local account is already text. | Edit the exact path wherever it is an operative reference. Keep the mapping's original QuickBooks label. Regenerate `generated/books.journal`; don't edit it. |
| Billing cutoff | `billing-close` names the period, `billing-count` counts its assessments, and `billing-expenses` hashes every expense posting in the interval, even outside the bill. | Keep the period, assessment IDs and count. Replace the hash check with readable expense rows on the cutoff marker. |
| Tax and insurance schedules | `recognition-source` and the posting number locate the payment; `recognition-digest` also fingerprints its full transaction. `recognitionFor` matches specific paths in Go. | Keep the source ID, posting number, schedule IDs and duplicate guards. Place a financial checksum on the actual payment. Declare the asset, expense and applicable liability in workspace configuration; keep the calendar and rounding rules in code. |
| Finished bank reconciliation | The checkpoint records row links and balances, but fingerprints entire reconciled and outstanding transactions, including their nonbank postings. | Keep the bank evidence and Finish/reopen rules. Store readable expected transactions for both sets, so changing one side of a split is still detectable. |
| Service final-billing confirmation | The registry stores the set of related transaction IDs and their digests. An issued statement is a separate historical document. | Keep the exact transaction set and readable expected transactions in the confirmation. Never edit or reissue an already issued statement for a rename. |
| Statement AI suggestions and check-image splits | Cached inputs and suggestions can contain the old path. Using a cached suggestion for a now-undeclared account can prevent opening the row. | Leave historical inputs alone. Warn about an obsolete suggestion and open the row for manual classification or explicit refresh. If one account in a proposed split is stale, do **not** apply a partial split. Never change a saved posting from a suggestion. |

Transaction IDs, a statement PDF's content hash, `bank-row` (PDF hash and row
number), and `bank-description` (the original bank text) do not identify the
expense account. **Leave them alone.** Hashes are still useful for original
source bytes and for short-lived preview/apply tokens: a rename during a
preview should require a fresh preview. An old policy checksum in a posted
worksheet describes the policy reviewed then, not an account reference to fix.

## Evidence that survives a manual rename

**Billing example.** Today the expense fingerprint is calculated from sorted
triples of effective posting date, exact account path and signed USD cents.
Keep precisely that information, rather than only its SHA-256. The following
is an illustrative new-format excerpt, not syntax to put in today's books:

```journal
    ; billing-evidence-version: 2
    ; billing-expense-0001: 2024-05-03  Expense:682.000:Legal:Business  40.00
    ; billing-expense-0002: 2024-05-03  Expense:682.000:Legal:Business  40.00
```

Those are **two** $40 postings, not one $80 total. Compare the rows without
regard to ordering but with their multiplicities, using exact signed cents
and the posting date if it overrides the transaction date. Don't introduce a
requirement that old expenses have transaction IDs. A valid empty interval
has an explicit evidence version and zero rows. Keep the evidence on the
posting-free marker so applying the cutoff and its assessments remains one
journal save.

After a consistent rename, the account path changes in the postings and in
those evidence rows; the dates, amounts and coverage still match. If just
one side changes, report the period and the missing/unexpected rows, even
when the totals are identical. A changed expense warrants reconciliation,
**not** another bill. Missing assessments, duplicate markers and overlapping
cutoffs remain errors.

**Transaction-level evidence.** Use the existing transaction ID to locate
the entry and compare its expected facts, not just its balance. For example,
a deposit with two receivable credits must retain each address's account and
amount, not merely the deposit total. Define one versioned representation for
reconciliation and service confirmation: dates, payee/description,
status, reference and source tags, and the ordered postings with account,
signed amounts, and any supported posting metadata. Preserve the distinctions
protected by today's transaction comparison (including splits, posting dates,
comments, assertions and commodity information); exclude incidental source
file positions. If a feature cannot be represented faithfully, refuse to
convert that record rather than drop it. Do not hash an hledger JSON object
that still embeds the account name in another field.

Keep local accounting evidence distinct from bank evidence. In particular,
today's `sources/statements/<hash>/reconciliation.json` is **Wat's** checkpoint,
not the bank's statement. For new-format checkpoints, keep the editable
accounting record outside the statement-source directory, keyed by the same
PDF hash. A routine nonbank rename should not require editing anything in
`sources/statements/`. Keep original PDFs, extracted bank rows, and issued
documents unchanged, even if historical text uses the old spelling.

## Operator workflow and its limits

1. Stop Wat and checkpoint the private workspace in Git. Confirm the proposed
   path doesn't already represent another account. Do the one-time evidence
   conversion below before the first rename, not as part of each rename.
2. Edit the declaration and the corresponding journal postings, policy or
   registry references, and readable evidence. Match complete account paths:
   a similarly named sibling is not the same account. Review descendants
   explicitly if renaming an account subtree. Don't replace text in original
   documents, payee names, or free-form memos just because it matches.
3. Reopen Wat to regenerate declarations. `wat check` should identify broken
   references or evidence by record and field. Review the Git diff against
   the checkpoint: substituting the old path back for the new one should
   leave the same postings, balances, billing coverage, and statement links.

Wat can catch inconsistent edits; it cannot infer from a single final
snapshot whether someone deliberately changed **both** a posting and its
expected amount. Git history and operator review are the safeguards for that
case. Account renaming is not a way to bypass the correction or reconciliation
workflow.

## One-time cutover

For a **read-only billing baseline preview**:

```sh
go run ./cmd/wat-cutover-billing --config wat/wat.yaml
```

The helper reads the prepared workspace, verifies coverage, assessment counts
and the existing expense fingerprints, then prints the proposed evidence
comments. It prints no partial report if a cutoff fails. It does not check or
convert recognition or service evidence, apply a billing close, or write files.
Do not paste its output into the books: the live, unconverted workspace still
uses its original format. The numbered tags above round-trip in
hledger; output order is effective date, full account path, then signed amount.

### Build and review a separate candidate

With Wat stopped and the private workspace committed, run from the outer repo:

```sh
go run ./cmd/wat-cutover-billing --config wat/wat.yaml --candidate ./wat-cutover-review
git -C ./wat-cutover-review diff --stat
git -C ./wat-cutover-review diff
go run ./cmd/wat-cutover-billing --config wat/wat.yaml --verify-copy ./wat-cutover-review
```

If the copy already exists, **start with the second command**. Creation requires
a new directory outside the source, refuses dirty, untracked or ignored source
files and symlinks, and clones the committed files locally without hard links
or a push remote. A failed build is not an approved candidate; don't reuse a
partially created directory. `--verify-copy` does not write. It compares the
entire copy against the expected conversion of the same source commit.

Review the cutoff's readable rows, the recognition annotations, and the rules
in `wat.yaml`. The converter adds `recognition-lock-N` comments to source
payments rather than creating a second journal of payment copies. See the
[manual migration](README.md#migrate-existing-recognition-schedules) for
workspaces already using `recognition-sources.journal`. The
helper checks the old source digests, each scheduled entry, and the parsed
transactions before and after. Original statements must not appear in the
diff. Workspaces with finished bank reconciliations or final billing
confirmations are not supported by this converter yet; it stops rather than
skipping them.

### Run Wat on the review copy

From the outer repo, run `go run ./cmd/wat --config wat-cutover-review/wat.yaml`
to open the TUI on the **copy**. For a plain report without opening the editor:

```sh
go run ./cmd/wat --config wat-cutover-review/wat.yaml uncollected --as-of 2022-03-31
```

`evidence_version: 2` selects readable evidence throughout billing and
recognition. Billing review compares the saved rows to the posted expenses,
reports missing and unexpected rows with amounts and counts, and retains
the cutoff. New closes use the readable format. F5 uses `recognition_rules`
in this config. When applying a new schedule, Wat records a checksum on
the payment. A payee or memo correction does not affect this checksum,
but changing an account path does. Do not rename a locked account by text
replacement. If interrupted between files, follow the
[spread recovery instructions](README.md#recognition-markers) before retrying.
`wat check` reports mismatches. Re-run the separate `--verify-copy` check if
you want to confirm that you have not changed the copy since conversion.

**Finish reconciliation** writes `reconciliations/<statement-hash>.json` in
the converted workspace, not beside the original PDF. It records the statement
facts and readable transaction snapshots. A cleared row stays locked; an
outstanding item records what was outstanding at Finish and remains unlocked.
Reopening an earlier period restores outstanding selections and reopens
dependent periods for that bank, even when startup is blocked by a mismatch.

**Confirm final billing** saves the exact set of related IDs and transaction
snapshots in `registry.yaml`, including for a service with zero charges. Confirming
does not settle a debt. A later receipt or adjustment makes the confirmation
stale until it is reviewed again. An issued statement is never rewritten.

**The live books are not upgraded by using the copy.** Trial writes there
will not appear in `wat/`. The old runtime path is retained for the unconverted
workspace during this trial only.

### Adoption requirements

1. **Verify the baseline before editing.** Stop Wat, checkpoint the private
   books and note the matching Wat revision. Work on a copy. Inventory all
   cutoffs, recognition schedules, finished reconciliations and service
   confirmations. Check each cutoff's expense fingerprint and assessment
   count, each schedule's source digest and entries, and any checkpoint or
   confirmation against its original transaction set. Use the old Wat version
   or a one-time conversion helper, not a compatibility reader in the new
   application. Verify everything against the same unchanged snapshot: some
   digests include other entries' annotations. If evidence is missing, stale
   or unrecognized, identify the record and stop. Do not invent evidence for
   a month that was never fingerprinted.
2. **Convert evidence, not money.** On that copy, replace cutoff fingerprints
   with expense rows, replace schedule digests with payment markers,
   and declare the recognition accounts in configuration. Convert any existing
   checkpoints or confirmations; do not create them where none existed.
   Preserve transaction IDs, dates, amounts, coverage, reconciliation locks
   and settlement status. Do not regenerate assessments, payments or releases.
3. **Review and adopt the complete conversion.** Open the converted copy with
   the new Wat version. Compare postings, balances, the next unbilled day and
   schedule entries with the baseline. Review the private Git diff and commit
   the conversion separately from any rename. Resume bookkeeping only with
   the new Wat version and the complete converted books. If any step fails,
   the original workspace and matching old Wat version are still usable.

Normal Wat operation must reject old, mixed or unknown accounting evidence
with a message identifying the record. It must not skip that record, accept
it as an empty billing history, or convert it on startup. No legacy reader
or writer ships for ongoing bookkeeping.

**Deferred:** renaming a `Bank:` account. Imported statements are bound to a
configured bank account, its journal filename is derived from its path, and
the reconciliation statement digest includes that account. Supporting this
requires a separate design for rebinding an existing statement without
rewriting what was imported.

## Review criteria

- A rename covering a billed expense produces a readable path-only diff.
  No new charges, receipts or markers appear; the next unbilled day is unchanged.
- Losing one of two identical expense rows, changing one cent, dropping an
  address from a deposit, or changing a protected posting on only one side
  is still detected. A diagnostic identifies the affected record.
- The new Wat version rejects an unconverted or partially converted workspace
  without writing to it. A failed cutover leaves the live books untouched.
  Returning to the pre-conversion Git checkpoint and matching Wat version
  restores the original books.

The shared transaction snapshot stores dates, description, status, tags,
comments, and ordered postings with exact decimal quantities and commodities.
Optional hledger accounting annotations are kept as JSON text; source file
locations are not part of the comparison. Finish validates and publishes
the entire checkpoint before removing the working selections.

Current implementation references: [expense selection and fingerprint](../internal/wat/billing_close.go),
[cutoff validation](../internal/wat/billing_period.go), [recognition rules and source checks](../internal/wat/recognition.go),
[reconciliation checkpoints](../internal/wat/reconciliation.go), and
[service confirmation and issuance](../internal/wat/registry_lifecycle.go).
