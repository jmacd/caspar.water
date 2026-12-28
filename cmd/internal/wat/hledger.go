package wat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type Books struct {
	Config                 Config
	binary                 string
	chart                  accountChart
	chartStates            map[string]fileState
	quickBooksRegisterYear map[int][]quickBooksRecord
	statementInbox         map[string]string // PDF fingerprint to workspace-relative path
	registry               *AccountRegistry
	registryState          fileState
	registryError          error
	payeeRegistry          *PayeeRegistry
	payeeRegistryState     fileState
}

type ledgerAmount struct {
	Cost      json.RawMessage `json:"acost"`
	CostBasis json.RawMessage `json:"acostbasis"`
	Commodity string          `json:"acommodity"`
	Quantity  struct {
		Mantissa json.Number `json:"decimalMantissa"`
		Places   int         `json:"decimalPlaces"`
	} `json:"aquantity"`
}

type journalTransaction struct {
	receipts    []receipt
	installment string
	cutoff      bool
	Code        string  `json:"tcode"`
	Status      string  `json:"tstatus"`
	Comment     string  `json:"tcomment"`
	Date2       *string `json:"tdate2"`
	Source      []struct {
		Name   string `json:"sourceName"`
		Line   int    `json:"sourceLine"`
		Column int    `json:"sourceColumn"`
	} `json:"tsourcepos"`
	Date        string      `json:"tdate"`
	Description string      `json:"tdescription"`
	Tags        [][2]string `json:"ttags"`
	Postings    []struct {
		Status    string          `json:"pstatus"`
		Comment   string          `json:"pcomment"`
		Date      *string         `json:"pdate"`
		Date2     *string         `json:"pdate2"`
		Tags      [][2]string     `json:"ptags"`
		Assertion json.RawMessage `json:"pbalanceassertion"`
		Original  json.RawMessage `json:"poriginal"`
		Account   string          `json:"paccount"`
		Type      string          `json:"ptype"`
		Amounts   []ledgerAmount  `json:"pamount"`
	} `json:"tpostings"`
}

func (b *Books) transactions(journal string, options ...string) ([]journalTransaction, error) {
	output, err := b.run(journal, append([]string{"print", "--output-format=json"}, options...)...)
	if err != nil {
		return nil, err
	}
	txs, err := decodeTransactions(output)
	if err != nil {
		return nil, err
	}
	for i := range txs {
		if err := txs[i].expandAnnotations(); err != nil {
			return nil, fmt.Errorf("%s: %w", b.transactionLocation(txs[i]), err)
		}
	}
	return txs, nil
}

func decodeTransactions(output string) ([]journalTransaction, error) {
	var transactions []journalTransaction
	if err := json.Unmarshal([]byte(output), &transactions); err != nil {
		return nil, fmt.Errorf("decode hledger transactions: %w", err)
	}
	if transactions == nil {
		return nil, fmt.Errorf("decode hledger transactions: expected a transaction array")
	}
	for i := range transactions {
		tx := &transactions[i]
		links, err := receiptLinks(tx.Tags)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", tx.Date, tx.Description, err)
		}
		tx.receipts = links
	}
	return transactions, nil
}

type openMode int

const (
	refreshWorkspace openMode = iota
	preparedWorkspace
	markerMigration
)

func Open(cfg Config) (*Books, error) {
	return openBooks(cfg, refreshWorkspace)
}

// OpenPrepared never refreshes declarations or creates missing journals.
func OpenPrepared(cfg Config) (*Books, error) {
	return openBooks(cfg, preparedWorkspace)
}

