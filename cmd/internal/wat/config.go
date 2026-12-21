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
	booksDirectory      = "books"
	generatedDirectory  = "generated"
	masterJournal       = "books.journal"
	chartJournal        = "chart.journal"
	payeesJournal       = "payees.journal"
	manualJournal       = "manual.journal"
	yearlyManualPattern = "manual-*.journal"
	statementsJournal   = "statements.journal"
	syntheticJournal    = "synthetic.journal"
	sourcesDirectory    = "sources"
)

var (
	filenameSeparatorPattern = regexp.MustCompile(`[._-]+`)
	localAccountPartPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

const maxStatementTransactionPromptLength = 4000

type Config struct {
	Version                int                     `yaml:"version"`
	Name                   string                  `yaml:"name"`
	LedgerAccounts         []string                `yaml:"ledger_accounts"`
	BillableExpenses       []string                `yaml:"billable_expenses,omitempty"`
	BillingClasses         map[string]string       `yaml:"billing_classes,omitempty"`
	Billing                *BillingSettings        `yaml:"billing,omitempty"`
	BillingChecks          *BillingCheckSettings   `yaml:"billing_checks,omitempty"`
	EvidenceVersion        int                     `yaml:"evidence_version,omitempty"`
	RecognitionRules       []RecognitionRuleConfig `yaml:"recognition_rules,omitempty"`
	BankAccounts           []BankAccountConfig     `yaml:"bank_accounts"`
	ChartDefPaths          []string                `yaml:"chart_defs,omitempty"`
	ManualJournalPath      string                  `yaml:"manual_journal,omitempty"`
	HistoricalJournalPaths []string                `yaml:"historical_journals,omitempty"`
	AccountRegistry        bool                    `yaml:"account_registry,omitempty"`
	PayeeRegistry          bool                    `yaml:"payee_registry,omitempty"`
	Statement              StatementConfig         `yaml:"statement"`
	Journal                string                  `yaml:"-"`
	ChartDefs              []string                `yaml:"-"`
	Payees                 string                  `yaml:"-"`
	ManualJournal          string                  `yaml:"-"`
	HistoricalJournals     []string                `yaml:"-"`
	yearJournals           []string
	Sources                string `yaml:"-"`
	QuickBooksMappings     string `yaml:"-"`
	Registry               string `yaml:"-"`
	PayeeRegistryFile      string `yaml:"-"`
	root                   string
	configPath             string
	configState            fileState
	registryAccounts       []string
	registryPayees         []string
	payeeDeclarations      []string
}

type BankAccountConfig struct {
	Account string `yaml:"account"`
	Journal string `yaml:"-"`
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
		Config      `yaml:",inline"`
		OldAccounts yaml.Node `yaml:"accounts"`
	}
	if err := decoder.Decode(&doc); err != nil {
		return cfg, fmt.Errorf("decode configuration: %w", err)
	}
	if doc.OldAccounts.Kind != 0 {
		return cfg, fmt.Errorf("%s: rename the top-level accounts key to ledger_accounts; leave accounts in registry.yaml and the reference chart unchanged", path)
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
	manualPath := cfg.ManualJournalPath
	if manualPath == "" {
		manualPath = filepath.Join(booksDirectory, manualJournal)
	}
	cfg.ManualJournal, err = resolveBookJournalPath(cfg.root, "manual_journal", manualPath)
	if err != nil {
		return cfg, err
	}
	for index, path := range cfg.HistoricalJournalPaths {
		resolved, err := resolveBookJournalPath(
			cfg.root,
			fmt.Sprintf("historical_journals[%d]", index),
			path,
		)
		if err != nil {
			return cfg, err
		}
		cfg.HistoricalJournals = append(cfg.HistoricalJournals, resolved)
	}
	cfg.Sources = filepath.Join(cfg.root, sourcesDirectory)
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
	// Never adopt former generated declarations or the old include tree as transactions.
	journals := map[string]bool{
		filepath.Join(books, masterJournal):            true,
		filepath.Join(books, "accounts.journal"):       true,
		filepath.Join(books, "account-payees.journal"): true,
		cfg.Payees: true,
	}
	if journals[cfg.ManualJournal] {
		return cfg, fmt.Errorf("manual_journal conflicts with a generated workspace journal")
	}
	journals[cfg.ManualJournal] = true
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
		bank.Journal = filepath.Join(cfg.journalDir(), bankJournalFilename(bank.Account))
		if journals[bank.Journal] {
			return cfg, fmt.Errorf(
				"bank account %q journal conflicts with another configured journal",
				bank.Account,
			)
		}
		accounts[bank.Account], identifiers[identifier], journals[bank.Journal] = true, true, true
	}
	for index, journal := range cfg.HistoricalJournals {
		if journals[journal] || cfg.isYearJournal(journal) || journal == cfg.assessmentJournal() {
			return cfg, fmt.Errorf(
				"historical_journals[%d] conflicts with another configured journal",
				index,
			)
		}
		journals[journal] = true
	}
	if cfg.yearly() {
		cfg.yearJournals, err = cfg.discoverYears()
		if err != nil {
			return cfg, err
		}
	}
	reserved := append(
		[]string{
			absolute,
			cfg.Journal,
			cfg.Payees,
			cfg.ManualJournal,
			cfg.QuickBooksMappings,
			cfg.Registry,
		},
		cfg.HistoricalJournals...,
	)
	reserved = append(
		reserved,
		cfg.writableJournals()...,
	)
	for index, chartDef := range cfg.ChartDefs {
		for _, path := range reserved {
			if chartDef == path || cfg.isYearJournal(chartDef) {
				return cfg, fmt.Errorf(
					"chart_defs[%d] conflicts with workspace file %s",
					index,
					cfg.ChartDefPaths[index],
				)
			}
		}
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

func resolveBookJournalPath(root, label, path string) (string, error) {
	if strings.TrimSpace(path) != path ||
		!singleLine(path) ||
		!filepath.IsLocal(path) ||
		filepath.Clean(path) == "." {
		return "", fmt.Errorf("%s must be a workspace-relative journal path inside books", label)
	}
	clean := filepath.Clean(path)
	if strings.ContainsAny(clean, "*?[]") && (label != "manual_journal" ||
		(clean != filepath.Join(booksDirectory, yearlyManualPattern) && clean != filepath.Join(booksDirectory, "*", manualJournal))) {
		return "", fmt.Errorf("%s: the only supported wildcard layouts are manual_journal: books/*/manual.journal or books/manual-*.journal", label)
	}
	if ext := filepath.Ext(clean); ext != ".journal" && ext != ".ledger" {
		return "", fmt.Errorf("%s must name a .journal or .ledger file inside books", label)
	}
	resolved := filepath.Join(root, clean)
	if !within(filepath.Join(root, booksDirectory), resolved) {
		return "", fmt.Errorf("%s must name a journal inside books", label)
	}
	return resolved, nil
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

func (c Config) writableJournals() []string {
	journals := append([]string(nil), c.yearJournals...)
	if c.yearDirectories() {
		return journals
	}
	journals = append(journals, c.assessmentJournal())
	for _, bank := range c.BankAccounts {
		journals = append(journals, bank.Journal)
	}
	return journals
}

func (c Config) yearly() bool {
	return c.yearDirectories() || filepath.Base(c.ManualJournal) == yearlyManualPattern
}

func (c Config) yearDirectories() bool {
	return filepath.Base(filepath.Dir(c.ManualJournal)) == "*"
}

func (c Config) booksDir() string {
	return filepath.Join(c.root, booksDirectory)
}

func (c Config) journalDir() string {
	if c.yearDirectories() {
		return filepath.Dir(c.ManualJournal)
	}
	return c.booksDir()
}

func (c Config) assessmentJournal() string {
	if c.yearly() {
		return filepath.Join(c.journalDir(), statementsJournal)
	}
	return c.ManualJournal
}

func (c Config) recognitionJournal() string {
	if c.yearDirectories() {
		return filepath.Join(c.journalDir(), syntheticJournal)
	}
	if c.yearly() {
		return filepath.Join(c.booksDir(), "synthetic-*.journal")
	}
	return c.ManualJournal
}

// The date belongs to the operation (booking, cutoff or payment), not the
// machine clock. Callers supply a validated YYYY-MM-DD.
func (c Config) journalAt(pattern, date string) string {
	if !c.yearly() {
		return pattern
	}
	if c.yearDirectories() {
		return filepath.Join(c.booksDir(), date[:4], filepath.Base(pattern))
	}
	return filepath.Join(filepath.Dir(pattern), strings.Replace(filepath.Base(pattern), "*", date[:4], 1))
}

var yearJournalName = regexp.MustCompile(`^(manual|synthetic)-[0-9]{4}\.journal$`)
var yearDirectoryName = regexp.MustCompile(`^[0-9]{4}$`)

func (c Config) yearFileName(name string) bool {
	switch name {
	case manualJournal, statementsJournal, syntheticJournal:
		return true
	}
	for _, bank := range c.BankAccounts {
		if name == filepath.Base(bank.Journal) {
			return true
		}
	}
	return false
}

func (c Config) isYearJournal(path string) bool {
	if c.yearDirectories() {
		dir := filepath.Dir(path)
		return filepath.Dir(dir) == c.booksDir() && yearDirectoryName.MatchString(filepath.Base(dir)) && c.yearFileName(filepath.Base(path))
	}
	return c.yearly() && filepath.Dir(path) == c.booksDir() && yearJournalName.MatchString(filepath.Base(path))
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
	var paths []string
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if c.yearDirectories() && yearDirectoryName.MatchString(entry.Name()) {
			if !entry.IsDir() {
				return nil, fmt.Errorf("year must be a nonsymlink directory: %s", path)
			}
			children, err := os.ReadDir(path)
			if err != nil {
				return nil, fmt.Errorf("list journals in %s: %w", path, err)
			}
			for _, child := range children {
				if !c.yearFileName(child.Name()) {
					continue
				}
				target := filepath.Join(path, child.Name())
				if !child.Type().IsRegular() {
					return nil, fmt.Errorf("yearly journal must be a nonsymlink regular file: %s", target)
				}
				paths = append(paths, target)
			}
			continue
		}
		if c.yearDirectories() && (yearJournalName.MatchString(entry.Name()) || c.yearFileName(entry.Name())) &&
			!slices.Contains(c.HistoricalJournals, path) {
			info, err := entry.Info()
			if err != nil {
				return nil, err
			}
			if !info.Mode().IsRegular() || info.Size() != 0 {
				return nil, fmt.Errorf("flat journal %s would be omitted; move its entries into books/YYYY/ or list it explicitly in historical_journals", path)
			}
		}
		if !c.isYearJournal(path) {
			continue
		}
		if !entry.Type().IsRegular() {
			return nil, fmt.Errorf("yearly journal must be a nonsymlink regular file: %s", path)
		}
		paths = append(paths, path)
	}
	return paths, nil
}

func (c Config) checkYears() error {
	if !c.yearly() {
		return nil
	}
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
	for _, journal := range c.writableJournals() {
		if path == journal {
			return true
		}
	}
	return false
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}
