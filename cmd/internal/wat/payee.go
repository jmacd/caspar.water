package wat

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"text/tabwriter"
)

// hledger checks the description prefix as a payee even for unnamed transactions.
var transactionLabels = []string{"Deposit", "Journal"}

func transactionLabel(name string) string {
	name = strings.TrimSpace(name)
	for _, label := range transactionLabels {
		if strings.EqualFold(name, label) {
			return label
		}
	}
	return ""
}

func isTransactionLabel(name string) bool {
	return transactionLabel(name) != ""
}

// Both displays use the exact spellings checked by hledger, not canonical
// suggestions. Keep the original diagnostic available without parsing stderr.
type payeeCheckError struct {
	cause   error
	names   []string
	entries map[string][]string
	hint    string
}

func (e *payeeCheckError) Error() string { return e.cause.Error() }
func (e *payeeCheckError) Unwrap() error { return e.cause }

func (tx journalTransaction) payee() string {
	name, _, _ := strings.Cut(tx.Description, "|")
	return strings.TrimSpace(name)
}

type undeclaredPayee struct{ name string }

func (e *undeclaredPayee) Error() string {
	return fmt.Sprintf("payee %q is not declared; choose an existing payee or declare a new one", e.name)
}

func (d *Draft) requirePayee(name string) error {
	if name == "" {
		return fmt.Errorf("payee is required")
	}
	if _, found := slices.BinarySearch(d.payees, name); !found {
		return &undeclaredPayee{name}
	}
	return nil
}

func withPayeeDeclaration(data []byte, name string) []byte {
	return append(append([]byte(nil), data...), []byte("\npayee "+name+"\n")...)
}

// A declaration is its own save. Advance only the expected declaration files,
// never the transaction snapshots or the byte offsets of an existing revision.
func (d *Draft) declarePayee(name string) (string, bool, error) {
	if err := d.unchanged(); err != nil {
		return "", false, err
	}
	b := d.books
	backup, saved, err := b.DeclarePayee(name)
	if err != nil {
		return backup, saved, err
	}
	if b.payeeRegistry != nil {
		d.inputs[b.Config.PayeeRegistryFile] = b.payeeRegistryState
		d.files[b.Config.Journal] = fileState{data: generatedMaster(b.Config), mode: 0600}
	} else {
		state := d.files[b.Config.Payees]
		state.data = withPayeeDeclaration(state.data, name)
		d.files[b.Config.Payees] = state
	}
	if err := d.unchanged(); err != nil {
		return backup, saved, err
	}
	d.payees, err = b.declaredPayees()
	if err != nil {
		return backup, saved, err
	}
	if err := d.requirePayee(name); err != nil {
		return backup, saved, err
	}
	d.history, err = b.completionHistory()
	return backup, saved, err
}

func (b *Books) payeeFailure(cause error, transactions []journalTransaction) error {
	declared, err := b.declaredPayees()
	if err != nil {
		return errors.Join(cause, err)
	}
	missing := make(map[string][]string)
	for _, tx := range transactions {
		name := tx.payee()
		if _, found := slices.BinarySearch(declared, name); found || name == "" {
			continue
		}
		missing[name] = append(missing[name], tx.Date+"  "+b.transactionLocation(tx))
	}
	if len(missing) == 0 {
		return cause
	}
	for _, entries := range missing {
		slices.Sort(entries)
	}
	hint := "Declare each name with a payee directive in books/payees.journal."
	if b.Config.PayeeRegistry {
		hint = "Add each spelling as a name or alias in payees.yaml with Wat stopped."
	}
	return &payeeCheckError{cause: cause, names: slices.Sorted(maps.Keys(missing)), entries: missing, hint: hint}
}

// CheckReport writes a redirectable correction list but still fails the check.
func (b *Books) CheckReport(out io.Writer, details bool) error {
	err := b.Check()
	var findings auditFindings
	if errors.As(err, &findings) {
		if _, writeErr := fmt.Fprintln(out, findings.Error()); writeErr != nil {
			return errors.Join(err, writeErr)
		}
		return fmt.Errorf("check failed: %d accrual or receipt exceptions", len(findings))
	}
	var missing *payeeCheckError
	if !errors.As(err, &missing) {
		return err
	}
	var report strings.Builder
	fmt.Fprintf(&report, "Undeclared payees (%d)\n\n", len(missing.names))
	table := tabwriter.NewWriter(&report, 0, 0, 2, ' ', 0)
	heading := "First entry (date and source)"
	if details {
		heading = "All entries (date and source)"
	}
	fmt.Fprintln(table, "Payee\tUses\t"+heading)
	for _, name := range missing.names {
		entries := missing.entries[name]
		fmt.Fprintf(table, "%s\t%d\t%s\n", name, len(entries), entries[0])
		if details {
			for _, entry := range entries[1:] {
				fmt.Fprintf(table, "\t\t%s\n", entry)
			}
		}
	}
	if flushErr := table.Flush(); flushErr != nil {
		return errors.Join(err, flushErr)
	}
	fmt.Fprintf(&report, "\n%s\n", missing.hint)
	if _, writeErr := io.WriteString(out, report.String()); writeErr != nil {
		return errors.Join(err, writeErr)
	}
	if details {
		return err
	}
	return errors.New("payee check failed; use check --details for all locations and the original hledger error")
}

func checkTransactionDescriptions(transactions []journalTransaction) error {
	for _, tx := range transactions {
		if transactionLabel(tx.payee()) != "Deposit" {
			continue
		}
		if transactionHasExpense(tx) {
			return fmt.Errorf(
				"%s %s: Deposit transaction must not contain Expense postings",
				tx.Date,
				tx.Description,
			)
		}
		if !transactionHasBank(tx) {
			return fmt.Errorf(
				"%s %s: Deposit transaction requires a Bank posting",
				tx.Date,
				tx.Description,
			)
		}
	}
	return nil
}

func transactionHasExpense(tx journalTransaction) bool {
	for _, posting := range tx.Postings {
		if strings.HasPrefix(posting.Account, "Expense:") {
			return true
		}
	}
	return false
}

func transactionHasBank(tx journalTransaction) bool {
	for _, posting := range tx.Postings {
		if strings.HasPrefix(posting.Account, "Bank:") {
			return true
		}
	}
	return false
}