func openBooks(cfg Config, mode openMode) (*Books, error) {
	binary, err := exec.LookPath("hledger")
	if err != nil {
		return nil, fmt.Errorf("wat requires hledger on PATH: %w", err)
	}
	chart := accountChart{byNumber: make(map[string]chartAccount)}
	chartStates := make(map[string]fileState, len(cfg.ChartDefs))
	origins := make(map[string]string)
	for _, path := range cfg.ChartDefs {
		state, err := readNonsymlinkFileState(path, "account chart definition")
		if err != nil {
			return nil, err
		}
		definition, err := parseAccountChartFile(path, state.data)
		if err != nil {
			return nil, fmt.Errorf("load chart definition %s: %w", path, err)
		}
		numbers := make([]string, 0, len(definition.byNumber))
		for number := range definition.byNumber {
			numbers = append(numbers, number)
		}
		slices.Sort(numbers)
		for _, number := range numbers {
			account := definition.byNumber[number]
			if prior, exists := chart.byNumber[number]; exists {
				return nil, fmt.Errorf(
					"chart definition %s duplicates CPUC account %s "+
						"from %s (%s:%s:%s and %s:%s:%s)",
					path,
					number,
					origins[number],
					prior.Category,
					prior.Number,
					prior.Name,
					account.Category,
					account.Number,
					account.Name,
				)
			}
			chart.byNumber[number] = account
			origins[number] = path
		}
		chartStates[path] = state
	}
	var registry *AccountRegistry
	var registryState fileState
	if cfg.AccountRegistry {
		registry, registryState, err = loadAccountRegistry(cfg, chart)
		if err != nil {
			return nil, err
		}
		if err := registry.checkConfirmationVersion(cfg.EvidenceVersion); err != nil {
			return nil, err
		}
		cfg.registryAccounts = registry.accounts()
		cfg.registryPayees = registry.payees()
	}
	var payeeRegistry *PayeeRegistry
	var payeeState fileState
	if cfg.PayeeRegistry {
		payeeState, err = readNonsymlinkFileState(cfg.PayeeRegistryFile, "payee registry")
		if err != nil {
			return nil, err
		}
		payeeRegistry, err = decodePayeeRegistry(payeeState.data, cfg.registryPayees)
		if err != nil {
			return nil, err
		}
		cfg.payeeDeclarations = payeeRegistry.declarations()
	}
	for _, name := range cfg.postingAccounts() {
		account, _ := parsePostingAccount(name)
		if _, err := chart.resolve(account); err != nil {
			return nil, err
		}
	}
	for _, bank := range cfg.BankAccounts {
		account, _ := parsePostingAccount(bank.Account)
		if _, err := chart.resolve(account); err != nil {
			return nil, err
		}
	}
	books := &Books{
		Config: cfg, binary: binary, chart: chart, chartStates: chartStates,
		quickBooksRegisterYear: make(map[int][]quickBooksRecord),
		registry:               registry, registryState: registryState,
		payeeRegistry: payeeRegistry, payeeRegistryState: payeeState,
	}
	prepare := verifyBillingWorkspace
	if mode == refreshWorkspace {
		prepare = prepareWorkspace
	}
	if err := prepare(cfg); err != nil {
		return nil, err
	}
	if cfg.EvidenceVersion == readableEvidenceVersion {
		if _, err := books.rawReconciliationCheckpoints(); err != nil {
			return nil, fmt.Errorf("verify reconciliations: %w", err)
		}
		files, err := books.snapshot()
		if err != nil {
			return nil, err
		}
		if _, included := files[filepath.Join(cfg.root, recognitionSourcesFile)]; included {
			return nil, fmt.Errorf("%s must not be included in the books", recognitionSourcesFile)
		}
		// The migration report verifies its own snapshot before emitting any locks.
		if mode != markerMigration {
			txs, err := books.transactions(cfg.Journal)
			if err != nil {
				return nil, err
			}
			if err := books.validateReadableRecords(txs, false); err != nil {
				return nil, err
			}
		}
	}
	if err := books.checkSyntax(cfg.Journal); err != nil {
		return nil, err
	}
	if _, err := books.snapshot(); err != nil {
		return nil, err
	}
	accounts, err := books.Accounts()
	if err != nil {
		return nil, err
	}
	for _, bank := range cfg.BankAccounts {
		if !slices.Contains(accounts, bank.Account) {
			return nil, fmt.Errorf("configured bank account must be a declared local posting account: %q", bank.Account)
		}
	}
	if err := books.verifyStatementAccounts(); err != nil {
		return nil, fmt.Errorf("verify statement accounts: %w", err)
	}
	if err := books.verifyReconciliations(); err != nil {
		return nil, fmt.Errorf("verify reconciliations: %w", err)
	}
	if registry != nil {
		if err := books.checkAccountPayees(*registry); err != nil {
			return nil, err
		}
	}
	return books, nil
}

func (b *Books) run(journal string, args ...string) (string, error) {
	return b.runInput(journal, nil, args...)
}

func (b *Books) runInput(journal string, input []byte, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	arguments := append([]string{"--no-conf", "--file", journal, "--color=no", "--pager=no"}, args...)
	command := exec.CommandContext(ctx, b.binary, arguments...)
	command.Dir = b.Config.root
	if input != nil {
		command.Stdin = bytes.NewReader(input)
	}
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("hledger %s: %w", strings.Join(args, " "), ctx.Err())
		}
		return "", fmt.Errorf("hledger %s: %w\n%s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func (b *Books) Check() error {
	transactions, err := b.validatedJournal()
	if err != nil {
		return err
	}
	return b.checkAccruals(transactions)
}

