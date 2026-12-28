package wat

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const (
	booksDirectory     = "books"
	generatedDirectory = "generated"
	masterJournal      = "books.journal"
	chartJournal       = "chart.journal"
	payeesJournal      = "payees.journal"
	manualJournal      = "manual.journal"
	capitalJournal     = "capital.journal"
	statementsJournal  = "statements.journal"
	syntheticJournal   = "synthetic.journal"
)

var (
	filenameSeparatorPattern = regexp.MustCompile(`[._-]+`)
	localAccountPartPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

const maxStatementTransactionPromptLength = 4000

type Config struct {
	Version            int                     `yaml:"version"`
	Name               string                  `yaml:"name"`
	Shortcuts          shortcutLayout          `yaml:"shortcuts,omitempty"`
	LedgerAccounts     []string                `yaml:"ledger_accounts"`
	BillableExpenses   []string                `yaml:"billable_expenses,omitempty"`
	MonthlyExpenses    []string                `yaml:"monthly_expenses,omitempty"`
	AccrualChecks      AccrualCheckSettings    `yaml:"accrual_checks,omitempty"`
	BillingClasses     map[string]string       `yaml:"billing_classes,omitempty"`
	Billing            *BillingSettings        `yaml:"billing,omitempty"`
	BillingChecks      *BillingCheckSettings   `yaml:"billing_checks,omitempty"`
	EvidenceVersion    int                     `yaml:"evidence_version,omitempty"`
	RecognitionRules   []RecognitionRuleConfig `yaml:"recognition_rules,omitempty"`
	BankAccounts       []BankAccountConfig     `yaml:"bank_accounts"`
	ChartDefPaths      []string                `yaml:"chart_defs,omitempty"`
	AccountRegistry    bool                    `yaml:"account_registry,omitempty"`
	PayeeRegistry      bool                    `yaml:"payee_registry,omitempty"`
	Statement          StatementConfig         `yaml:"statement"`
	Journal            string                  `yaml:"-"`
	ChartDefs          []string                `yaml:"-"`
	Payees             string                  `yaml:"-"`
	yearJournals       []string
	QuickBooksMappings string `yaml:"-"`
	Registry           string `yaml:"-"`
	PayeeRegistryFile  string `yaml:"-"`
	root               string
	configPath         string
	configState        fileState
	registryAccounts   []string
	registryPayees     []string
	payeeDeclarations  []string
}

type BankAccountConfig struct {
	Account string `yaml:"account"`
}

type AccrualCheckSettings struct {
	Prepayments []string `yaml:"prepayments,omitempty"`
	Payables    []string `yaml:"payables,omitempty"`
}

func accountOrChild(account, selector string) bool {
	return account == selector || strings.HasPrefix(account, selector+":")
}

func matchesAccountSelector(account string, selectors []string) bool {
	return slices.ContainsFunc(selectors, func(selector string) bool {
		return accountOrChild(account, selector)
	})
}

func (c Config) validateCheckAccounts() error {
	declared := c.postingAccounts()
	for _, list := range []struct {
		key, category string
		selectors     []string
	}{
		{"monthly_expenses", "Expense", c.MonthlyExpenses},
		{"accrual_checks.prepayments", "Asset", c.AccrualChecks.Prepayments},
		{"accrual_checks.payables", "Liability", c.AccrualChecks.Payables},
	} {
		seen := make(map[string]bool)
		for _, selector := range list.selectors {
			if seen[selector] || !strings.HasPrefix(selector, list.category+":") || !slices.ContainsFunc(declared, func(account string) bool {
				return accountOrChild(account, selector)
			}) {
				return fmt.Errorf("%s: expected a distinct declared %s account or parent, got %q", list.key, list.category, selector)
			}
			seen[selector] = true
		}
	}
	return nil
}

type StatementConfig struct {
	Python             string                       `yaml:"python"`
	APIBase            string                       `yaml:"api_base"`
	APIVersion         string                       `yaml:"api_version"`
	Model              string                       `yaml:"model"`
	OllamaURL          string                       `yaml:"ollama_url,omitempty"`
	TransactionPrompts []StatementTransactionPrompt `yaml:"transaction_prompts,omitempty"`
	QuickBooksRegister string                       `yaml:"-"`
}

type StatementTransactionPrompt struct {
	Payee  string `yaml:"payee" json:"payee"`
	Prompt string `yaml:"prompt" json:"prompt"`
}

func (b *BankAccountConfig) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return fmt.Errorf("bank account must be a Category:xxx.yyy:LocalName string")
	}
	b.Account = node.Value
	return nil
}

