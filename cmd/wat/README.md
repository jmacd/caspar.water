# Water Accounting Terminal

`wat` is a local terminal workbench for ordinary hledger journals. It supports
transaction entry, journal review, strict validation, bank-statement
reconciliation checkpoints, reports, and billing at operator-selected cutoffs. It does
not issue recurring invoices or lock a fiscal year.
The application uses ordinary local files and has no database, server, or
browser. Account and service-account workflows do not require a Watertown Pond.
Keep the private filesystem workspace authoritative.

## Start a direct-file workspace

Run from the application checkout with Go and hledger 1.52 available on `PATH`.
Use an existing, operator-reviewed `wat.yaml` and workspace-relative chart
definitions. For the private top-level `wat/` workspace:

```sh
go run ./cmd/wat --config wat/wat.yaml check
go run ./cmd/wat --config wat/wat.yaml report journal
go run ./cmd/wat --config wat/wat.yaml
```

Use `--config /absolute/path/to/wat.yaml` for a workspace elsewhere. Startup
regenerates account/include declarations from the existing yearly journals;
it does not reconstruct missing history. Before opening a
restored workspace, verify that all authoritative files were restored.
Edit configuration or reference charts only while Wat is stopped.

Saved journal and registry steps take effect immediately in those ordinary
files; exiting the TUI is not an additional commit or rollback boundary. There
is no startup import/export cycle or copy-back step. The former
`cmd/wat/run.sh` Pond prototype is not shipped in this checkout and is not the
operational path. Watertown-backed execution remains a separate integration.

Wat opens with a 1.5-second animation of a faucet filling a glass. Press
any key to skip to the main menu. Direct commands skip the animation.

In the terminal, the bottom bar shows the main keys for the current screen.
**F1** shows the full shortcuts and journal path; **Esc** returns to the
same field or selection without applying anything. Highlighted keys are
shortcuts, not actions that have already run.

### Laptop shortcuts

To use Wat without the function row, add this top-level setting to `wat.yaml`
and restart Wat:

```yaml
shortcuts: laptop
```

The footer, buttons and help show one Control key per action, the same on
every screen. Function keys still work. Omit `shortcuts` or set it to
`function` for the default layout used in the rest of this guide.

| Action | Key |
|---|---|
| Help | Ctrl-G |
| Save, confirm or continue | Ctrl-O |
| Receipts | Ctrl-R |
| Choose service or switch receipt filter | Ctrl-F |
| Ledger editor or posting details | Ctrl-J |
| Amortize a saved posting | Ctrl-T in journal history or a revision |
| Split a deposit by payer | Ctrl-T on a deposit |

For example, in **Check books**, press **Ctrl-R** to attach a receipt, type
part of its name, **Enter** to select it and **Ctrl-O** to review. Press
**Ctrl-O** again to save the receipt changes. **Esc** goes back.

### Statement inbox

Point Wat at a bank-only folder under `receipts/` in the private workspace.
Using the bank journal's stem for the folder makes it easy to match the two:

```sh
go run ./cmd/wat --config wat/wat.yaml --statement-inbox wat/receipts/bank-sbmc-0000
```

```text
books/2021/bank-sbmc-0000.journal
receipts/bank-sbmc-0000/casparwater-2021-11.pdf
receipts/bank-sbmc-0000/casparwater-2021-11.pdf-extract.json
```

The folder name is your choice. The PDF's account identifier determines the
bank account. Scanning the inbox is read-only. PDFs without an extraction
appear as **READY**. Identical PDFs appear once. Wat rejects symlinked and
nonregular PDFs. Choose **Bank statements** and select a **READY** statement.
Wat passes that PDF to `bankstatementparser`. Only after the rows validate
does Wat write **one JSON file beside the PDF**, appending `-extract.json`
to the full filename. A failed extraction leaves the PDF pending. A later
failure reading check images leaves the verified rows intact.

Account setup, manual journal entry and reports do not need model
credentials or a statement parser. New PDF extraction uses the configured
`statement.python` and the dependencies in `requirements-statement.txt`, plus
the configured model service. `WAT_STATEMENT_PYTHON` explicitly overrides the
configured Python executable. For Azure, supply a short-lived `AZURE_AD_TOKEN`
through the environment using the operator's credential setup; never put tokens
in workspace files or Git. If Azure returns **401 Unauthorized** while reading
statement text or check images, Wat retries just that step once with the same
token. A successful retry continues normally. If both attempts return 401,
quit Wat and relaunch with a fresh token. If the
Azure CLI is supplying it and a fresh launch still fails, sign in to the
tenant that owns the resource before relaunching. `--azure-cli` and `--inbox` were wrapper options,
not Wat CLI flags.

Keep `wat/wat.yaml`, journals, source documents, and review artifacts out of this
public repository; use independent private version control and backups.
The workspace's `wat/reference/cpuc-u39w.yaml` is the CPUC U-39-W master account
chart selected by the workspace-relative `chart_defs` list. The structured YAML
is reference data, not an hledger journal. Do not add vendors, banks, owners, or
other instance names to the master chart. No opening balances, purchase price,
or financial activity are fabricated.

```yaml
version: 3
name: Caspar Water
chart_defs: [reference/cpuc-u39w.yaml]
ledger_accounts:
  - Asset:151.000:Admin-Supplies
  - Expense:615.000:Electricity
  - Equity:218.000:Owner-Equity
bank_accounts:
  - Bank:131.200:SBMC:0000
```

**Upgrading:** With Wat stopped, rename only the top-level `accounts:` key
in `wat.yaml` to `ledger_accounts:`. Keep the list unchanged. Do not rename
`accounts:` in `registry.yaml` or the CPUC reference chart. No journal edits
or rebilling are needed.

The workspace layout and reference chart paths are configured in `wat.yaml`:

- `reference/cpuc-u39w.yaml` is the manually maintained CPUC reference chart.
- additional reference YAML files may be added to `chart_defs`; account numbers
  must remain unique across the merged definitions.
- `generated/books.journal` is the only generated ledger file. It declares
  accounts from `wat.yaml` and service roles from `registry.yaml`, declares
  customer names and the names and aliases in `payees.yaml`, and includes
  the transaction journals via relative paths under `../books/`.
- With `payee_registry: false`, Wat includes the manually maintained
  `books/payees.journal` instead of generating vendor declarations from YAML.
  Keep that file and any declaration journals it includes.