// Service operations require a sound ledger even while unrelated vendor
// receipts or settlements are still being worked through.
func (b *Books) checkIntegrity() error {
	_, err := b.validatedJournal()
	return err
}

func (b *Books) validatedJournal() ([]journalTransaction, error) {
	if err := b.checkInputs(); err != nil {
		return nil, err
	}
	accounts, err := b.Accounts()
	if err != nil {
		return nil, err
	}
	if b.registry != nil {
		if err := b.checkAccountPayees(*b.registry); err != nil {
			return nil, err
		}
	}
	journal := b.Config.Journal
	if err := b.checkSyntax(journal); err != nil {
		return nil, err
	}
	transactions, err := b.transactions(journal)
	if err != nil {
		return nil, err
	}
	if b.Config.EvidenceVersion == readableEvidenceVersion || hasCompactRecords(transactions) {
		if err := b.validateReadableRecords(transactions, true); err != nil {
			return nil, err
		}
	} else if hasFinalAssessment(transactions) {
		if _, _, err := b.billingRecords(transactions); err != nil {
			return nil, err
		}
	}
	if err := checkPostingAccounts(transactions, accounts); err != nil {
		return nil, err
	}
	if err := checkTransactionDescriptions(transactions); err != nil {
		return nil, err
	}
	if err := checkServiceTransactions(b.registry, transactions); err != nil {
		return nil, err
	}
	_, err = b.run(journal, "check", "--strict", "payees")
	if err != nil {
		return nil, b.payeeFailure(err, transactions)
	}
	return transactions, nil
}

func (b *Books) checkSyntax(journal string) error {
	_, err := b.run(journal, "check", "--strict")
	return err
}

func (b *Books) declaredAccounts() ([]string, error) {
	text, err := b.run(b.Config.Journal, "accounts", "--declared", "--flat")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("no declared accounts; add account declarations to the journal")
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n"), nil
}

func (b *Books) declaredPayees() ([]string, error) {
	text, err := b.run(b.Config.Journal, "payees", "--declared")
	if err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	payees := strings.Split(text, "\n")
	seen := make(map[string]bool, len(payees))
	for index, payee := range payees {
		if payee == "" ||
			strings.TrimSpace(payee) != payee ||
			!singleLine(payee) ||
			strings.ContainsAny(payee, ";|") {
			return nil, fmt.Errorf("declared payee %d has an invalid name", index+1)
		}
		if seen[payee] {
			return nil, fmt.Errorf("declared payee %q is duplicated", payee)
		}
		seen[payee] = true
	}
	slices.Sort(payees)
	return payees, nil
}

func (b *Books) Accounts() ([]string, error) {
	accounts, err := b.PostingAccounts()
	if err != nil {
		return nil, err
	}
	posting := make([]string, 0, len(accounts))
	for _, account := range accounts {
		posting = append(posting, account.Name)
	}
	return posting, nil
}

func checkPostingAccounts(transactions []journalTransaction, accounts []string) error {
	for _, tx := range transactions {
		for _, posting := range tx.Postings {
			if !slices.Contains(accounts, posting.Account) {
				return fmt.Errorf("%s %s: posting account %q must be a declared Category:xxx.yyy:LocalName account; revise this entry", tx.Date, tx.Description, posting.Account)
			}
		}
	}
	return nil
}

func (b *Books) Report(name string) (string, error) {
	if err := b.checkInputs(); err != nil {
		return "", err
	}
	commands := map[string][]string{
		"journal":          {"print"},
		"trial-balance":    {"balance", "--flat", "--no-elide"},
		"balance-sheet":    {"balancesheetequity"},
		"income-statement": {"incomestatement"},
	}
	args, ok := commands[name]
	if !ok {
		return "", fmt.Errorf("unknown report %q", name)
	}
	labelCustomers := name == "balance-sheet" && b.registry != nil
	if labelCustomers {
		// Keep full account paths and a stable ASCII column separator.
		args = append(args, "--flat", "--pretty=no")
	}
	text, err := b.run(b.Config.Journal, append(args, "--strict")...)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(text) == "" {
		return "No transactions.\n", nil
	}
	if labelCustomers {
		return b.registry.labelBalanceSheet(text)
	}
	return text, nil
}