func LoadConfig(path string) (Config, error) {
	var cfg Config
	file, err := os.Open(path)
	if err != nil {
		return cfg, fmt.Errorf("open configuration: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		return cfg, fmt.Errorf("read configuration: %w", err)
	}
	info, err := file.Stat()
	if err != nil {
		return cfg, err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var doc struct {
		Config        `yaml:",inline"`
		OldAccounts   yaml.Node `yaml:"accounts"`
		OldManual     yaml.Node `yaml:"manual_journal"`
		OldHistorical yaml.Node `yaml:"historical_journals"`
	}
	if err := decoder.Decode(&doc); err != nil {
		return cfg, fmt.Errorf("decode configuration: %w", err)
	}
	if doc.OldAccounts.Kind != 0 {
		return cfg, fmt.Errorf("%s: rename the top-level accounts key to ledger_accounts; leave accounts in registry.yaml and the reference chart unchanged", path)
	}
	if doc.OldManual.Kind != 0 || doc.OldHistorical.Kind != 0 {
		return cfg, fmt.Errorf("%s: remove manual_journal and historical_journals; Wat now reads books/YYYY/ automatically. Move capitalized.journal to books/YYYY/capital.journal and run wat check", path)
	}
	cfg = doc.Config
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return cfg, fmt.Errorf("configuration must contain exactly one YAML document")
	}
	if cfg.Version != 3 {
		return cfg, fmt.Errorf("unsupported configuration version %d (expected 3)", cfg.Version)
	}
	if cfg.EvidenceVersion != 0 && cfg.EvidenceVersion != readableEvidenceVersion {
		return cfg, fmt.Errorf("unsupported evidence_version %d", cfg.EvidenceVersion)
	}
	if cfg.EvidenceVersion == 0 && cfg.RecognitionRules != nil {
		return cfg, fmt.Errorf("recognition_rules requires evidence_version: 2")
	}
	if strings.TrimSpace(cfg.Name) == "" {
		return cfg, fmt.Errorf("name is required")
	}
	if cfg.Shortcuts != "" && cfg.Shortcuts != "function" && cfg.Shortcuts != laptopShortcuts {
		return cfg, fmt.Errorf("shortcuts: expected function or laptop, got %q", cfg.Shortcuts)
	}
	if strings.TrimSpace(cfg.Statement.APIBase) != "" && strings.TrimSpace(cfg.Statement.OllamaURL) != "" {
		return cfg, fmt.Errorf("statement.api_base and legacy statement.ollama_url cannot both be set")
	}
	promptPayees := make(map[string]bool, len(cfg.Statement.TransactionPrompts))
	for index := range cfg.Statement.TransactionPrompts {
		rule := &cfg.Statement.TransactionPrompts[index]
		rule.Prompt = strings.TrimSpace(rule.Prompt)
		if rule.Payee == "" ||
			strings.TrimSpace(rule.Payee) != rule.Payee ||
			!singleLine(rule.Payee) ||
			strings.ContainsAny(rule.Payee, ";|") {
			return cfg, fmt.Errorf(
				"statement.transaction_prompts[%d].payee must be a nonempty single-line payee name",
				index,
			)
		}
		if promptPayees[rule.Payee] {
			return cfg, fmt.Errorf(
				"statement.transaction_prompts[%d] duplicates payee %q",
				index,
				rule.Payee,
			)
		}
		if !validStatementTransactionPrompt(rule.Prompt) {
			return cfg, fmt.Errorf(
				"statement.transaction_prompts[%d].prompt must contain 1-%d printable characters",
				index,
				maxStatementTransactionPromptLength,
			)
		}
		promptPayees[rule.Payee] = true
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return cfg, err
	}
	cfg.root, err = filepath.EvalSymlinks(filepath.Dir(absolute))
	if err != nil {
		return cfg, fmt.Errorf("resolve configuration directory: %w", err)
	}
	cfg.configPath = filepath.Join(cfg.root, filepath.Base(absolute))
	cfg.configState = fileState{data: data, mode: info.Mode().Perm()}
	cfg.Registry = filepath.Join(cfg.root, "registry.yaml")
	cfg.PayeeRegistryFile = filepath.Join(cfg.root, "payees.yaml")
	if cfg.configPath == cfg.Registry {
		return cfg, fmt.Errorf("configuration must not use the reserved registry.yaml path")
	}
	if cfg.configPath == cfg.PayeeRegistryFile {
		return cfg, fmt.Errorf("configuration must not use the reserved payees.yaml path")
	}
	books := cfg.booksDir()
	cfg.Journal = filepath.Join(cfg.root, generatedDirectory, masterJournal)
	cfg.Payees = filepath.Join(books, payeesJournal)
	cfg.QuickBooksMappings = filepath.Join(cfg.root, "quickbooks-mappings.yaml")
	if cfg.ChartDefPaths == nil {
		cfg.ChartDefPaths = []string{filepath.Join(booksDirectory, chartJournal)}
	}
	if len(cfg.ChartDefPaths) == 0 {
		return cfg, fmt.Errorf("chart_defs must contain at least one path")
	}
	chartDefs := make(map[string]bool, len(cfg.ChartDefPaths))
	for index, path := range cfg.ChartDefPaths {
		if strings.TrimSpace(path) != path ||
			!filepath.IsLocal(path) ||
			filepath.Clean(path) == "." {
			return cfg, fmt.Errorf(
				"chart_defs[%d] must be a workspace-relative file path",
				index,
			)
		}
		resolved := filepath.Join(cfg.root, filepath.Clean(path))
		if chartDefs[resolved] {
			return cfg, fmt.Errorf(
				"chart_defs[%d] duplicates chart definition path %q",
				index,
				path,
			)
		}
		chartDefs[resolved] = true
		cfg.ChartDefs = append(cfg.ChartDefs, resolved)
	}

	accounts := make(map[string]bool)
	identifiers := make(map[string]bool)
	journals := make(map[string]bool)
	for index, name := range cfg.LedgerAccounts {
		account, valid := parsePostingAccount(name)
		if !valid || account.Category == "Bank" {
			return cfg, fmt.Errorf(
				"ledger_accounts[%d] %q must use Asset, Equity, Liability, Expense, or "+
					"Income:xxx.yyy:local-name",
				index,
				name,
			)
		}
		if accounts[name] {
			return cfg, fmt.Errorf("account %q is configured more than once", name)
		}
		accounts[name] = true
	}
	for i, name := range cfg.BillableExpenses {
		account, ok := parsePostingAccount(name)
		if !ok || account.Category != "Expense" {
			return cfg, fmt.Errorf("billable_expenses[%d] must be an exact Expense:xxx.yyy:local-name account: %q", i, name)
		}
		if accounts[name] {
			return cfg, fmt.Errorf("account %q is configured more than once; declare it exactly once across ledger_accounts and billable_expenses", name)
		}
		accounts[name] = true
	}
	if err := cfg.validateCheckAccounts(); err != nil {
		return cfg, err
	}
	for index := range cfg.BankAccounts {
		bank := &cfg.BankAccounts[index]
		account, valid := parsePostingAccount(bank.Account)
		if !valid || account.Category != "Bank" {
			return cfg, fmt.Errorf(
				"bank_accounts[%d] %q must use Bank:xxx.yyy:local-name",
				index,
				bank.Account,
			)
		}
		if accounts[bank.Account] {
			return cfg, fmt.Errorf("bank account %q is configured more than once", bank.Account)
		}
		identifier := normalizeAccountIdentifier(bank.Account[strings.LastIndex(bank.Account, ":")+1:])
		if identifier == "" || identifiers[identifier] {
			return cfg, fmt.Errorf("bank account %q must have a unique final account-identifier component", bank.Account)
		}
		name := bankJournalFilename(bank.Account)
		if journals[name] {
			return cfg, fmt.Errorf(
				"bank account %q journal conflicts with another configured journal",
				bank.Account,
			)
		}
		accounts[bank.Account], identifiers[identifier], journals[name] = true, true, true
	}
	reserved := []string{absolute, cfg.Journal, cfg.Payees, cfg.QuickBooksMappings, cfg.Registry}
	for index, chartDef := range cfg.ChartDefs {
		if slices.Contains(reserved, chartDef) || cfg.isYearJournal(chartDef) || chartDef == filepath.Join(books, manualJournal) {
			return cfg, fmt.Errorf("chart_defs[%d] conflicts with workspace file %s", index, cfg.ChartDefPaths[index])
		}
	}
	cfg.yearJournals, err = cfg.discoverYears()
	if err != nil {
		return cfg, err
	}
	if err := cfg.validateBillingClasses(); err != nil {
		return cfg, err
	}
	if err := cfg.validateRecognitionRules(); err != nil {
		return cfg, err
	}
	if err := cfg.validateBillingChecks(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (c Config) validateBillingClasses() error {
	if c.BillingClasses == nil {
		return nil
	}
	if !c.AccountRegistry {
		return fmt.Errorf("billing_classes requires account_registry: true")
	}
	if len(c.BillingClasses) == 0 {
		return fmt.Errorf("billing_classes must define at least one class when present")
	}
	if c.Billing != nil {
		if err := c.Billing.checkClassConflict(); err != nil {
			return err
		}
	}
	for _, class := range slices.Sorted(maps.Keys(c.BillingClasses)) {
		name := c.BillingClasses[class]
		if !localAccountPartPattern.MatchString(class) {
			return fmt.Errorf("invalid billing class name %q", class)
		}
		account, ok := parsePostingAccount(name)
		if !ok || account.Category != "Income" || !(strings.HasPrefix(account.Number, "460.") || strings.HasPrefix(account.Number, "470.")) {
			return fmt.Errorf("billing class %q: expected an Income:460.xxx or Income:470.xxx posting account, got %q", class, name)
		}
	}
	return nil
}

func (c Config) postingAccounts() []string {
	accounts := append([]string(nil), c.LedgerAccounts...)
	accounts = append(accounts, c.BillableExpenses...)
	seen := make(map[string]bool, len(accounts))
	for _, account := range accounts {
		seen[account] = true
	}
	// Keep class declarations before service accounts, in the same order as before migration.
	for _, account := range append(slices.Sorted(maps.Values(c.BillingClasses)), c.registryAccounts...) {
		if !seen[account] {
			accounts = append(accounts, account)
			seen[account] = true
		}
	}
	return accounts
}

func validStatementTransactionPrompt(prompt string) bool {
	if prompt == "" || utf8.RuneCountInString(prompt) > maxStatementTransactionPromptLength {
		return false
	}
	return !strings.ContainsFunc(prompt, func(r rune) bool {
		return !unicode.IsPrint(r) && r != '\n' && r != '\t'
	})
}

func bankJournalFilename(account string) string {
	parts := strings.Split(account, ":")
	tail := strings.ToLower(strings.Join(parts[2:], "-"))
	tail = filenameSeparatorPattern.ReplaceAllString(tail, "-")
	return "bank-" + tail + ".journal"
}

func (c *Config) SetQuickBooksRegister(path string) error {
	if strings.TrimSpace(path) != path || !singleLine(path) {
		return fmt.Errorf("--quickbooks-register must be a single-line file path")
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".csv", ".xls", ".xlsx":
	default:
		return fmt.Errorf("--quickbooks-register must name a .csv, .xls, or .xlsx file")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve --quickbooks-register: %w", err)
	}
	c.Statement.QuickBooksRegister = absolute
	return nil
}

func validLocalAccountName(name string) bool {
	if strings.TrimSpace(name) != name || !singleLine(name) {
		return false
	}
	parts := strings.Split(name, ":")
	for _, part := range parts[2:] {
		if !localAccountPartPattern.MatchString(part) {
			return false
		}
	}
	return true
}

func (c Config) bankAccount(account string) (BankAccountConfig, bool) {
	for _, bank := range c.BankAccounts {
		if bank.Account == account {
			return bank, true
		}
	}
	return BankAccountConfig{}, false
}

func (c Config) booksDir() string {
	return filepath.Join(c.root, booksDirectory)
}

// The date belongs to the operation (booking, cutoff or payment), not the
// machine clock. Callers supply a validated YYYY-MM-DD.
func (c Config) journalAt(name, date string) string {
	return filepath.Join(c.booksDir(), date[:4], name)
}

var yearDirectoryName = regexp.MustCompile(`^[0-9]{4}$`)

func (c Config) yearFileName(name string) bool {
	switch name {
	case manualJournal, statementsJournal, syntheticJournal, capitalJournal:
		return true
	}
	for _, bank := range c.BankAccounts {
		if name == bankJournalFilename(bank.Account) {
			return true
		}
	}
	return false
}

func (c Config) isYearJournal(path string) bool {
	dir := filepath.Dir(path)
	return filepath.Dir(dir) == c.booksDir() && yearDirectoryName.MatchString(filepath.Base(dir)) && c.yearFileName(filepath.Base(path))
}

func (c Config) discoverYears() ([]string, error) {
	dir := c.booksDir()
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list yearly journals: %w", err)
	}
	var paths, unknown, flat []string
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if !yearDirectoryName.MatchString(entry.Name()) {
			switch entry.Name() {
			case payeesJournal, masterJournal, "accounts.journal", "account-payees.journal":
				continue // Manual payee declarations or former generated files.
			}
			if (filepath.Ext(path) != ".journal" && filepath.Ext(path) != ".ledger") || slices.Contains(c.ChartDefs, path) {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return nil, err
			}
			if !info.Mode().IsRegular() || info.Size() != 0 {
				flat = append(flat, filepath.Join(booksDirectory, entry.Name()))
			}
			continue
		}
		if !entry.IsDir() {
			return nil, fmt.Errorf("year must be a nonsymlink directory: %s", path)
		}
		children, err := os.ReadDir(path)
		if err != nil {
			return nil, fmt.Errorf("list journals in %s: %w", path, err)
		}
		for _, child := range children {
			name := child.Name()
			if filepath.Ext(name) != ".journal" && filepath.Ext(name) != ".ledger" {
				continue
			}
			target := filepath.Join(path, name)
			if !child.Type().IsRegular() {
				return nil, fmt.Errorf("yearly journal must be a nonsymlink regular file: %s", target)
			}
			if !c.yearFileName(name) {
				unknown = append(unknown, filepath.Join(booksDirectory, entry.Name(), name))
				continue
			}
			paths = append(paths, target)
		}
	}
	if len(flat) != 0 || len(unknown) != 0 {
		var msg strings.Builder
		if len(flat) != 0 {
			fmt.Fprintf(&msg, "Flat journals would be omitted; move their entries into books/YYYY/:\n  %s\n", strings.Join(flat, "\n  "))
		}
		if len(unknown) != 0 {
			fmt.Fprintf(&msg, "Unrecognized year journals:\n  %s\n", strings.Join(unknown, "\n  "))
		}
		msg.WriteString("Use manual.journal, statements.journal, synthetic.journal, capital.journal or a configured bank filename:\n")
		for _, bank := range c.BankAccounts {
			fmt.Fprintf(&msg, "  %s -> %s\n", bank.Account, bankJournalFilename(bank.Account))
		}
		msg.WriteString("Run wat check to rebuild generated/books.journal before retrying.")
		return nil, fmt.Errorf("%s", msg.String())
	}
	return paths, nil
}

func (c Config) checkYears() error {
	current, err := c.discoverYears()
	if err != nil {
		return err
	}
	if !slices.Equal(current, c.yearJournals) {
		return fmt.Errorf("yearly journals changed; restart Wat to refresh the included files")
	}
	return nil
}

func (c Config) writableJournal(path string) bool {
	return c.isYearJournal(path) && filepath.Base(path) != capitalJournal
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}
