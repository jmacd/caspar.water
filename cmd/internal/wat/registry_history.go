package wat

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
)

type customerPosting struct {
	tx                        journalTransaction
	service, connection, role string
	change, balance           int64
	location, postingAccount  string
}

type customerHistory struct {
	account          Account
	opening, closing map[string]int64
	rows             []customerPosting
	files            map[string]fileState
}

// Partial names are for read-only history, not for choosing an account to modify.
func (r AccountRegistry) historyAccount(selector string) (Account, error) {
	query := payeeKey(selector)
	if query == "" {
		return Account{}, fmt.Errorf("enter part of a customer name or an account ID")
	}
	if id := strings.ToUpper(query); registrySelectorID.MatchString(id) {
		return r.Account(id)
	}
	var exact, partial []Account
	for _, a := range r.Accounts {
		name := payeeKey(a.Payee)
		if name == query {
			exact = append(exact, a)
		} else if strings.Contains(name, query) {
			partial = append(partial, a)
		}
	}
	matches := partial
	if len(exact) > 0 {
		matches = exact
	}
	switch len(matches) {
	case 0:
		return Account{}, fmt.Errorf("no customer matches %q; try a shorter name or run 'wat account browse --plain'", selector)
	case 1:
		return matches[0], nil
	}
	var choices strings.Builder
	for _, a := range matches {
		fmt.Fprintf(&choices, "\n  %s (%s)", a.Payee, a.ID)
	}
	return Account{}, fmt.Errorf("%q matches several customers; use a more specific name or one of these IDs:%s", selector, choices.String())
}

func (b *Books) customerHistory(selector, from, asOf string) (*customerHistory, error) {
	if asOf != "" && !validServiceDate(asOf) {
		return nil, fmt.Errorf("as-of must be a valid YYYY-MM-DD date before 9999-12-31")
	}
	if from != "" && (!validServiceDate(from) || (asOf != "" && from > asOf)) {
		return nil, fmt.Errorf("from must be a valid YYYY-MM-DD date on or before as-of")
	}
	registry, err := b.ReadAccountRegistry()
	if err != nil {
		return nil, err
	}
	account, err := registry.historyAccount(selector)
	if err != nil {
		return nil, err
	}
	return b.accountActivity(registry, account, registry.Services, from, asOf)
}

// Customer history combines services by role. A statement supplies just one
// service so its opening and running balances never include another connection.
func (b *Books) accountActivity(registry AccountRegistry, account Account, services []Service, from, asOf string) (*customerHistory, error) {
	files, err := b.snapshot()
	if err != nil {
		return nil, err
	}
	args := []string{"--strict"}
	if asOf != "" {
		args = append(args, "--end", billingDay(asOf, 1))
	}
	txs, err := b.transactions(b.Config.Journal, args...)
	if err != nil {
		return nil, err
	}
	// Journal lines opened from the table must be from the same books as its balances.
	snapshot := Draft{books: b, files: files, inputs: b.inputStates()}
	if err := snapshot.unchanged(); err != nil {
		return nil, err
	}
	if err := checkServiceTransactions(&registry, txs); err != nil {
		return nil, err
	}
	slices.SortStableFunc(txs, func(a, b journalTransaction) int { return strings.Compare(a.Date, b.Date) })
	h := &customerHistory{account: account, opening: map[string]int64{}, closing: map[string]int64{}, files: files}
	type ownedRole struct {
		serviceAccountRole
		service, connection string
	}
	var roles []ownedRole
	for _, s := range services {
		if s.Account != account.ID {
			continue
		}
		c, err := registry.Connection(s.Connection)
		if err != nil {
			return nil, err
		}
		for _, role := range s.roles() {
			roles = append(roles, ownedRole{role, s.ID, c.Name})
			h.opening[role.name], h.closing[role.name] = 0, 0
		}
	}
	// Match the customer's posting, not the transaction payee or the whole bank deposit.
	for _, tx := range txs {
		for _, p := range tx.Postings {
			for _, role := range roles {
				if !accountWithin(p.Account, role.account) {
					continue
				}
				change, err := usdAmountsCents(p.Amounts)
				if err != nil {
					return nil, fmt.Errorf("%s %s: %w", tx.Date, p.Account, err)
				}
				balance, err := addBillingCents(h.closing[role.name], change)
				if err != nil {
					return nil, err
				}
				h.closing[role.name] = balance
				if tx.Date < from {
					h.opening[role.name] = balance
					break
				}
				path := b.transactionFile(tx)
				if _, ok := files[path]; !ok {
					return nil, fmt.Errorf("%s %s: missing journal source", tx.Date, p.Account)
				}
				rel, err := filepath.Rel(b.Config.root, path)
				if err != nil {
					return nil, err
				}
				h.rows = append(h.rows, customerPosting{
					tx: tx, service: role.service, connection: role.connection, role: role.name, postingAccount: p.Account,
					change: change, balance: balance, location: fmt.Sprintf("%s:%d", filepath.ToSlash(rel), tx.Source[0].Line),
				})
				break
			}
		}
	}
	return h, nil
}

func (b *Books) CustomerHistory(selector, from, asOf string) (string, error) {
	h, err := b.customerHistory(selector, from, asOf)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Customer history: %s (%s)", h.account.Payee, h.account.ID)
	if from != "" {
		fmt.Fprintf(&out, " from %s", from)
	}
	if asOf != "" {
		fmt.Fprintf(&out, " through %s", asOf)
	}
	out.WriteByte('\n')
	if len(h.closing) == 0 {
		return out.String() + "No services.\n", nil
	}
	fmt.Fprintln(&out, "Opening:", directoryBalances(h.opening))
	if len(h.rows) == 0 {
		out.WriteString("No postings in this period.\n")
	} else {
		table := tabwriter.NewWriter(&out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(table, "Date\tConnection\tService\tRole\t      Change\t     Balance\tSource\tDescription")
		for _, row := range h.rows {
			fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%12s\t%12s\t%s\t%s\n", row.tx.Date, row.connection,
				row.service, row.role, closeUSD(row.change), closeUSD(row.balance), row.location, row.tx.Description)
		}
		if err := table.Flush(); err != nil {
			return "", err
		}
	}
	fmt.Fprintln(&out, "Closing:", directoryBalances(h.closing))
	return out.String(), nil
}