- Wat discovers [yearly journals](#yearly-journals) under `books/YYYY/`.
  No journal paths or wildcard patterns belong in `wat.yaml`.
- `wat check` runs hledger's native `payees` check, so every transaction payee
  must be declared with a `payee` directive. Descriptions use native hledger
  syntax: a pipe and memo are optional, and without a pipe the entire
  description is the payee. Existing entries do not need to be rewritten as
  `PAYEE | MEMO`. `Journal` and `Deposit` are built-in transaction labels.
  New drafts match these whole labels regardless of case, so a bank row
  labeled `DEPOSIT` starts with payee `Deposit` without changing the bank
  evidence. Wat declares both labels in the generated master for hledger's strict check.
  Do not add them to `payees.yaml`. Wat still requires `Deposit` to have a
  `Bank:` posting and no `Expense:` posting.
- Each bank account has a derived journal name, such as `bank-sbmc-0000.journal`.
- `receipts/` holds the original statements, vendor invoices and other evidence.
- Each extracted statement has a neighboring `*.pdf-extract.json` file.
- `reconciliations/` holds the review selections and finished checkpoints.
- `registry.yaml`, when enabled, holds account/connection/service metadata.
- `payees.yaml`, when enabled, holds canonical counterparty names and explicit aliases.
- `account-statements/` holds immutable issued closing statements.

### Accrual and receipt checks

`wat check` and **Check books (4)** always audit accruals and receipts after
the ledger, payee and account checks. They report exceptions with journal
locations and fail until you correct them. You can open Wat and work on one
entry at a time. Saving checks the selected entry's file links; it does not
certify the entire accounting history. Neither check rewrites transactions.

```sh
go run ./cmd/wat --config wat/wat.yaml check
```

In **Check books (4)**, select an exception with the arrow keys. **Enter**
opens the transaction for revision. **F7** goes straight to its receipts.
Choose a file, press **F2** to review the updated entry and **F2** again to
save. Acknowledge the save to return to the refreshed checks at the same
position. **D** shows the full finding; **R** reruns the checks.

Handwritten entries without an ID, or with status flags or posting comments,
open for receipt changes only. Wat preserves their original text outside
the changed receipt lines. Finished reconciliations and generated entries
remain locked. A missing monthly charge has no existing entry to open.

Use **F7 Receipts** on a transaction. Type part of a filename or directory,
move with the arrow keys and press **Enter** to toggle a file. Select
several if necessary. Bank
statements are left out: Wat skips each PDF with an `-extract.json` file and
each pending PDF in `--statement-inbox`. A statement already linked to the
transaction stays listed. **F3** switches between all files and unused files
plus this entry's attachments. **F2** returns the links to the form; **F2**
on the form saves. **Esc** cancels the picker. Search the journal with
**/** and a filename to find linked transactions.

Put transaction annotations **above the postings**. For an ordinary
invoice and payment, these are the only ones you need to know:

| Annotation | Meaning |
|---|---|
| `id: NAME` | Stable identity for editing and linking. Wat supplies one when you save. A hand-written entry can omit it until you need to revise or amortize it in Wat. |
| `memo: TEXT` | Optional detail such as a check number. Use the description after `\|` for the main explanation. |
| `receipt: PATH [FINGERPRINT [row=N]]` | One supporting file. Repeat for other files. Each path appears once in the entry. |

Paths start with `receipts/` relative to `wat.yaml`. Wat quotes paths
containing spaces. Quotes are optional when writing by hand; use them
to distinguish the filename from trailing fields. Avoid commas, semicolons,
pipes, backslashes, symlinks and `..`. A path alone checks readability.
F7 records the first 16 bytes of SHA-256. When present, the fingerprint
must be exactly 32 lowercase hex characters.
To replace an ordinary receipt, detach it and select the reviewed file again.

The statement editor adds the same short fingerprint and a one-based row
number. Wat checks the full SHA-256 in the adjacent JSON file and looks
up the original description in the verified
extraction. The hash below is illustrative; let Wat supply it from the PDF.

```journal
2025-12-31 Example Operator | December treatment
    ; id: treatment-2025-12
    ; receipt: "receipts/operator/December 2025.pdf"
    ; receipt: "receipts/operator/Chemicals December.pdf"
    Expense:650.200:Operations:Operator   $200.00
    Expense:618.000:Chemical:Chlorine      $30.00
    Liability:231.001:Payable:Treatment  $-230.00

2026-01-15 Example Operator | Payment
    ; id: payment-2026-01-15
    ; memo: Check 1234
    ; receipt: "receipts/bank/January 2026.pdf" 0123456789abcdef0123456789abcdef row=17
    Liability:231.001:Payable:Treatment   $230.00
    Bank:131.200:Checking                $-230.00
```

- A bank withdrawal with an expense debit fails, even within a split.
  Record the expense when incurred and settle the liability when paid.
  Transfers, purchases of assets and funding a prepayment have their
  own counteraccounts.
- Attach support for expenses, selected prepaid asset debits and selected payables.
  If one settlement document covers several entries, link it to each one.
  An `id` identifies an entry; it does not document the charge. Wat verifies
  generated [amortizations](#amortization-markers) against the source
  posting instead of repeating its receipts every month.
- Wat checks each selected payable's balance at the end of each effective
  posting day. Partial payments and one check covering several invoices
  are fine. The unpaid balance carries forward across years. A payment
  that exceeds the accrued balance fails. Use distinct payable accounts
  to track suppliers separately.

In `wat.yaml`, select **accounts or parents** from your declared accounts.
For example:

```yaml
accrual_checks:
  prepayments: [Asset:174.001]
  payables: [Liability:231.001, Liability:231.002]

monthly_expenses:
  - Expense:650.200:Operations:Operator
  - Expense:408.101:Tax:Property:Plant
  - Expense:684.000:Insurance:General
  - Expense:615.000
```

`prepayments` selects assets whose debits need a receipt. `payables`
selects liabilities for receipt and balance checks. A parent includes its
descendants, with a separate balance for each posting account. Omitted lists
select no accounts. These lists are independent of `recognition_rules` and
`billing_checks`. Expense receipts and the direct bank expense rule always apply.

Each `monthly_expenses` account needs **at least one positive expense posting** per
completed month in the books. A child account counts toward its parent.
The date is the transaction date unless a posting has its own hledger
`date:`. The January payment above covers no January expense. `check`
skips the current and future months; billing checks use the requested
interval. An omitted `monthly_expenses` list adds no monthly requirements.

For service accounts, `approval: TEXT` records the required authorization
for a final assessment, adjustment or application. The service commands
take `--approval`. Wat writes [assessments and cutoffs](#assessment-and-cutoff-annotations)
and [amortization entries](#amortization-markers) with their own compact
identities.

**Starting fresh:** Wat ignores the previous `sources/statements/` cache.
Keep a backup until you have checked the PDFs, prior postings and any
finished reconciliations or issued statements. If starting over without
bank postings, point `--statement-inbox` at the PDFs to list them.
If retaining posted rows, preserve the original extraction and row order
instead of extracting again. Wat does not migrate private records.

### Moving to one generated master

Run `wat check` once after upgrading. Point direct hledger commands at
`generated/books.journal`. Read-only commands expect a prepared workspace
and do not create the file. The master contains private names; keep it private
even though Wat can rebuild it.

Wat does not delete files from `books/`. After verifying the new master,
you can archive the old `books.journal`, `accounts.journal` and
`account-payees.journal` **if they carry Wat's generated header**. The same
applies to `payees.journal` only with `payee_registry: true` and a generated
header. Do not remove manual declarations or transaction journals.
Keep `recognition-sources.journal` until you have [migrated its payment
markers](#migrate-existing-recognition-schedules). Wat can read the old
evidence header without the former `books/accounts.journal` file.

### Yearly journals

Wat reads these files from four-digit year directories. Each file is
optional. Wat creates a writable file and its directory on the first save,
never on preview. It never creates or writes `capital.journal`.

| File under `books/YYYY/` | Which year? |
| --- | --- |
| `capital.journal` | Year of the company purchase or other hand-entered capital activity |
| `manual.journal` | Transaction date for ordinary entries |
| `statements.journal` | Cutoff date for the entire billing batch, or move-out date for a binding final assessment |
| `synthetic.journal` | Source entry date for the entire insurance or property-tax schedule, even if coverage crosses New Year |
| `bank-*.journal` | Each row's booking date, using the existing filename for that configured bank |

A bank statement spanning December and January still has one reconciliation.
Wat includes all years in `generated/books.journal`. Capital entries count
in balances and financial reports but are read-only in Wat. No depreciation
is calculated or posted automatically.

**Switching by hand:** Stop Wat, back up the workspace and note balances.
Remove `manual_journal` and the entire `historical_journals` list from
`wat.yaml`. Move `books/capitalized.journal` to `books/YYYY/capital.journal`
using the purchase year.
Move transactions rather than copying them. Keep each entry intact, including
its ID, dates, comments and statement receipt. Keep each cutoff marker and its
expense evidence with the assessments. Do not split a recognition schedule
or move `recognition-sources.journal`, statement sources or reconciliation
checkpoints. Wat reports unrecognized yearly journal names and nonempty
transaction journals left in the old flat layout. Run `wat check` to rebuild the
master and compare balances. No rebilling or regeneration of schedules is needed.

The master carries a do-not-edit header and is refreshed when Wat opens the
workspace. Its account declarations include `commodity $` and declare
the `Bank` hierarchy as hledger Asset type. All workspace files and
directories must be nonsymlink paths. Unknown configuration keys and additional
YAML documents are errors.

### Canonical payee names and aliases

Quit the TUI and run `wat check` to keep the complete undeclared payee list
in your terminal while you edit. Redirect stdout to a file in your private
workspace to save the list. The check still exits nonzero until the errors are
resolved. `wat check --details` lists every occurrence and includes the
original hledger diagnostic on stderr.

In **4 — Check books**, undeclared payees appear once per spelling, with
the number of uses and the first journal location. **Enter** lists every
date and location for the selected name. **D** shows the original hledger
error. **Esc** returns without changing declarations or transactions.

Import the existing manual payee declarations once, then enable their YAML
source in the configuration:

```sh
wat payee init
```

```yaml
payee_registry: true
```

Initialization refuses to overwrite an existing `payees.yaml` or migration
backup. It imports declaration-only files (including their declaration includes),
preserves the original `books/payees.journal` as
`books/payees.journal.pre-registry`, and does not enable the flag or edit
transaction journals. Included source files remain untouched. Back up the whole
workspace before switching sources; subsequent edits belong in `payees.yaml`,
not the generated journal.

```yaml
version: 1
payees:
  - name: Electric company
    aliases:
      - POWER ONLINE
      - POWER CO
```

Use `wat payee list`, `wat payee add "Electric company"`, and
`wat payee alias "Electric company" "POWER ONLINE"`, or edit the YAML while Wat
is stopped. To merge two imported names, keep one canonical record and move
the other name and its aliases into that record's `aliases` list. Ambiguous
names or aliases are errors, never silently merged.

Aliases match whole names after case and whitespace normalization, not
substrings or fuzzy guesses. Check numbers cannot be aliases. Explicit registry
names take precedence over AI payee guesses; exact QuickBooks register evidence
retains its existing precedence. New drafts use canonical names without changing
bank amounts, source rows, or reconciliation evidence. Existing entries are
never rewritten merely by opening or searching them; editing an existing
transaction starts with its recorded payee.

Recognition markers protect financial details, not payee spelling or memo
text. A corrected payee must still be declared. Finish the
[marker migration](#migrate-existing-recognition-schedules) before correcting
that text: the migration report verifies the original payment against the
saved copy. Finished bank reconciliations remain locked independently.

Wat generates native declarations for both canonical names and aliases, so old
journal descriptions remain valid. Keep old names as aliases when renaming a
canonical payee. Customer names come from `registry.yaml`; do not duplicate
them in the payee registry. Aliases
cannot redirect an account name to a different canonical name.

The journal browser and `wat history --search "POWER ONLINE"` show canonical
labels and match any registered alias. The unfiltered bank running balances
remain intact when searching. `wat report journal` and direct hledger reports
remain raw audit views of the original journal descriptions.

An account must use `Category:xxx.yyy:LocalName[:MoreNames...]`. `xxx` is the
three-digit CPUC family and `yyy` combines one formal branch digit with a
two-digit local number. For a CPUC leaf such as `615`, local codes `615.000`
through `615.099` map to that leaf. When the chart defines formal branches such
as `131.1` and `131.2`, local codes must use the matching ranges `131.100`-
`131.199` or `131.200`-`131.299`; the `.0yy` range is not allowed for that
family. An unused branch digit from `.4xx` through `.9xx` is a local extension
of the CPUC parent when that family has formal subaccounts. Exact formal
branches always win: if `265.4` is formal, `265.4yy` maps to it, while an unused
`265.5yy` maps to parent `265`. Undefined `.1xx`-`.3xx` branches remain errors,
and a CPUC leaf without formal subaccounts continues to use only `.0yy`. The
resolved CPUC category must agree with the posting category.
Every definition path must be relative to the workspace, and CPUC numbers must
be unique across all files. `Bank` accounts must resolve to an Asset account.
Their final component is the unique statement identifier suffix: an extracted
identifier ending in `0000` binds to the configured account with that suffix.
A missing or ambiguous match is an error; Wat never guesses a journal. The
bound account is stored in the private extraction cache.

Views and reports cover all accounting dates by default. Report-period selection
belongs in the report workflow rather than persistent workspace configuration.
A statement may cross a calendar-year boundary.

The first time you open a statement, Wat uses the configured statement model to
suggest accounts for unmatched rows with an identified payer or payee in one request, before transaction
review begins. The request includes those bank rows, their suggested payees,
declared payees, configured nonbank accounts, and accepted same-bank,
same-direction journal description/account examples. This recognizes vendor
aliases and descriptions that include the payment amount without changing the
original bank evidence. Listing statements does not make these requests, and
workspaces without a configured statement model remain manual.

Neither `Deposit` nor `Journal` identifies a payer. Wat does not learn
accounts from these labels or use generic deposits as examples.
Without an independent match, choose the counteraccount yourself; for customer
payments, open the row and press **F6** to split the deposit by payer.

Validated suggestions and abstentions are saved in `account_suggestions`
in the statement's `-extract.json` file, together with the evidence used for inference.
Reopening the statement reuses this snapshot, and entering or advancing through
transactions never calls the model. Existing exact-match defaults and check
image splits take precedence over cached account suggestions. For a check
whose resolved payee has a `transaction_prompts` rule, Wat skips generic
account learning entirely. If the rule supplies no allocation and there is
no exact mapped register account, the row shows **Review allocation**.
Choose the account or split from the supporting record; a prior expense and
a later payment against a payable are not interchangeable.

Use **Re-run AI suggestions** (`a`) on an unfinished statement to read its check
images again, then refresh account suggestions. This retries previously
unrecognized payees and empty suggestions without re-extracting transactions
or modifying saved entries. Bare numeric withdrawal descriptions such as
`1013`, as well as labeled checks, are candidates for image inspection; the
image must establish the payee. Differences in a caption's formatting or date
do not prevent inspection.

Statement references are retained in the entry's Memo field. When the
extraction has no separate reference, recognizable check numbers are taken
from the bank description (bare numbers, labeled checks, or check captions).
Revising an older statement entry with a blank Memo also offers that
default; an existing saved memo is preserved. Changes are written only
when you Save.

Check numbers never establish vendor identity or an account assignment, even
when they are equal or sequential. Rows and historical payees containing only
check references are excluded from account learning; an identified payee from
a check image can still support a suggestion. Older account-suggestion caches
are regenerated when the statement opens under this rule.

An AI account suggestion must cite a single-account journal example and use an
exact configured account. If another payment to that payee used different
accounts and omitted the proposed one, Wat shows **Choose account** for that
row and keeps the other valid suggestions. A split that includes the proposed
account does not contradict the single-account example. **F1** in the editor
shows the explanation. Only Save records an entry. Model failures are displayed
explicitly and allow manual entry. Esc cancels an in-progress request and opens
the statement for manual review.

## Accounts and services (direct files)

Account workflows do not require a Pond. Their authoritative metadata lives in
one private `registry.yaml`, alongside `wat.yaml`. It contains versioned YAML
lists named `accounts`, `connections`, and `services` (registry version 2); monetary balances
remain exclusively in the hledger journals.

Initialize the file, then separately enable it in your workspace configuration:

```sh
go run ./cmd/wat --config wat/wat.yaml account init
```

```yaml
account_registry: true
```

Initialization refuses to overwrite a registry and does not change configuration
or journals. Once enabled, a missing, malformed, or symlinked registry is an
error, not an empty account list. Keep the registry in the private books'
version-control and backup boundary, never the public application repository.

Run `account init` only once. If `registry.yaml` already exists and
`account_registry: true` is enabled, open the existing account menu instead:

```sh
go run ./cmd/wat account --config wat/wat.yaml
```

- `wat.yaml` uses `ledger_accounts` for posting accounts and defines utility-wide billing policy.
- `registry.yaml` uses `accounts` for responsible parties, `connections` for
  physical service points and `services` for dated responsibility. Each service
  names its own receivable and any liability accounts.

An **account** in the registry identifies the responsible party. Its name and billing address are
maintained in `registry.yaml`; Wat generates native hledger payee declarations
in `generated/books.journal`. Names are
generated for all retained accounts, not just those with open service.
A **connection** is the physical service point. A **service** links the two
for an explicit date range. IDs are stable (`A-0001`, `C-0001`, `S-0001`);
changing a mailing address does not rename ledger accounts. One account may
have several connections. Responsibility periods on one connection cannot
overlap; `service_through` is inclusive. Historical records remain in the
registry. Closing ends responsibility, not the associated debt or refund
obligation. The next occupant always receives a new service.

#### Who still owes money?

From the repository root, run `go run ./cmd/wat --config wat/wat.yaml uncollected`.
This read-only report prints one amount per account holder and a grand total.
It includes unpaid charges on closed services. Payments reduce the balance
when posted to that service's receivable; unapplied credits and deposits do not.
The default is today. Add `--as-of 2022-03-31` for balances on billing day.

#### Audit one customer

From **Reports → balance-sheet**, press **h** for **Customer history**.
Type part of the name, select the customer and press **Enter**. The table
opens on the latest posting. **Enter** shows the original journal entry,
including the other postings in a shared deposit. **Esc** returns to the
same row. This view is read-only and intended for internal review.

`account history` accepts a full name, a unique part of a name, or an account
ID. It ignores case and extra spaces. A full name wins over partial matches.
If several customers match, Wat lists their names and IDs instead of guessing.

```sh
go run ./cmd/wat --config wat/wat.yaml account history "Community Center"
go run ./cmd/wat --config wat/wat.yaml account history A-0001 --from 2023-01-01 --as-of 2023-06-30
```

Like the balance sheet, history includes all posted dates by default. Date
limits are inclusive. Earlier activity forms the opening balance. Each row
is one posting to the customer's own accounts, including former services.
Balances run separately for receivables, unapplied credits and deposits.
The source file and line identify the original entry, even when its payee
is simply `Deposit`.

#### Browse current links and balances

From the repository root, open either side of the read-only directory:

```sh
go run ./cmd/wat --config wat/wat.yaml connection browse
go run ./cmd/wat --config wat/wat.yaml account browse A-0002
go run ./cmd/wat --config wat/wat.yaml connection browse C-0005 --as-of 2022-03-31 --plain
```

By connection, see the responsible account and service; by account, see the
current connections, their separate balances, and totals by role. **Enter**
opens a record or follows the selected link to the other side. **a** and **c**
switch lists; **Esc** returns to the list and **q** exits the directory. In
the Accounts / services menu, **1** and **2** open the same views. `--plain`
or redirected stdout prints the listing without the TUI.

The default is today; `--as-of` uses that day inclusively for both service
responsibility and posted ledger balances. Vacant connections and accounts
with no active service are shown explicitly. Receivables, credits and deposits
are signed USD, not netted together. Zero does **not** establish payment.
Only active services contribute to these totals. Use `account show`,
`connection show` or `service statement` for historical services, including
debt retained by a former occupant.

#### Updating an existing registry by hand

Stop Wat and back up your private workspace. There is no migration command,
and `account init` is for new workspaces only. Change `customer_registry: true`
to `account_registry: true` in `wat.yaml` (keep its configuration version).
In **`registry.yaml` only**, set `version: 2` and update records by type:

| Old field or ID | New field or ID |
|---|---|
| `customers` list; record `id: C-0001` | `accounts` list; `id: A-0001` |
| `connections` list; record `id: CN-0001` | `connections` list; `id: C-0001` |
| `service_accounts` list; record `id: SA-0001` | `services` list; `id: S-0001` |
| Within a service: `customer: C-0001`, `connection: CN-0001` | `account: A-0001`, `connection: C-0001` |

Keep the numeric suffixes, classes, dates and links to the **same records**.
Do not globally replace `C-`: its meaning changed. **Leave `receivable_account`,
`credit_account` and `deposit_account` values byte-for-byte unchanged**, even
when a path contains `Customers:SA-0001`. The registry keys identify records;
the ledger account paths carry the balances. Do not rename those paths in
`wat.yaml` or rewrite postings, billing markers, confirmation evidence or
issued statements. Update ID arguments in scripts, including
`--to S-0001=…` and any `revenue_by_connection` keys in legacy
billing policies. The old registry schema, CLI names and selectors are not aliases.

Reopen with `wat account list`, `wat connection list` and `wat service list`
to verify the links and refresh the generated master. `wat accounts` (plural)
still lists *ledger posting accounts*. Run `wat check` and compare
`wat service statement S-0001 --as-of YYYY-MM-DD` to the pre-edit balance
at the same date. The master declares account names directly instead of
including `books/customers.journal`; do not rename a transaction
journal. Previously issued statements remain in their original directories.

#### Connection billing classes

**`wat.yaml`** defines the shared revenue accounts. Put `billing_classes`
at the top level, alongside `billing`, not inside it. There is no need to
repeat these accounts in `ledger_accounts`.

```yaml
account_registry: true
billing_classes:
  normal: Income:460.100:Water-Service
  commercial: Income:460.200:Commercial
```

**`registry.yaml`** selects one `billing_class` on each connection:

```yaml
connections:
  - id: C-0001
    name: Example shop
    service_address: {lines: [Market Street]}
    billing_class: commercial
    billing_start: "2022-03-15"
```

**Upgrading an existing class map:** Stop Wat and move the entire
`billing_classes` block unchanged from `registry.yaml` to `wat.yaml`.
Do not leave a copy in the registry. Leave `billing_class`, `billing_start`,
`billing_shares`, services and ledger paths in place. No journal edits or
rebilling are needed. Restart Wat and run `wat check`.

`billing_start` is the first day this **connection** is eligible for billing.
A March 15 start qualifies for a full share at a March 31 cutoff, but not at a
March 14 cutoff. Leave the field absent or blank for a connection not yet
enrolled. This is distinct from the workspace's `billing.bill_from` (when
costs enter the pool) and the service's `service_from` (who is responsible).
Wat does not infer billing dates from occupancy or payments. Set the date
in **Accounts / services → connection → Edit connection**, or with
`wat connection edit C-0001 --billing-start 2022-03-15`. Registry edits do
not change charges already posted.

To change the number of shares after notice, stop Wat and add `billing_shares`
to the **existing connection** in `registry.yaml`, alongside `billing_start`:

```yaml
    billing_shares:
      "2023-03-31": 2
```

Each key is the first inclusive **Through** date for that total number of
shares, not an increment. The example gives one share through the September
2022 close and two for the March 2023 close and later bills. To return to one
share, add a later date with value `1`. Use whole numbers from 1 to 14 and
dates on or after `billing_start`. This does not create a second service:
both shares go into one assessment. Check the **Shares** column in the
allocation preview before posting.

Classes belong to the physical connection, not its current occupant. They
choose the revenue credit only. The debit and subsequent receipt allocation
still use the responsible service's `141` receivable. Two normal connections
can share an income account and still have independent balances. An undated
class applies to every reconstructed period for that connection; changing
metadata does not rewrite posted entries.

Class names are not hard-coded. Use chart-valid `Income:460.xxx:…` accounts
for unmetered water; later you can add a class such as `metered_normal:
Income:470.100:Metered-Water` when appropriate. This routes revenue, not
meter readings or usage-based rates. Neither a commercial nor a metered
class implies a different weight. Do not repoint an existing unmetered class
to `470` for a later conversion: this undated mapping does not encode when
metered service began. `wat connection show C-0001 --as-of 2022-07-08`
shows the connection's service activity and balances.

To switch from legacy revenue settings, stop Wat and back up the private files. Define all classes and
assign them to all connections together; unknown or missing classes are
errors. Remove `billing.revenue_account` and `billing.revenue_by_connection`
from `wat.yaml` (keep `billing.bill_from`), and leave service dates unchanged
unless separately correcting responsibility. Reopen normally (`wat connection
list`) to refresh declarations before using the read-only billing commands.
Workspaces without classes retain the legacy policy-based revenue settings.

Create the records directly; no separate account payee declaration is needed:

```sh
wat account add --payee "Example Account" \
  --address "100 Example Street" --address "Exampletown, CA 00000"
wat connection add --name "Example house" --address "100 Example Street" \
  --billing-class normal --billing-start 2026-07-01
wat service open --account A-0001 --connection C-0001 --from 2026-07-01
```

These examples assume `wat` is installed and the workspace is the current
directory; otherwise use `go run ./cmd/wat --config wat/wat.yaml` as above.
The `--payee` flag sets the account's transaction name in the registry.
Use `account list`, `connection list`, and `service list` to look up IDs.
`account edit ID --address ...` updates mailing information; `connection edit`
updates the name or service address. Names must match exactly and unambiguously,
or select the record by ID.
When class mappings are enabled, select one in the connection form or use
`--billing-class NAME` on `connection add` (required) or `connection edit`.
Omit that flag in a legacy workspace without class mappings.
Changing an account name updates its generated declaration, not historical
transaction descriptions. Old payee names still used by transactions must
remain declared.

Opening service normally creates `Asset:141.000:Accounts:S-0001`. Use
`--receivable ACCOUNT` only to explicitly adopt an appropriate existing `141`
account after reviewing its history. Optional `--credit ACCOUNT` and
`--deposit ACCOUNT` select approved liability accounts; the latter must map to
CPUC `233`. These options do not choose a prepayment policy or post money.
Distinct service accounts cannot own overlapping ledger account subtrees.
Declarations are generated from configured accounts and the registry together;
do not edit `generated/books.journal`.

In the TUI, choose **Accounts / services (a)** for setup, edits, and
reports. Address inputs use semicolons to separate address lines. Each F2 saves
one authoritative file immediately. Cancelling a later step does not undo an
earlier registry save. Registry saves refresh the master account and payee
declarations without editing `books/payees.journal`. Missing or outdated
generated declarations are also rebuilt when Wat opens the workspace;
if that refresh fails, Wat reports that metadata was saved and blocks further
bookkeeping until restart successfully regenerates the declarations. There is
no multi-file commit or rollback mechanism. Use one Wat session at a time and
do not edit the workspace concurrently.

Registry and native payee-declaration saves validate their metadata and journal
structure without requiring cleanup of unrelated historical descriptions or
undeclared transaction payees. Service-account changes still validate affected
service activity and billing evidence. `wat check` remains the explicit full-book
audit and continues to report historical issues; setup never rewrites those
transactions.

### Review pending costs and apply a billing cutoff

Start with the whole interval you want to check; no rate policy is needed:

```sh
go run ./cmd/wat --config wat/wat.yaml billing review --from 2021-01-15 --through 2021-12-31
```

In an interactive terminal this opens a read-only table. Use **1** for monthly
expenses and interval totals, **2** for balances, and **3** for coverage and
review warnings. **PgUp/PgDn** page through the listing; arrow keys scroll
rows or columns, **Home/End** jump, and **q/Esc** exits. Amounts show **Dr**
(debit, blue) or **Cr** (credit, orange); zero is neutral. Set `NO_COLOR=1`
to omit the amount colors. `--plain` prints the original worksheet, as does
piping or redirecting output. `billing close` always emits plain text.

Dates are inclusive. `review YYYY-MM` remains a one-month shortcut. The
Expenses view shows only the selected expense accounts and their subtotal
when a billing selection is configured. Add `--all-expenses` to compare them
with other posted costs and the all-expenses subtotal. Without a billing
selection, review continues to show the full ledger worksheet.
The balance checks and their warnings are unchanged by this display option.
Expenses are listed by month with net amounts and charge/credit counts. Partial months
include only the selected days. A multi-month worksheet also shows totals by
account for the full interval; the monthly breakdown does not split the bill.
For nonbank assets and liabilities it shows debit and credit counts plus
opening/change/closing balances. CPUC 3xx plant accounts are omitted from this
worksheet, not from the books. Those balances are for
review, not amounts passed through to accounts. A debit to operator expense
and credit to the operator payable counts as an expense in the month it is
posted. A later payment debiting the payable does not bill the expense again.
Review debit balances on payables, missing accruals, prepaid insurance and
tax allocations against the underlying records. Record any supported corrections
in the normal journal workflow first, then regenerate. This is a worksheet,
not proof that all liabilities have been recognized or a period lock.

For ordinary billing, **move** eligible expenses from `ledger_accounts` into the
top-level `billable_expenses` list in your private `wat.yaml`. Each posting
account is declared once: both lists are available to hledger and Wat, but
only `billable_expenses` enters the cost pool. Keep assets and liabilities in
`ledger_accounts`; their balances remain available for review. Example excerpt (not
an approved rate policy):

```yaml
ledger_accounts:
  - Asset:174.001:Prepaid:Insurance
  - Liability:231.001:Payable:Treatment
billable_expenses:
  - Expense:684.000:Insurance:General
  - Expense:650.200:Operations:Operator
billing:
  bill_from: "2021-10"
```

The split alone is enough for `billing review`: until `billing.bill_from` is
set, it shows *selected expenses*, not a time-qualified billing base. To
`close`, also set the first billable month and configure [class revenue
accounts in wat.yaml](#connection-billing-classes), or use the legacy
`billing.revenue_account` if the workspace has no classes.
With neither billing setting nor a split, old workspaces continue
to show the unclassified worksheet; no expenses become billable by default.
Moving an existing account between lists does not change transactions.

For a historical scenario, pass a [standalone policy](examples/billing-policy.yaml)
to either command. It replaces the workspace expense selections and effective
month for that invocation only. The class map in `wat.yaml` still selects the income
account: do not specify competing revenue settings in the override. For example:

```sh
go run ./cmd/wat --config wat/wat.yaml billing review --from 2021-01-15 --through 2021-12-31 \
  --policy /private/path/billing-policy.yaml
```

In a standalone policy, reference **exact full account names** from the workspace.
Each account can appear only once in the policy. Unknown names, overlaps and
wildcards are errors.

- `billable_expenses`: only the net postings to these expense accounts enter
  the cost pool when billing is in effect.
- `review_accounts` (optional): show these expenses (in `billing review --all-expenses`) or nonbank asset/liability
  balances, even when zero, without billing them. For example, count the
  insurance **expense** and review the **prepaid asset**, not both as costs.
- `excluded_accounts` (optional): omit these account rows and do not bill them.

In the `billing review --all-expenses` worksheet, other in-scope activity is labeled **unclassified (not billed)**. The monthly
all-expense total still includes excluded activity; the separate billable
subtotal does not. A policy doesn't bring 3xx plant or bank accounts into
scope.
The old CSV expense totals, V1 billing estimates and bank deposits are **not**
inputs to these calculations.

For a complete command sequence, see [Post the first irregular bill](#post-the-first-irregular-bill).

#### Ready to bill?

With billing checks configured, **4 — Ready to bill?** in the close preview
lists **No** and **Needs review** findings first, with passed checks counted
but hidden. Use **Up/Down** and **Enter** to inspect the selected check's
local decision and relevant postings. If month-end entries are dated just
after **Through**, Wat points to their dates. **Esc** returns
to the list; **V** shows or hides the passed checks.
Allocations still open on page 1. Posting and exporting an assessment journal
are blocked unless **every local check** is Yes. No AI approval is required.
A blocked plain preview
contains comments only. Checks do not change amounts or previously posted bills.

To inspect an already billed period without attempting another close:

```sh
go run ./cmd/wat --config wat/wat.yaml billing checks --from 2022-04-01 --through 2022-09-30
```

`billing checks` lists months missing an operator expense and points to
entries that need review. Confirm the expense date from the invoice.
Use `--details` for every check and supporting posting.
`--ai` also shows the detailed report.

In `wat.yaml`, add `billing_check: monthly_expense` to each insurance or
plant-tax `recognition_rules` entry that needs a monthly expense. Wat looks
for at least one positive expense posting per covered calendar month against the
rule's prepaid asset or accrued liability. It does not count a payable
clearing as another expense. The operator settings are separate; for example:

```yaml
billing_checks:
  regular_from: "2022-04-01"
  operator:
    payee: Example Operator
    expense: Expense:650.200:Operations:Operator
    payable: Liability:231.001:Payable:Treatment
    owner_paid: Equity:218.402:Owner:Cash
    followup_days: 62
    coverage_condition: Is there an operator expense this month by cutoff?
    settlement_condition: Do payments clear recorded obligations?
```

`regular_from` anchors six-month closes. Earlier periods use their actual
dates. For operator service, a bank payment clears an existing payable.
The optional owner-paid account identifies owner funding. A supported
accrual still open at cutoff is valid. Wat checks bank-linked entries
against the original statement row. Later
entries within `followup_days` can establish settlement or reveal a duplicate
expense; they **never** increase the earlier bill's pool.

Operator coverage follows the effective expense posting date. Multiple
charges are allowed. Book work of a different kind to its own account.
A single operator bill can include supplies: a $160 service expense
and a $40 chlorine expense may credit the treatment payable for $200.
Only the $160 line counts toward operator coverage. The chlorine stays in
its own expense account.

A **payment that clears the payable needs no month tag**. Wat checks the
opening payable, the balance at cutoff, and subsequent activity through the
follow-up date. A debit balance (more cleared than accrued) is flagged; a
remaining credit balance is an amount still owed. For example, this payment
clears two previously recorded obligations:

```journal
2022-05-31 Example Operator
    ; receipt: "receipts/bank/May 2022.pdf"
    Bank:131.200:Checking                $-400.00
    Liability:231.001:Payable:Treatment   $400.00
```

**A — Optional AI advice** on page 4 and `billing checks --ai` request a
second opinion. The TUI asks for confirmation. Wat reuses matching advice if
available; otherwise it sends the operator questions and relevant posting
facts to the configured statement model
(use `bash wat/run.sh billing checks ... --ai` for the configured Azure login).
Wat sends structured posting facts and payable totals, not memo text.
Wat accepts only verdicts citing the supplied evidence. Advice neither
clears a failed local check nor blocks a passing one. The response is cached privately under
`review/billing-checks/` for the same period, model, questions and evidence.
Normal preview, export and posting never call the model or read that cache.

**D — Draft missing accrual** is available on page 4 for an unambiguous
missing service month. Enter the supported amount and invoice path under `receipts/`,
review the expense debit and payable credit, then explicitly save. This
records neither a payment nor a bill; Wat rebuilds the preview afterward.
If a later check already debits expense for that month, review and reclassify
its counterposting first rather than drafting a duplicate expense.

**Previewing does not advance coverage.** For a hypothetical reconstruction,
add `--output /private/path/2021-12.journal` to create a new file outside
the workspace. To **book** charges, use `--apply` instead of `--output`.
No prior preview or confirmation prompt is required. Wat calculates from the
current books and checks readiness before posting. Do not apply a hypothetical
gross charge on top of one already billed. Apply writes the assessments
and a posting-free `Journal` transaction in one save with a
recovery copy, to the cutoff year's `statements.journal` in the
[year-directory layout](#yearly-journals).
An externally generated journal deliberately included in the books also counts
as applied; do not both include it and apply it.

### Assessment and cutoff annotations

Each charge has one `assessment: SERVICE FIRST..LAST` line. `from=DATE`
identifies a successor's first day within the interval. `final` identifies
a binding move-out assessment, with its authorization in `approval`.
The posting-free `cutoff: FIRST..LAST COUNT` records the interval and
number of new assessments, even when zero. Each `cost:` line preserves one
expense posting used for comparison, including repeated amounts:

```journal
2025-12-31 Journal | Billing cutoff
    ; cutoff: 2025-12-01..2025-12-31 1
    ; cost: 2025-12-31  Expense:650.200:Operations:Operator  200.00
```

For the next review or close, supply **only** `--through`;
Wat starts the day after the last applied cutoff and rejects gaps or overlaps
on close. An explicit range is still available for read-only inspection. Backdated
expense changes in a marked interval produce a warning, not a second set of bills.

The markup is **on cost**: $100.00 of billable expense at `5` makes a $105.00
pool. The markup is rounded once per billing interval to the nearest cent (ties away
from zero), then split into **14 equal shares**. Each connection whose
`billing_start` is on or before the inclusive cutoff and that has responsible
service gets the share count in effect at the cutoff (default one), even when
billing started partway through the period. The remaining shares stay unbilled as a group; cents are distributed
by largest remainder, ties by connection ID. Negative net expenses produce
credits by the same rule. More than 14 billed shares is an error; zero
eligible connections leaves the entire pool unbilled and produces a warning.
There are no per-close weights, recipient selections or divisor overrides.
Before `bill_from`, costs remain unassigned without markup or carry-forward,
even if the review spans the start of billing. At a move, use the outgoing
service's last day as the cutoff unless you have recorded a
[binding final assessment](#binding-final-assessment-at-move-out).
Continuing accounts accumulate charges on their existing receivables;
the next occupant gets a different service account.

Each nonzero assessment is dated at the cutoff, debits the responsible
service's `141` receivable and credits the selected revenue account (reversed
for credits). The journal contains **no** payments, expenses or new accruals;
the cutoff retains its supporting expense evidence. Use `billing review` for
monthly expenses and nonbank balances. A chart-valid
revenue account not yet declared is declared in the generated journal.

For comparison with a six-month invoice, use a matching interval or sum
nonoverlapping cutoffs. For example, `hledger -f oct.journal -f nov.journal
-f dec.journal balance 'acct:^Asset:141\.' --flat` totals those files by
service. Compare the **sum
over the invoice's full coverage** to the actual new charge, not its balance
forward or the account's payments. Calculated minus originally charged is
the underbilling (positive) or overbilling (negative) under the selected
policy. Do not book the reconstructed gross charge on top of a charge already
recorded; a reconciled difference is a separate, reviewed adjustment.

### Post the first irregular bill

This example covers **January 15, 2021 through March 31, 2022**, in one
close, not one close per month. It posts assessments to account receivables;
it does not send invoices, record a deposit, or write off a balance.
For a reconstruction, reconcile previously issued bills and any charges
already in the ledger before deciding what to post.

**Prepare the live workspace.** Back up or checkpoint the private books.
Keep `account_registry: true` and the reviewed `billable_expenses` in
`wat/wat.yaml`. For this example the workspace billing settings are:

```yaml
billing:
  bill_from: "2021-01"
```

Define the [shared class map](#connection-billing-classes) in `wat.yaml`.
In `registry.yaml`, assign `commercial` to the commercial connection and `normal` to each
ordinary connection. This does not assign a per-connection revenue number.

`bill_from` selects the first eligible **month**; `--from` below selects the
exact first **day**. Check `service_from` in `wat/registry.yaml` for the
opening cohort. Set `billing_start` on each connection to its verified first
billing date, not its first receipt date. If the import used the first regular billing cycle instead
of the start of actual service responsibility, correct only the verified
opening records with Wat stopped, then inspect the private diff. There is
no CLI command to edit an existing service start. Keep service IDs, later
move-ins and ownership changes intact. If responsibility really changed
within this interval, split the billing period or record a documented
binding final assessment rather than backdating anyone.

**Preview in the terminal.** Open Wat normally, then press **b — Billing
close**. Enter `2021-01-15` for **From**, `2022-03-31` for **Through**, `0`
for **Markup**, then press **F2** to preview. If five connections have
started billing by March 31 and have responsible service, Wat shows
**Billed (5)** and **Unbilled (9)** under **Allocation (14 shares)**. There is no count or checklist to enter.

The preview opens on **1 — Allocations**, showing who shares **only the billable pool**, after markup.
**Cost to share** shows billable expenses, markup, and total. **Allocation**
shows how much is billed, how much is left unbilled, and the approximate
amount per share. Each connection shows its billing start
and either its assessed amount or why it was skipped.
The remaining shares have no receivable. **Unbilled** is distinct
from **Outside the bill**.

**2 — Included vs outside** compares net expense postings for the selected
interval, before markup. The outside column includes nonbillable expenses
(including any explicitly excluded from the ordinary worksheet) and labels
selected costs incurred before `bill_from`. The columns add up to all posted
expenses; neither assets nor liabilities belong in this comparison.

Use **3 — Journal** for the exact proposed entries and any warnings. The
monthly worksheet and nonbank balances stay in `wat billing review`;
they are not repeated above the assessment.
**Esc** lets you revise the terms. To book the displayed batch, press **p**
and explicitly choose **Post reviewed charges** (the default is Cancel).
A stale snapshot requires a new preview.
The result includes the recovery-copy path and next unbilled day; that day is
prefilled the next time you open Billing close. `wat billing` also opens the
form directly when run in a terminal.

**Equivalent shell preview.** From the repository root (one level above `wat/`), run:

```sh
watbook() { go run ./cmd/wat --config wat/wat.yaml "$@"; }
watbook service list
watbook billing review --plain --from 2021-01-15 --through 2022-03-31

first_bill() {
  watbook billing close --from 2021-01-15 --through 2022-03-31 \
    --margin-percent 0 "$@"
}
first_bill
```

The review should show **no applied cutoff**. Inspect the close preview's
billable expenses and **Billed** and **Unbilled** totals. In this example
the denominator is **14**, with five
receivable entries. With zero markup,
assessed plus unassigned must equal billable cost. Check each debit to the
service's `141` account and the corresponding revenue credit. No part of the
nine unbilled shares should appear as account debt. Stop if the preview
leaves early costs outside the allocation unexpectedly or identifies a move.

**Apply once.** This uses the current inputs, even if they changed after a preview:

```sh
first_bill --apply
```

On success Wat prints the recovery-copy path and next unbilled day.
Verify both the cutoff and a service balance:

```sh
watbook billing review --plain --through 2022-04-01
watbook service statement S-0001 --as-of 2022-03-31
```

The next unbilled day should be **April 1, 2022**. For the next close, omit
`--from`, supply the new `--through`, and review the eligible connections and markup for
that period. A later combined deposit is a [separate receipt allocation](#allocate-an-existing-deposited-payment):
record the bank row once and credit only the services that actually paid.
Unbilled shares need no receivable write-off; reconcile actual invoices and
receipts before recording any adjustment to an account's balance.

### Allocate an existing deposited payment

For a **new or reopened statement deposit**, keep the bank payee (for example, `Deposit`)
and press **F6 — Split deposit by payer** anywhere in the transaction form.
If it is already recorded with a single nonbank credit, reopen that same
row rather than creating another deposit. F6 revises the original entry;
the balances shown exclude that entry's old credit. **F5** is for spreading
prepaid expenses over time, not for splitting receipts.
Type the amount received in the **Amount paid** field under each payer's
name, leaving everyone else blank. **Left to assign** counts down from the
bank deposit as you type; it is not the payer's outstanding balance.
Only addresses with a positive receivable on the deposit date are
offered, including unpaid balances from a prior occupancy.

Press **F2** to review the suggested equal split by street address, with
each address's balance before payment shown for reference. Edit any
amount, or enter `0` to skip that address. Address amounts must add up to
their payer's payment; the payer totals must match the deposit. An amount
above an address's balance requires confirmation before leaving a credit on
that receivable. **Use split in draft** replaces the single nonbank posting;
only **F2 Save** back on the transaction records the one original bank row.

Open the original bank-statement row or working journal entry. Focus its
**nonbank** posting row and press **F3** to choose a service and accounting
role. This changes only the account; review the amount and classification before
F2. Account completion also searches account names, connection addresses, and
service IDs. Existing split-posting controls support combined receipts.

For a simple recorded receipt, the CLI provides a preview-first equivalent:

```sh
wat service allocate TRANSACTION-ID --to S-0001=100.00
wat service allocate TRANSACTION-ID --to S-0001=100.00 --save
# A combined deposit:
wat service allocate TRANSACTION-ID --to S-0001=60.00 --to S-0002=40.00
```

The default role is receivable; explicitly select an approved liability with
`--to S-0001:credit=100.00` or `--to S-0001:deposit=100.00`. Every allocation
must be positive and the sum must equal the original bank receipt. This command
replaces the receipt's credit counterpostings, not its bank posting, and previews
the entire revised transaction. Receipts containing debit-side fees or other
complex splits must use the transaction editor. The original transaction ID,
statement evidence, and journal location are retained; cash is not posted twice.
Finished reconciliations stay locked and require the existing explicit reopen
workflow before revision.

Do not treat a bank deposit as automatically earned revenue or a security
deposit. Review existing charges before crediting receivables; use an explicitly
approved liability treatment for advances. No opening balance or missing charge
is invented by account setup or allocation.

### Account statements

```sh
wat service statement S-0001 --from 2026-07-01 --as-of 2026-11-16
wat account show A-0001 --as-of 2026-11-16
wat connection show C-0001 --as-of 2026-11-16
```

Reports are read-only text. Each posting shows the date, signed change,
running balance and description. A negative receivable is a customer credit.
The end date is inclusive; the default start is the
service start (or the as-of date for service not yet begun). Earlier postings
remain in the opening balance. Account/connection reports keep each service
account and liability separate, rather than silently transferring or netting
balances. A credit balance needs review; neither a zero balance nor this report
certifies complete billing or final settlement. Use the explicit lifecycle steps
below for closing statements; PDF output remains deferred.

### Close service and review settlement

```sh
wat service close S-0001 --through 2026-11-16
wat service settle S-0001 --as-of 2026-11-16
```

`close` saves only the inclusive end date in `registry.yaml`. It neither zeros
balances nor transfers them to a new occupant. A new service at that
connection may start the following day. The application does not reopen closed
service, change a saved end date, or reassign its account/ledger accounts.
`settle` is a read-only review, not a financial posting or a stored status flag.

Save any reviewed final charge or credit as a separate journal step:

```sh
wat service adjust S-0001 --date 2026-11-17 --through 2026-11-16 \
  --amount 25.00 --account Income:460.100:Service \
  --approval "Approved final-charge calculation and service coverage"
# Inspect the preview, then repeat with --save.
```

Amounts and counteraccounts are explicit operator decisions: positive amounts
increase receivables, negative amounts credit them. Wat does not calculate
proration, interest, vacancy responsibility, or write-offs. The example income
account must already be declared and appropriate to the approved treatment.
The adjustment helper cannot create bank movements or transfer account debt.

Later-posted noncash charges/adjustments require a transaction-level
`; service-through: YYYY-MM-DD` tag within the closed service period. The helper
adds it; the ordinary ledger editor can also supply it. Unsupported postclosure
charges are rejected, including when attempting to close an account with such
entries already present. Later receipts, actual refunds, and applications
between that service account's own roles remain possible. For a deposit
combining a former customer's payment and an owner contribution, use the
transaction editor to debit the bank once and credit each account separately.
No `service-through` tag is needed when the bank debit funds all the credits.
Only the customer's portion reduces that service's receivable. Account postings
must use exact USD regular postings without commodity costs or separate posting
dates.

After reviewing all service coverage and saved financial activity, separately
confirm billing completion:

```sh
wat service confirm-billing S-0001 --through 2026-11-16 --date 2026-11-17 \
  --review "Reviewed full service coverage, final charge and approved policy evidence"
wat service settle S-0001 --as-of 2026-11-17
```

This registry save records the covered end date, review date and explanation,
plus the IDs and readable transaction snapshots for the postings touching
the service (`evidence_version: 2`; the pre-cutover format uses SHA-256
digests). Every related transaction must have a unique ID.
Confirmation cannot predate closure or recorded account activity. Zero billing
also requires explicit review; zero balances alone never prove completeness.

The initial implementation deliberately invalidates confirmation after **any**
added, removed, or revised related transaction, including payments and refunds.
Reconfirm after separately saving and reviewing those steps. This conservative
rule avoids inferring which changes affect final billing. It compares ledger
transactions, not the contents of externally referenced source documents.
Settlement is derived only when service has ended, confirmation is valid as of
the requested date, and **each** configured receivable/credit/deposit balance is
zero. Opposite balances in different roles are not silently netted.

### Binding final assessment at move-out

Use this only when the **charge is final** under the closing agreement,
not for an estimate subject to adjustment, a prepayment or a security deposit.
Close the outgoing service first. In its service menu choose **m — Binding
final assessment at move-out**, or preview:

```sh
wat service final-assessment S-0001 --amount 150.00 --approval "Closing invoice 42"
# Review coverage, date and both postings. Repeat with --save to record it once.
```

Enter **only the new service charge**. With $100 already due and a $250
settlement, enter $150. Wat debits the service receivable and credits the
configured water revenue account on the last inclusive service day. Coverage
starts after the previous cutoff, no earlier than `billing.bill_from`,
connection enrollment or the service start. Record the $250 bank receipt
separately against that receivable. Neither the receipt nor `service adjust`
substitutes for a binding assessment. Confirmation and settlement remain separate.

At regular close the connection receives its usual share of the pool **once**.
Wat divides that amount by inclusive days of responsibility, assigning any
odd cent by largest remainder (earlier service wins a tie). The outgoing
portion is for comparison only: **variance = final already posted minus normal
portion**. There is no variance posting, refund or extra charge. Only the
successor's portion is posted, never the remainder after subtracting the
closing invoice. The cutoff links to the final assessment but does not count
it as a new posting. If the cutoff is the move-out day, there is no new
charge for that connection. Otherwise one successor must start the following
day and cover the rest of the interval; gaps or further moves block the close.

### Apply liabilities and allocate an actual refund

An application needs an explicitly configured liability role, operator
approval, sufficient liability, and sufficient outstanding receivable:

```sh
wat service apply S-0001 --role deposit --amount 20.00 --date 2026-11-18 \
  --approval "Approved deposit application under closing agreement"
# Review, then repeat with --save. Use --role credit for an approved credit liability.
```

This posts a debit to that liability and a credit to the same service account's
receivable. It creates no cash entry. Each application is a new transaction;
do not repeat `--save` unless another application is intended.

A refund due is not a disbursement. First record the actual bank transaction
through the existing bank-statement/manual workflow, then allocate that recorded
payment:

```sh
wat service refund S-0001 --transaction EXISTING-DISBURSEMENT-ID --role deposit
# Review, then repeat with --save.
```

The refund helper revises a simple disbursement with one negative bank posting;
it preserves the transaction ID, amount/date, journal location and statement
evidence. It does not append another bank movement, and refuses amounts exceeding
the selected refundable balance. Select `credit` for a credit liability or
`receivable` for an explicitly reviewed receivable credit. Use the existing
transaction editor for complex splits. Finished reconciliations remain locked
until explicitly reopened. Reconfirm final billing after saved activity.

### Issue a closing statement

```sh
wat service statement S-0001 --as-of 2026-11-18 --issue
```

Issuance requires closed service and valid billing confirmation; debt or a refund
may still be outstanding and is shown explicitly. It writes a complete,
read-only text artifact to
`account-statements/S-0001/statement-0001.txt`. Subsequent issues use
new numbered files and never overwrite an earlier issue. Include this private
directory in backups and version control.

Each issue snapshots identities and addresses, service/report/issue dates,
opening and closing balances, recorded activity, derived settlement status,
billing review, and transaction/source references. Publication happens only
after the complete file is prepared and journal/registry inputs are rechecked.
It changes neither journals nor registry. Later address corrections and ledger
activity cannot alter issued files. The application will not open a viewer.

The TUI service-account detail menu exposes closure, billing confirmation,
settlement review, reviewed adjustments, liability applications and actual-refund
allocation. Financial steps require a journal preview before Save. The
**Statement / history** form has **Issue closing statement**; leave From blank
to include the complete service history. Registry saves, journal saves and
document issuance remain separate actions, with no all-or-nothing transaction
claim. These tools enforce bookkeeping constraints, not tariff approval.

### Private rollout, checkpoints and restore

Account workflows and failure cases are covered by automated unit and
integration tests; a manual rehearsal or private-copy pilot is not required.
Use the existing direct-file installation with operator-managed private Git
checkpoints and review saved changes there. Initializing a registry does not import old
account identities or reconstruct balances. Review the account, connection,
service dates and any adopted `141`/liability accounts yourself. Do not run
another `account init` over an existing registry or fabricate opening entries
to make an adoption balance. Workspace copies are an optional recovery aid, not
a prerequisite for using the account commands.

Stop Wat and other workspace writers before making a backup or Git checkpoint.
A closed account with debt, an unapplied deposit, or a stale billing
confirmation is a valid intermediate state; preserve it rather than changing
money to make a checkpoint look complete. Back up the **whole workspace**:
configuration, every configured chart, native payee declarations and includes,
all year directories including capital journals, the registry, mappings/review artifacts,
and the complete `receipts/`, `reconciliations/` and `account-statements/`
trees. Bank PDFs, extractions and reconciliation
checkpoints are needed together. Issued statements are historical artifacts;
do not discard them as regenerable reports.

Keep original source systems/inboxes backed up independently. A private Git
checkpoint is useful history but does not include ignored/untracked files or
preserve all file permissions. It is not a substitute for a complete private
backup. Keep backups outside the live workspace and outside this public repo.

For example, with existing private parent directories, replace these paths and
choose fresh, nonsymlink destinations. These copies preserve file modes and
include hidden files; they do not merge a backup into an existing workspace:

```sh
umask 077
test ! -e /private/backups/wat-0001 &&
  test ! -L /private/backups/wat-0001 &&
  cp -pR /private/books/wat /private/backups/wat-0001
test ! -e /private/restores/wat-0001 &&
  test ! -L /private/restores/wat-0001 &&
  cp -pR /private/backups/wat-0001 /private/restores/wat-0001
```

Verify the restored file inventory and contents against the stopped snapshot
**before** starting Wat. A missing journal may look like a year with no activity.
Use a new directory, retain the original, and never mix registry,
journals or checkpoints from different snapshots. Only `generated/books.journal`
is regenerated from the workspace; other files are not
reconstructed at startup.

From the application checkout, open the copy explicitly:

```sh
go run ./cmd/wat --config /private/restores/wat-0001/wat.yaml check
go run ./cmd/wat --config /private/restores/wat-0001/wat.yaml account list
go run ./cmd/wat --config /private/restores/wat-0001/wat.yaml service settle S-0001 --as-of 2026-11-18
go run ./cmd/wat --config /private/restores/wat-0001/wat.yaml service statement S-0001 --as-of 2026-11-18
hledger --no-conf -f /private/restores/wat-0001/generated/books.journal balance
```

Use the same account IDs and as-of dates as the pre-backup comparison. Confirm
that registry identities, separate obligation balances, billing confirmation,
bank reconciliation locks and issued statement bytes match. Do not use
`--issue` just to compare an existing statement: it intentionally creates
another numbered artifact. File-relative journal includes and evidence IDs
survive moving the workspace; review host-specific Python/model paths separately
before new extraction. A successful `check` is not proof of completeness,
reconciliation, or an approved tariff.

## QuickBooks reconstruction

`wat quickbooks` generates an editable candidate journal from a directory of
QuickBooks `.xls`, `.xlsx`, and `.csv` reports without changing the books. The
spreadsheet rows are normalized with Pond, filtered to the requested year, and
processed one month at a time by the configured Azure or Ollama model. Existing
transactions after that year are supplied as account-classification examples.
The model must use exact configured Wat accounts and produce balanced entries;
Wat rejects invented accounts, unbalanced postings, malformed dates, duplicate
candidates that post to a configured bank without a cited cash-source row,
incomplete group coverage, reused group IDs, omitted split amounts, and non-JSON
responses. Every dated source row belongs to one immutable deterministic
transaction group, and every group must become exactly one balanced candidate
or unresolved item. Ordinary unresolved items preserve signed account-side
postings and use balanced virtual placeholders for an editable hledger
template. When one transaction group spans multiple non-cash report files, Wat
marks that its source amounts may overlap as aggregate and component views,
renders only unbalanced `(TODO:Source-Magnitude:...)` evidence, and refuses to
manufacture a counterposting. A reviewer must replace all placeholders with
complete supported postings before moving an entry into the books.

The CLI scans its read-only inbox when no filenames are supplied. Supply any
required model credentials through the environment:

```sh
go run ./cmd/wat --config wat/wat.yaml --statement-inbox ../caspar_water_bank \
  quickbooks --year 2021 >2021-draft.journal
```

Inspect the same inputs deterministically without configuring or calling a
model:

```sh
go run ./cmd/wat --config wat/wat.yaml --statement-inbox ../caspar_water_bank \
  quickbooks --inspect --year 2021
```

Inspection reports content hashes, normalized headers and row classes, date
coverage, annual counts, report sections, totals, and selected-year transaction
types. It also groups selected-year rows conservatively before any model call,
reports group counts by month and match basis, counts groups whose cross-report
source amounts may overlap, and lists every multi-row group with its
classification and contributing source rows. Finally, it inventories report
sections and account, account-name, and distribution-account labels for
deterministic mapping review. It does not call a model or modify the books.

Review those source categories in Wat instead of deciding mappings in a prompt:

```sh
go run ./cmd/wat --config wat/wat.yaml --statement-inbox ../caspar_water_bank \
  quickbooks --review --year 2021
```

The review screen shows one canonical decision label per source row: the report
section for Account QuickReports, or the account label for register rows. Each
label starts unresolved and can map only to an existing configured posting
account. `F2` saves the policy to the private
`quickbooks-mappings.yaml` file in the Wat workspace. The editor never calls a
model and never changes source spreadsheets or journals.

Normal QuickBooks generation loads that mapping file. Human-approved mappings
are included as immutable model input, and Wat rejects a candidate or unresolved
skeleton that omits a mapped account. Remove a mapping in the review screen to
make that category unresolved again.

Pass filenames after the command to select a subset. Relative filenames are
resolved inside the configured inbox:

```sh
go run ./cmd/wat --config wat/wat.yaml --statement-inbox ../caspar_water_bank \
  quickbooks --year 2021 \
  'Caspar_Water_SMBC_Register.xls' \
  'Joshua MacDonald and Ariana Bayer_Account QuickReport.xlsx'
```

Progress and model warnings go to stderr; stdout contains only the candidate
draft, including unresolved virtual-posting templates. The command does not add
entries to `manual.journal` or a bank journal. Review and edit the generated file
before incorporating any transaction. Temporary source row identifiers appear
only in unresolved review comments, not in balanced candidate entries intended
for the replacement journal.

## Export costs and financial statements for closed billing periods

`wat billing costs` writes JSON to stdout. For example:

```sh
wat billing costs --accounts 408.1,615,618,640,650.1,650.2,684
```

Use the formal CPUC numbers for your workspace. `--accounts` is an allowlist,
not a filter: Wat stops if any account in the **current** `billable_expenses`
selection falls outside the list. It checks the expense evidence at each
cutoff and reports coverage dates and signed monthly cents by formal account
across contiguous closed periods.

Add `--statements` to include aggregate profit and loss for each period and
a balance sheet as of its inclusive cutoff. Equity includes cumulative net
earnings. The export omits customer, payee and bank names, but a monthly
total can still identify a single expense. Review the figures before sharing.

For the proposed calendar-year report and customer guide, see
[Plan 0100](../../docs/planning/0100-wat-accrual-accounting/README.md).

## CPUC chart and local posting accounts

The master chart stores structured CPUC accounts:

```yaml
version: 2
accounts:
  Asset:
    - name: Water-Plant-Purchased-or-Sold
      number: "104"
      comment: Optional operator-facing explainer text.

  Expense:
    - name: Electricity
      number: "615"
```

The formal account identity is displayed as
`Asset:104:Water-Plant-Purchased-or-Sold`. Category sections, number, name, and
optional single-line comment are validated strictly. Wat prints the comment with
account
listings and mapping choices.

Local posting accounts in `wat.yaml` use
`Category:xxx.yyy:LocalName[:MoreNames...]`. Wat materializes them as these
declarations in `generated/books.journal`:

```journal
account Bank  ; type: A
account Bank:131.200:SBMC:0000
account Expense:650.100:Feiner-Fixings
account Equity:218.000:Owner
account Liability:241.000:Due-to-Owner
```

The ordinary categories are exactly `Asset`, `Equity`, `Liability`, `Expense`,
and `Income`. `Bank` is the special Asset category used for accounts that have
statements. It needs the hledger `type: A` declaration shown above so standard
balance-sheet reports classify it as an asset.

`wat` resolves the number in each local account through the configured chart.
`Expense:650.100:Feiner-Fixings`, for example, maps to formal CPUC designation
`Expense:650.1:Contract-Water-Quality-and-Testing-Work`. Unknown numbers,
unsupported low branch digits, `.0yy` codes on a family with formal subaccounts,
category mismatches, and `Bank` accounts that do not resolve to an Asset are
errors. A high branch already defined by CPUC remains formal; only unused
`.4xx`-`.9xx` branches are local extensions of a CPUC parent that has formal
subaccounts. The long formal name is therefore not repeated in every posting
while remaining available whenever needed:

```sh
go run ./cmd/wat --config wat/wat.yaml accounts
```

The command prints aligned `LOCAL ACCOUNT` and `CPUC TITLE` columns. Formal chart
names are presented as human titles, replacing YAML hyphens with spaces; for
example, `Water-Plant-Purchased-or-Sold` is displayed as
`Water Plant Purchased or Sold`. An optional chart comment appears on the next
line under the CPUC title, with the local-account column blank.

Account completion and the F4 cheatsheet show only declared local accounts.
Completion can match either the local name or formal CPUC designation while
inserting only the short local account. The structured form, raw-text
validation, Save, and `wat check` enforce the same mapping. Existing invalid
postings do not prevent opening the app for migration, but every posting in a
revised entry must use a valid local account before it can be saved.

For the proposed data model for manual, Git-reviewed **nonbank** account
renames, see [Renaming a ledger account without losing history](account-renaming-design.md).
It distinguishes editable bookkeeping records from original bank evidence and
explains which fingerprints in today's books are sensitive to account names.
For a converted workspace, see [Run Wat on the review copy](account-renaming-design.md#run-wat-on-the-review-copy).

Before importing statements, a bank-account rename must update its declarations,
postings, and `bank_accounts[].account` setting together. Cached statements are
durably bound to the configured account; rebinding them after a rename is not
implemented. Keep the transaction `id` and statement `receipt` intact.
They identify the entry and PDF row independently of the account name.
Quit and restart `wat` after manual account/configuration renames. Open drafts
detect external journal changes and refuse to overwrite them.

## Work through a bank statement

Run `go run ./cmd/wat --config wat/wat.yaml --statement-inbox PATH` to scan
PDFs from a bank-only directory under `receipts/`. Choose **Bank statements (1)** to see pending PDFs
and previously extracted statements. Extracted statements appear first,
followed by pending entries labeled **READY**. Selecting **READY** opens the statement
immediately; no extraction questions or command-line statement flags are
required. While extraction is running, the screen animates and shows the
configured model and elapsed time.

To reopen an imported statement later, run `go run ./cmd/wat --config wat/wat.yaml` and
choose **Bank statements (1)**. Select a cached statement to review its pending
rows or revise its recorded entries. The list shows the bound bank account,
actual statement period,
journal-derived recorded/pending counts, and **RECONCILED** for finished statements.
Statement dates come from `wat_statement_period` metadata in the cached
extraction, never from the first/last transactions. The extraction model must
return the explicit statement-cycle start and end dates printed in the PDF;
`wat` validates their format, ordering, and containment of every transaction
before caching the result. Legacy caches without this metadata explicitly say
**Statement dates unavailable**. Known periods are ordered by start date;
legacy caches without dates use their earliest activity only for ordering, not
as a displayed statement period.
Wat verifies the linked PDF and reuses the saved extraction. The original
receipt must remain available. Esc returns to the statement browser, then the main menu. Reopening does
not post entries or mark anything reconciled.

For a sequence, let the shell expand the glob, or supply explicit filenames:

```sh
go run ./cmd/wat --config wat/wat.yaml --statements wat/receipts/bank/2022/*.pdf
go run ./cmd/wat --config wat/wat.yaml --statements wat/receipts/bank/2022/01.pdf wat/receipts/bank/2022/02.pdf
```

Files are processed in exactly the supplied argument order; `wat` neither
expands globs nor sorts the list. Relative paths use the invocation directory,
not the YAML directory. Quote individual filenames containing spaces, not
wildcards intended for shell expansion. At least one file is required, and
missing files or paths that are not regular PDFs are errors. Statements from
different years use the same workspace and account journal.

The terminal identifies the current file and its position in the batch. It
loads/extracts only one statement at a time. Record all rows, reconcile and
Finish the statement, then choose **Next statement (n)**, or
**Exit statement batch (n)** on the last file. Quit ends the whole session
without processing later files. Rerunning the same file list reuses cached
extractions, journal-derived row status, saved reconciliation work, and finished
checkpoints. The batch itself is not an atomic commit.

`--statements` and `--statement` are mutually exclusive. A reviewed extraction
seed requires the single-file `--statement` mode. `--statements 2022/*.pdf
--statement-check` checks every supplied file in order without opening the
terminal or posting.

The statement queue shows pending, recorded, and possible-match rows. Enter
opens a pending row in the existing entry form with its bank account, date,
description and opposite signed amounts filled in. Focus starts on the
counteraccount. Choose the account, split the counterposting when needed, and
press F2 to save. Acknowledge the save message to advance to the next pending
row. Esc / Back discards the current unsaved edits and returns to the queue;
it does not mark that row recorded. The main menu can resume the current statement
with **Continue bank statement (6)** or open any cached statement with
**Bank statements (1)**. Browsing another cache does not advance a command-line batch.
Enter on a recorded row reopens its existing entry for revision from that bank
account's journal; it never creates another posting.

Only Save writes journal postings. The statement `receipt` identifies the
original PDF and extracted row. Keep that line intact in F4, even when
correcting a payee. The original bank account, date and signed amount
are checked even for ledger-text edits; counterpostings remain editable.
Recorded status is read from the journals, not a second bookkeeping database.
The same PDF resumes its stable cached row order without extracting again.
Overlapping statements or manually recorded entries with the same bank date
and amount are flagged for explicit review, not automatically posted or skipped.

Suggestions reuse **unambiguous prior accepted counteraccounts** for the same
bank description (case/whitespace normalized), bank account and payment direction.
Conflicting assignments or multi-account splits do not become a one-account
rule. Unknown descriptions start with a blank counteraccount: this version does
not ask an LLM to invent account assignments. A deposit is not assumed to be income.

The original PDF stays under `receipts/`. The adjacent `-extract.json`
file holds `pdf_sha256`, the parser's `extraction`, `rows_sha256` and any
check-payee and account suggestions. Journal receipts point to the PDF;
F7 skips the statement PDF and its generated JSON. Wat discovers extracted statements throughout
`receipts/` when you reopen it. Supply `--statement-inbox` on each launch
to include unextracted PDFs from that directory.
Keep the PDF and JSON together. Renaming the folder also changes the paths
you need in journal receipts, so choose the name before recording rows.
Do not reorder or edit extracted rows after posting. An extraction
missing its period can be given a `wat_statement_period` object with
`"start"` and `"end"` in `YYYY-MM-DD` format after checking the PDF's own
beginning/ending balance dates; adding this metadata does not change row
identities or journal postings. Every transaction must fall within the period.
Extraction notices and the statement period are available with **i** in the statement queue.
Matching opening/closing balances is an arithmetic check, not evidence that all
rows were extracted correctly or that the books are reconciled. Compare with
the original PDF before recording.

## Reconcile and finish a statement

After every row is recorded, **Enter** still opens the selected transaction for
review or revision. Press **r** when you want to reconcile. The reconciliation
uses every posting to the statement's bound bank account through the statement
closing date, including manual entries and not only transactions imported from
that PDF. It shows:

- statement and book opening balances;
- statement and book period credit/deposit and debit/payment totals;
- statement and book closing balances;
- outstanding deposits and payments shown separately; and
- the remaining unexplained difference.

Reconciliation cannot begin with an unexplained opening balance. For the first
statement, the book opening must equal the statement opening. For each later
statement, it must equal the prior finished checkpoint's book closing, while the
new statement opening must equal the prior statement closing. Wat reports an
opening mismatch when you request reconciliation, not when you open the statement.
Correct it before reconciling; it cannot be classified as a current-period outstanding item.

Unmatched bank entries start as **UNEXPLAINED**. The reconciliation page is
diagnostic and does not edit or enter transactions. Return to
**Review / revise journal**, or quit and use a text editor, to correct the books;
restart `wat` after external edits. Use **o** on the reconciliation page only when
an existing entry is a genuine check or deposit still outstanding at the
statement date. An outstanding deposit increases the statement balance for
comparison; an outstanding payment decreases it. These are displayed separately
and net into **Adjusted statement**. The selection is saved in
`reconciliations/<statement-hash>.work`, so leaving the page or restarting `wat` does not lose
the work. Marking an item outstanding does not edit the journal, clear it, or
create a balancing transaction.

**Finish reconciliation** is allowed only when every statement row is recorded
and the unexplained difference is exactly zero. `wat` recalculates under its
journal and reconciliation locks. It writes
`reconciliations/<statement-hash>.json`: statement facts, cleared transaction
IDs and posting evidence, outstanding items, balances, and finish time.
The statement then appears as
**RECONCILED — read-only**. Its cleared transactions cannot be revised from the
statement page, journal browser, structured form, or F4 path; the whole
transaction, including counterpostings, is protected.

Finished statements must be processed in chronological order independently for
each bank account, and each later opening balance must equal that account's prior
reconciled closing balance. An unfinished statement for one account does not
block another account. Outstanding
items remain unlocked because they have not cleared. A later statement may carry
them forward as outstanding; automatic matching of an old outstanding check to
a later bank row is not implemented yet.

On startup, `wat` verifies that each finished checkpoint still matches its
cached statement and that every locked journal transaction still exists
unchanged. Direct text edits cannot be physically prevented, but a deletion or
change is reported and the books refuse to open until the inconsistency is
resolved.

To undo a premature Finish while the books still open normally, select the
finished statement and choose **Reopen reconciliation (u)**. Wat removes the
checkpoint while retaining every recorded journal entry and restoring saved
outstanding selections. The entries become editable and the statement can be
reconciled and finished again. Reopening an earlier statement also reopens all
later finished statements for the same bank account because their opening
balances depend on the earlier checkpoint.

If normal startup is blocked because a reconciled transaction or statement was
already edited, use the transaction ID printed in the error:

```sh
./wat/run.sh reopen-reconciliation 33a486a16f493c7cf76b7c6500da2924
```

The selector may also be a unique statement-hash prefix, period start/end date,
or `START..END`. This recovery command intentionally loads only workspace
configuration and checkpoint metadata, bypassing normal reconciliation
verification. It does not modify or remove journal entries.

For a new PDF, install the optional Python parser in a separate environment
(Python 3.13 is supported by the pinned hybrid dependencies):

```sh
python3.13 -m venv local/wat-python
local/wat-python/bin/python -m pip install -r cmd/wat/requirements-statement.txt
```

Configure the same workspace YAML; executable paths containing `/` are relative
to that YAML file, while bare executable names are looked up on PATH:

```yaml
statement:
  python: ../wat-python/bin/python
  api_base: https://example.openai.azure.com/
  api_version: 2025-04-01-preview
  model: azure/example-deployment
  transaction_prompts:
    - payee: Example Vendor
      prompt: |
        Use the visible check memo to propose an editable transaction memo and
        split the total between the appropriate declared expense accounts.
```

Each `transaction_prompts` rule selects one exact hledger-declared payee. The
prompt is sent only as context for that matched payee and may ask the model to
propose a memo and multiple counterpostings. Suggested accounts must be declared
non-bank accounts, amounts must be positive exact USD values, and the split must
balance exactly to the payment. These are nondeterministic editable defaults:
nothing is written until the operator reviews the form and presses F2. Changing
a rule invalidates the corresponding cached AI enrichment and reruns it when
the statement is next opened.

Pass an optional read-only QuickBooks bank-register export only for the Wat run
that should use it:

```sh
go run ./cmd/wat --config wat/wat.yaml \
  --quickbooks-register ../caspar_water_bank/Bank_Register.xls
```

The CLI path is relative to the current directory. For a pending statement row,
Wat uses only a unique match with the same date and signed payment/deposit
amount. Check/reference or description evidence resolves otherwise-duplicate
matches; unresolved ambiguity is shown and leaves the form blank. An exact
match prefills its payee, description and memo. Its QuickBooks account prefills a
counteraccount only after that label has been approved with
`quickbooks --review`; unmapped labels remain explicit in the statement row
hint. The operator must still review the form and press F2. Spreadsheet
registers require the paired `pond` CLI through `WAT_POND`; CSV registers do
not.

For a local Ollama model, use a provider-prefixed model and omit `api_version`:

```yaml
statement:
  python: ../wat-python/bin/python
  api_base: http://watershop:11434
  model: ollama/qwen3:30b-a3b
```

Existing Ollama workspaces may retain `ollama_url` and a bare model name as a
migration alias. New configurations use `api_base`; specifying both endpoint
fields is an error.

PDF extraction uses `bankstatementparser` with the configured model.
Azure uses a short-lived `AZURE_AD_TOKEN`; Ollama uses its direct local HTTP
bridge. Text extraction has a 20-minute limit; check-image extraction has a
separate 12-minute limit. Extraction never posts automatically.
Wat uses Poppler's `pdftotext -layout` when installed so the model sees
amounts aligned under the bank's Deposit and Withdrawal headings. Without
Poppler, it reports that it is using the existing plain-text PDF reader.
Both paths read the complete PDF. The extracted opening balance, transactions, and closing balance
must balance-verify. Missing text or a discrepancy is reported as an extraction
failure. Wat saves the verified rows **before** reading check images. If check
suggestions fail, the bank statement browser can still open those rows for
manual review without extracting the PDF text again.

When an extracted debit row contains the word `CHECK`, or has the exact
`NUMBER MM/DD/YYYY $AMOUNT` form with a date and amount matching the row, Wat
automatically sends the statement's rendered page images and deduplicated
embedded images to the same configured model and asks for the exact name written
on the check's payee line. Embedded images are upscaled before transmission so
check text remains legible. Wat also supplies the canonical names from
`hledger payees --declared` as spelling hints. The model must still use visible
check evidence and may return a new name when no declaration matches. This
happens during new
statement extraction and on the first open of an older cached statement, with
no separate action. The validated suggestions are stored in `check_payees`
in the same `-extract.json` file, tied to the statement fingerprint and row numbers, and
prefill only editable fields. For an exact configured payee, the sidecar may
also hold a validated memo and balanced split proposed from its
`transaction_prompts` rule. Wat omits an unusable AI memo and flags its row;
it keeps the payee and any separately validated split. Suggestions do not
alter extracted statement rows, reconciliation evidence, payee declarations,
or journals. An exact QuickBooks
payee takes precedence and suppresses a split for a different payee; a nonempty
QuickBooks memo takes precedence, while a matched AI split remains editable.
The progress screen identifies when page images are being sent to the
configured endpoint.

A check-image reading is a suggestion, not a payee declaration. If the
spelling is unknown, **Payee (undeclared)** flags it in the entry form.
On Save, **Resolve payee** shows the check-image suggestion and confidence
when available. Type to filter declared names and aliases, then press
**Enter** to use the selected name for this transaction only. **Esc**
returns to editing without accepting a name. Neither action changes the
check-image cache or creates an alias.

For a genuinely new payee, first verify or correct the spelling in the
entry. On the resolution screen, **F2 Declare new** asks for confirmation
before saving that name, not the filter text. The declaration is a
separate save and remains even if you discard the transaction. Review the
draft and press **F2** again to post it.

Some statements present a dated zero-value beginning/ending balance as a row.
`wat` omits such rows from the posting queue and shows an extraction notice;
opening and closing balances remain part of mandatory arithmetic verification.

For scripted diagnostics, `--statement-check` extracts/validates and prints
queue counts without opening a terminal. `--statement-extraction reviewed.json`
can seed a new cache from a previously reviewed `bankstatementparser` JSON
export; the operator must ensure it belongs to the supplied PDF. Neither option
writes journal postings. Once cached, omit extraction-seed options so row
identities remain stable.

## Spread a saved prepaid posting over calendar months

On the revision form, focus the **account or amount of the asset debit** and
press **F5**. Save and reopen any edited source first. Alternatively press
**F5** on the saved transaction in journal history and choose its posting.
A new spread requires a saved source entry in a
writable journal with a unique `id` and no finished reconciliation. Wat inserts
one comment directly below the selected prepaid debit. It never posts another
bank movement.

A bank payment is not required. An owner payment (218) can fund a prepaid
debit. A plant-tax entry that credits the configured tax liability (236)
uses **asset**: each month debits expense and credits the prepaid asset (174).
The spread leaves the original funding intact. A later bank entry settling
that payable is not another prepayment; do not spread it.

For example, add a unique `; id:` under the header of an existing manual
entry if it lacks one. Do not add a second copy of the transaction.

```journal
2021-07-01 ! Journal | Plant tax payable
    ; id: plant-tax-2021-h2
    ; receipt: receipts/taxes/plant-2021-h2.pdf
    Asset:174.001:Prepaid:Taxes:Plant:PARCEL  $600.00
    Liability:236.001:Tax:Accrued:Plant:PARCEL
```

Preview by naming the prepaid account exactly as it appears in the entry:

```sh
wat spread plant-tax-2021-h2 --account Asset:174.001:Prepaid:Taxes:Plant:PARCEL --coverage 2021-H2
```

Wat looks up the account again on apply, so reordering the postings does not
change the selection. If the account occurs more than once in the transaction,
use F5 in journal history to choose the specific debit.
For a pending (`!`) entry, use the CLI or F5 directly in journal history,
not the structured revision form.

- Plant tax: `Asset:174.001:Prepaid:Taxes:Plant:PARCEL` releases to
  `Expense:408.101:Tax:Property:Plant:PARCEL` at each of six month ends.
  Confirm the year and H1 (January–June) or H2 (July–December) against the tax
  bill, not just the check date. For bank-funded tax, Wat defaults to
  **accrual**: month ends before
  payment credit `Liability:236.001:Tax:Accrued:Plant:PARCEL`. On the payment
  date, the schedule clears just that accrued amount against the tax asset.
  The remaining prepaid amount stays in that same asset account until each
  subsequent expense entry credits it; there is no transfer between 174 accounts.
  This follows
  [CPUC U-39-W](https://www.cpuc.ca.gov/-/media/cpuc-website/divisions/water-division/reports/standard-practice/sp-u-39-w.pdf),
  accounts 236.B and 174.A.
- Insurance: select the policy's **effective month**, not necessarily the
  payment month. Wat debits insurance expense (684) at twelve month ends.
  Month ends strictly before the bank or owner payment credit the configured
  insurance payable (231). On the payment date one entry debits that payable
  and credits prepaid insurance (174) for the total accrued. Month ends on
  or after payment credit prepaid insurance directly.

For example, add the following account to `ledger_accounts` and the `liability`
field to the **existing** insurance rule in `wat.yaml`, then run `wat check`:

```yaml
ledger_accounts:
  - Liability:231.002:Payable:Insurance

recognition_rules:
  - kind: insurance
    asset: Asset:174.001:Prepaid:Insurance
    expense: Expense:684.000:Insurance:General
    liability: Liability:231.002:Payable:Insurance
    billing_check: monthly_expense
```

For a new insurance schedule with a month end before payment, both the CLI
and F5 require the payable. Neither `--method asset` nor `--acknowledge`
bypasses that requirement. Adding a payable does not change posted schedules.

The required posting accounts must be declared. The
amount is divided in whole cents, with extra cents going to the earliest
months. F5 previews the automatic accounting method without a method selector.
The preview shows one row per monthly expense. Any payment-day clearing of
accrued tax or insurance appears separately; it is not another expense. **F4** toggles the
full posting details, including exact account names and the source ID.
Warnings remain visible in both views (`NO_COLOR=1` omits styling).
Use PgUp/PgDn to scroll. Changing the
inputs clears any warning acknowledgment; only **Apply schedule** posts.
The preview lists the dated debit and credit entries, not a second
month-by-month asset balance forecast. It warns if the asset would go negative,
if existing activity may already recognize the cost, or if coverage overlaps
applied billing. Warnings require explicit acknowledgment; cancel if the
costs were already recognized.

```sh
wat spread TRANSACTION-ID --account Asset:174.001:Prepaid:Insurance --coverage 2023-11
wat spread TRANSACTION-ID --account Asset:174.001:Prepaid:Insurance --coverage 2023-11 --apply
```

The first command previews without writing. Wat shows where it will insert
the lock automatically; do not paste it into the journal. The second
command calculates and saves directly from the current books.

When the preview says **No warnings**, use `--apply` to save. If a release
would put the prepaid asset in credit, check the projected balance and date
against the coverage and source dates. For prior activity or overlapping
bills, confirm that the expense won't be counted twice. Use
`--apply --acknowledge` only after resolving those questions. **Already
recorded** means no action is needed.

`--method asset` can override the bank-funded tax default. Existing schedules
retain their recorded accounting method. In the
[year-directory layout](#yearly-journals), the target is the source entry year's
`synthetic.journal`. An already-applied schedule is displayed, not duplicated. Missing or
changed entries in a partially present schedule require manual reconciliation.
The expense billing policy and prior bills are unchanged.

### Rebuild manual releases and dependent assessments

For historical reconstruction, stop Wat, back up the whole workspace, and
record the cutoff dates, markup, policy and customer balances before editing.
Keep issued statements, payments, original prepaid debits and later settlements.

1. Set aside the affected assessment batches and all later batches, including
   their cutoff markers and expense evidence. Remove only the manual releases
   being replaced. Preserve unrelated entries and verified schedules.
2. Give each source entry a unique `id` and run `wat check` to refresh the
   master. Preview and apply each spread separately. Verify coverage against
   the original documents: a January policy funded in February should show a
   January accrual and a February clearing, not a second insurance expense.
3. Run `wat check`. Preview and apply `wat billing close` in chronological
   order with the original markup and policy. Use `--from` for the first
   cutoff if no earlier cutoff remains, then only `--through` for each next
   cutoff. Use `--apply` to record each batch. Compare expense totals
   and customer balances against the backup: month-end timing and cent
   rounding can move costs across cutoffs even when annual totals agree.

### Amortization markers

The marker belongs to the prepaid posting selected by `--account`, not to
the transaction header:

```journal
    Bank:131.200:Checking  $-120.00
    Asset:174.001:Prepaid:Insurance  $120.00
        ; amortization: 2023-11 asset CHECKSUM
```

The fields are coverage start, accounting method and checksum. Each
generated entry has just one annotation:

```journal
2023-11-30 Journal | Monthly amortization 2023-11
    ; amortizes: insurance-payment 1 1/12
    Expense:684.000:Insurance:General  $10.00
    Asset:174.001:Prepaid:Insurance  $-10.00
```

`insurance-payment` is the source `id`, `1` is the schedule within that
entry, and `1/12` is the month within the policy. Tax schedules use six
months. `clear` in place of `1/12` means the funding-day clearing of
accrued liability; it consumes no expense month.

Move the comment with the posting when reordering. The SHA-256 checksum
covers the payment ID, dates, statement row identity, all accounts and amounts in
cents (including repeated postings), the selected debit, coverage, method
and expected schedule entries. It does not depend on posting order, payee,
memo or filename. Wat verifies each linked entry and rejects a
marker without its schedule. Finished bank reconciliations still lock the
exact transaction. Keep private version history: checksums detect inconsistent
edits, not deliberate rewriting of both records.

Review the proposed marker and schedule before applying. Wat validates both
together. If they share a journal, Wat saves them together. Otherwise, Wat
saves the payment marker first and the schedule second, with a recovery copy
for each file. These two saves are **not atomic**. If Wat reports an incomplete
spread, stop editing, inspect both files and the reported recovery copy,
and restore the payment only after confirming the schedule was not written.
Run `wat check` before previewing again.

### Migrate existing recognition schedules

For `evidence_version: 2` with `recognition-sources.journal` or numbered
`recognition-lock-N` comments, stop Wat and back up the books. Keep any
old evidence file in place. Do not reorder numbered locks before migration.

`wat check` and normal use require a posting lock for every recorded schedule,
even during a partial migration. Only `wat recognition-markers` reads the old
evidence to generate migration instructions.

1. Run `wat recognition-markers`. This read-only report verifies the old
   evidence and schedules, then prints the journal path, line, payment ID
   and exact comment for each missing marker. It does not refresh the master.
2. In the **original payment**, insert each indented comment directly below
   the indicated prepaid account and amount. Remove the old numbered comment
   if instructed. Use the ID to find the payment as line numbers shift.
   Leave the synthetic entries unchanged: their old `recognition-posting`
   numbers identify the original schedules after migration.
3. Rerun `wat recognition-markers`. Only when it reports no missing markers,
   archive `recognition-sources.journal` if present outside the workspace,
   then run `wat check`. Do not include the archive or reapply the spreads.

## Revise working entries

Choose **Review / revise journal (2)** and Enter on a working entry to reopen it
in the structured form. Change payee, description, memo, receipts, counteraccounts,
amounts, or split postings as appropriate, then **F2** saves the revision and
returns to the list. Esc / Back opens a discard confirmation for the unsaved revision.
Recorded statement rows can also be revised directly from their statement list.

The journal browser is a chronological one-row table. When bank accounts are
configured, **Bank change** and the running **Bank balance** are right-aligned
and computed independently for each account. With multiple accounts, the table
also identifies the affected bank account. All dated activity is shown and
contributes to the running balances. Press `/` to search names, aliases, dates,
IDs, receipt paths, approvals or memos, then Enter to return to the table; Esc in the search field clears
the filter. Up/Down selects a row, Enter revises it, and Esc or `q` returns
to the menu. These key instructions appear once in the footer rather than on
every transaction.

Manual and bank journals are writable; `capital.journal` is read-only.
Revisions replace the entry in its original source journal,
even if you correct a date. They never move an entry between years.
Entries in other included journals remain read-only.
Existing books are not migrated or changed just by opening this screen.
Deletion and period closing are not implemented. A transaction becomes
reconciled only through the explicit Finish action described above; reopening
removes that checkpoint without reversing journal entries.

A revision preserves the transaction's stable `id`, replaces only its original
source range, and leaves all bytes outside that range intact. It never appends
a duplicate transaction. Transaction-level notes, additional comment tags
and posting amortization markers are retained. IDs must be nonempty and unique
across the included books. Entries using features the structured form cannot
preserve, such as other posting annotations, cleared/pending status, secondary dates, transaction codes,
prices, or balance assertions, remain read-only rather than losing information.
F4 is still available once an entry has been opened for revision.

For statement-linked entries, bank account, bank date, signed bank amount,
and the statement `receipt` must stay unchanged. Revisions are
checked against the cached source row. Counteraccounts and splits remain
editable, and future suggestions read the revised assignments from the journals.
All revisions use the same strict whole-books validation, concurrent-change
checks, atomic replacement, and recovery-copy mechanism as new entries.

## Use the terminal

Select a menu item with arrows and Enter, or its numbered shortcut. In transaction
entry, Up/Down always move vertically between inputs, staying in the account or
amount column across posting rows, even with suggestions open. Tab/Shift-Tab
step through fields and buttons in order: account, amount, next account, next
amount. Moving away from a field never accepts a suggestion.

Payee and description suggest case-insensitive text matches from existing
transactions across all included journals, including earlier years. Payee
suggestions also include registry canonical names; typing an alias suggests its canonical name.
With the registry enabled, historical labels use canonical names without changing
the original transactions.
Suggestions refresh when you start a new transaction; no separate history database is kept.
Account suggestions come from declared local accounts that resolve through the
configured CPUC chart. Start with digits to match the CPUC-number prefix (`13`
matches `131.200`, but not a `13` later in a local name); start with other text to
search the local account and its formal CPUC designation, ignoring case.

Use **Ctrl-N/Ctrl-P** to cycle suggestions and **Enter** to accept the highlighted
suggestion. On an account field with no filtered suggestions—including an
existing full account in the revision form—Enter opens the available
account list without clearing the current value. Up/Down moves within that
explicit chooser and Enter accepts; Tab leaves the field. On other fields,
Enter without suggestions advances. You can also type complete values directly.
New posting accounts start blank rather than silently selecting the first chart
account.

For **statement withdrawals**, account search and the Enter list omit customer
receivables and their subaccounts. Deposits and manual journal entries still
offer them. This is a display filter, not a posting restriction: **F3** still
lets you select a specific service account for a refund or correction.

Transactions accept any number of posting rows with account and amount columns,
each with a declared account and a signed USD amount:
positive is a debit, negative is a credit. Use `125.00` or `-125.00`, without a
currency symbol or grouping separators. The signed sum must be zero.
The live balance stays below the posting area and shows the signed amount still
needed: entering `-100` shows `+100.00 USD (debit)` to balance; adding `+40`
changes that to `+60.00`. Blank amounts are ignored while drafting, but invalid
amounts or overflow show an explicit unavailable-balance message rather than an
incorrect total. A balanced amount total alone does not mean the entry is valid.

Enter the actual transaction date in `YYYY-MM-DD` form. Enter the payee,
description, optional memo and receipts. The form renders new entries
as `PAYEE | DESCRIPTION`; `wat check` also accepts a payee alone.
The payee must be declared in the books, through `payees.yaml` when enabled,
through manual `books/payees.journal` declarations otherwise, or through
the account registry. Both the structured form and ledger-text editor check
the proposed transaction's payee, not unrelated historical entries. Use
`wat check` to audit the whole journal.
New manual entries receive a stable random `id` tag. Memo, approval and receipt fields cannot contain
commas; fields cannot contain control characters. Payee/description cannot
contain journal delimiters `;` or `|`.

The action bar stays visible even when posting rows scroll. Its button order is
**Save (F2)**, **Add posting**, **Remove last posting**, then **Back (Esc)**, so
Tab from the last posting amount focuses Save in both new and revised entries.
**Esc** or **Back (Esc)** returns to the calling list or menu after confirming that unsaved work should be
discarded. Press **Esc again** to discard changes and leave the transaction page.
Choose **Keep editing** (the default button) to retain the draft.

**F2** or **Save (F2)** saves directly from the form, without a separate preview
step. Save validates the complete proposed books
with `hledger check --strict`, then appends a new entry or replaces the selected
working entry while preserving bytes outside it. Going back does not change the
journals. A repeated Save of the same draft cannot post it twice.

Press **F4** from the entry form or preview to edit the unsaved transaction's
Ledger text in an external editor. `wat` uses `$VISUAL`, then `$EDITOR`, then
`vi`. Quoted executable paths and arguments are supported, for example
`EDITOR='vim -f'`; shell expansions, pipelines, and redirections are not run.
Editors must wait until editing finishes (use `--wait` for editors that require
it).

The editor receives a private temporary file, never the live journal. F4 works
even before the form is complete: fill in the date, payee, and postings in the
editor. A commented cheatsheet below the draft shows posting syntax and the
current declared account names for copy/paste. Lines beginning `; wat-help: `
are temporary and removed before preview or save, even if the editor exits
unsuccessfully. Write your own comments without that reserved prefix to retain
them. Edit the transaction above the cheatsheet, not within it.

Keep the generated `id` tag unchanged. Only one transaction with a valid date
and regular `$` postings is accepted; journal directives are not allowed.
hledger parses the edited text and validates it against the complete books.
Closing the editor returns to an exact-text preview, not an automatic save.
Invalid edits can be reopened without losing their text.

After editing text, use F4 again to revise it or Save to post it. Returning to
the structured form requires explicit confirmation to discard the text edits;
the tool does not round-trip or silently simplify manually edited journal text.
The temporary file is removed after the editor exits.

```sh
go run ./cmd/wat --config wat/wat.yaml check
go run ./cmd/wat --config wat/wat.yaml report journal
go run ./cmd/wat --config wat/wat.yaml report trial-balance
go run ./cmd/wat --config wat/wat.yaml report balance-sheet
go run ./cmd/wat --config wat/wat.yaml report income-statement
```

Reports cover all dates currently in the books. The balance sheet uses hledger's
`balancesheetequity`, showing assets, liabilities, and equity. Its Net line
reflects unclosed income/expense balances; displaying the report does not post a
closing entry to equity.
With the account registry enabled, **Reports → balance-sheet** and `wat report
balance-sheet` show the customer name and connection beside each service
receivable, credit, and deposit balance. Balances on closed services stay
with the original customer. The ledger account paths and amounts are unchanged.

The journals remain usable directly:

```sh
hledger -f wat/generated/books.journal
hledger-ui -f wat/generated/books.journal
```

The structured revision workflow handles supported working entries. For
arbitrary manual journal changes, quit `wat`, use your editor, and run `wat check`
before reopening the workspace.
Reports are hledger's presentation, not a second Go accounting interpretation.
No entire journal is round-tripped through a parser or reformatted.

## File safety and recovery

Save validates private temporary copies, retains a synced `.wat-backup-*` recovery
copy beside the writable journal, and atomically replaces the journal. Recovery
copies are not included by the books' explicit includes; retain them according
to your backup policy. Local recovery copies are not off-device backups.

A draft snapshots every included journal. Changes to their contents, permissions,
or include set cause Save to fail: cancel and reopen the transaction. Cooperative
`wat` writers use an exclusive `<target-journal>.wat-lock` file during save.
After a crash, inspect the journal and ensure no other writer is active before
removing a stale lock.

External editors do not honor that lock. Changes are rechecked immediately before
replacement, but there is no cross-program filesystem compare-and-swap: do not
edit the books concurrently with a save.

Passing `wat check` establishes syntax, declared accounts/commodities/payees,
posting account depth, balance
assertions, and balanced entries, not correct classification, completeness,
regulatory compliance, or a new bank reconciliation. Existing reconciliation
checkpoint integrity is verified when the books open. There is no implicit
balancing adjustment or year-close operation.
