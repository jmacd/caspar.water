package wat

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type RegistryAddress struct {
	Lines []string `yaml:"lines"`
}

type Account struct {
	ID             string          `yaml:"id"`
	Payee          string          `yaml:"payee"`
	BillingAddress RegistryAddress `yaml:"billing_address"`
}

type Connection struct {
	ID             string                `yaml:"id"`
	Name           string                `yaml:"name"`
	ServiceAddress RegistryAddress       `yaml:"service_address"`
	BillingClass   string                `yaml:"billing_class,omitempty"`
	BillingStart   string                `yaml:"billing_start,omitempty"`
	BillingShares  map[string]ShareCount `yaml:"billing_shares,omitempty"`
}

type ShareCount int64

func (n *ShareCount) UnmarshalYAML(node *yaml.Node) error {
	// yaml.v3 otherwise truncates fractional numbers when decoding an integer.
	if node.ShortTag() != "!!int" {
		return fmt.Errorf("billing_shares: expected a whole number of shares, got %q", node.Value)
	}
	return node.Decode((*int64)(n))
}

type Service struct {
	ID                string               `yaml:"id"`
	Account           string               `yaml:"account"`
	Connection        string               `yaml:"connection"`
	ServiceFrom       string               `yaml:"service_from"`
	ServiceThrough    *string              `yaml:"service_through"`
	ReceivableAccount string               `yaml:"receivable_account"`
	CreditAccount     string               `yaml:"credit_account,omitempty"`
	DepositAccount    string               `yaml:"deposit_account,omitempty"`
	FinalBilling      *BillingConfirmation `yaml:"final_billing,omitempty"`
}

type AccountRegistry struct {
	Version        int               `yaml:"version"`
	BillingClasses map[string]string `yaml:"billing_classes,omitempty"`
	Accounts       []Account         `yaml:"accounts"`
	Connections    []Connection      `yaml:"connections"`
	Services       []Service         `yaml:"services"`
}

type RegistryDraft struct {
	Registry AccountRegistry
	books    *Books
	draft    *Draft
	saved    bool
}

func InitAccountRegistry(cfg Config) (err error) {
	data, err := encodeRegistry(AccountRegistry{
		Version: 2, Accounts: []Account{}, Connections: []Connection{}, Services: []Service{},
	})
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(cfg.root, ".wat-registry-")
	if err != nil {
		return err
	}
	path := file.Name()
	defer func() { err = errors.Join(err, os.Remove(path)) }()
	if err := file.Close(); err != nil {
		return err
	}
	if err := writeSynced(path, data, 0600); err != nil {
		return err
	}
	// Link publishes the complete initial file without replacing an existing registry.
	if err := os.Link(path, cfg.Registry); err != nil {
		if errors.Is(err, os.ErrExist) {
			next := "Open 'wat account' with the same --config to use the existing registry."
			if !cfg.AccountRegistry {
				next = "Set account_registry: true in wat.yaml first. " + next
			}
			return fmt.Errorf("account registry %s: %w; will not overwrite it. %s", cfg.Registry, os.ErrExist, next)
		}
		return fmt.Errorf("create registry (will not overwrite an existing file): %w", err)
	}
	if err := syncDirectory(cfg.root); err != nil {
		return fmt.Errorf("registry created, but directory sync failed: %w", err)
	}
	return nil
}

func encodeRegistry(registry AccountRegistry) ([]byte, error) {
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(registry); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func loadAccountRegistry(path string, chart accountChart) (*AccountRegistry, fileState, error) {
	state, err := readNonsymlinkFileState(path, "account registry")
	if err != nil {
		return nil, state, err
	}
	registry, err := decodeRegistry(state.data, chart)
	return registry, state, err
}

func decodeRegistry(data []byte, chart accountChart) (*AccountRegistry, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var registry AccountRegistry
	if err := decoder.Decode(&registry); err != nil {
		return nil, fmt.Errorf("decode account registry: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("account registry must contain exactly one YAML document")
	}
	if err := registry.validate(chart); err != nil {
		return nil, err
	}
	return &registry, nil
}

func validRegistryText(value string) bool {
	return value != "" && strings.TrimSpace(value) == value && singleLine(value)
}

func validPayeeName(value string) bool {
	return validRegistryText(value) && !strings.ContainsAny(value, ";|")
}

func (address RegistryAddress) validate() error {
	if len(address.Lines) == 0 {
		return fmt.Errorf("address requires at least one line")
	}
	for _, line := range address.Lines {
		if !validRegistryText(line) {
			return fmt.Errorf("address lines must be nonempty, single-line text without surrounding whitespace")
		}
	}
	return nil
}

func registryIDNumber(id, prefix string) (uint64, error) {
	number, err := strconv.ParseUint(strings.TrimPrefix(id, prefix+"-"), 10, 32)
	if err != nil || number == 0 || id != fmt.Sprintf("%s-%04d", prefix, number) {
		return 0, fmt.Errorf("invalid %s ID %q", prefix, id)
	}
	return number, nil
}

func nextRegistryID(prefix string, ids []string) (string, error) {
	var largest uint64
	for _, id := range ids {
		number, err := registryIDNumber(id, prefix)
		if err != nil {
			return "", err
		}
		if number > largest {
			largest = number
		}
	}
	if largest == 1<<32-1 {
		return "", fmt.Errorf("%s IDs exhausted", prefix)
	}
	return fmt.Sprintf("%s-%04d", prefix, largest+1), nil
}

func (r AccountRegistry) validate(chart accountChart) error {
	if r.Version != 2 || r.Accounts == nil || r.Connections == nil || r.Services == nil {
		return fmt.Errorf("account registry requires version 2 and accounts, connections, and services arrays")
	}
	if r.BillingClasses != nil && len(r.BillingClasses) == 0 {
		return fmt.Errorf("billing_classes must define at least one class when present")
	}
	for _, class := range slices.Sorted(maps.Keys(r.BillingClasses)) {
		name := r.BillingClasses[class]
		if !localAccountPartPattern.MatchString(class) {
			return fmt.Errorf("invalid billing class name %q", class)
		}
		account, ok := parsePostingAccount(name)
		if !ok || account.Category != "Income" || !(strings.HasPrefix(account.Number, "460.") || strings.HasPrefix(account.Number, "470.")) {
			return fmt.Errorf("billing class %q: expected an Income:460.xxx or Income:470.xxx posting account, got %q", class, name)
		}
		if _, err := chart.resolve(account); err != nil {
			return fmt.Errorf("billing class %q: %w", class, err)
		}
	}
	ids := make(map[string]bool)
	checkID := func(id, prefix string) error {
		if _, err := registryIDNumber(id, prefix); err != nil {
			return err
		}
		if ids[id] {
			return fmt.Errorf("duplicate registry ID %s", id)
		}
		ids[id] = true
		return nil
	}
	for _, account := range r.Accounts {
		if err := checkID(account.ID, "A"); err != nil {
			return err
		}
		if !validPayeeName(account.Payee) {
			return fmt.Errorf("%s: invalid account name", account.ID)
		}
		if err := account.BillingAddress.validate(); err != nil {
			return fmt.Errorf("%s billing address: %w", account.ID, err)
		}
	}
	for _, connection := range r.Connections {
		if err := checkID(connection.ID, "C"); err != nil {
			return err
		}
		if !validRegistryText(connection.Name) {
			return fmt.Errorf("%s: connection name is required and must be single-line text", connection.ID)
		}
		if err := connection.ServiceAddress.validate(); err != nil {
			return fmt.Errorf("%s service address: %w", connection.ID, err)
		}
		if connection.BillingStart != "" && !validServiceDate(connection.BillingStart) {
			return fmt.Errorf("%s: billing_start must be a valid YYYY-MM-DD date before 9999-12-31", connection.ID)
		}
		for _, date := range slices.Sorted(maps.Keys(connection.BillingShares)) {
			if connection.BillingStart == "" {
				return fmt.Errorf("%s: billing_shares requires a billing_start", connection.ID)
			}
			if !validServiceDate(date) || date < connection.BillingStart {
				return fmt.Errorf("%s: billing_shares date %q must be YYYY-MM-DD on or after billing_start", connection.ID, date)
			}
			if n := connection.BillingShares[date]; n < 1 || n > billingShareCount {
				return fmt.Errorf("%s: billing_shares on %s must be between 1 and %d", connection.ID, date, billingShareCount)
			}
		}
		if r.BillingClasses != nil || connection.BillingClass != "" {
			if _, ok := r.BillingClasses[connection.BillingClass]; !ok {
				return fmt.Errorf("%s: billing_class %q must name a class defined in registry billing_classes", connection.ID, connection.BillingClass)
			}
		}
	}
	owners := make(map[string]string)
	for i, service := range r.Services {
		if err := checkID(service.ID, "S"); err != nil {
			return err
		}
		if !strings.HasPrefix(service.Account, "A-") || !ids[service.Account] ||
			!strings.HasPrefix(service.Connection, "C-") || !ids[service.Connection] {
			return fmt.Errorf("%s: unknown account or connection", service.ID)
		}
		if _, err := time.Parse("2006-01-02", service.ServiceFrom); err != nil {
			return fmt.Errorf("%s: service_from must be a valid YYYY-MM-DD date", service.ID)
		}
		end := "9999-12-31"
		if service.ServiceThrough != nil {
			end = *service.ServiceThrough
			if _, err := time.Parse("2006-01-02", end); err != nil || end < service.ServiceFrom {
				return fmt.Errorf("%s: service_through must be a valid date on or after service_from", service.ID)
			}
		}
		if err := service.validateBillingConfirmation(); err != nil {
			return err
		}
		for _, previous := range r.Services[:i] {
			if previous.Connection == service.Connection &&
				previous.ServiceFrom <= end &&
				(previous.ServiceThrough == nil || *previous.ServiceThrough >= service.ServiceFrom) {
				return fmt.Errorf("%s overlaps %s at connection %s", service.ID, previous.ID, service.Connection)
			}
		}
		if service.ReceivableAccount == "" {
			return fmt.Errorf("%s requires a receivable_account", service.ID)
		}
		for _, role := range service.roles() {
			account, ok := parsePostingAccount(role.account)
			if !ok {
				return fmt.Errorf("%s: invalid %s account %q", service.ID, role.name, role.account)
			}
			resolved, err := chart.resolve(account)
			if err != nil {
				return err
			}
			if (role.name == "receivable" && (resolved.Category != "Asset" || resolved.FormalNumber != "141")) ||
				(role.name == "deposit" && (resolved.Category != "Liability" || resolved.FormalNumber != "233")) ||
				(role.name == "credit" && (resolved.Category != "Liability" || resolved.FormalNumber == "233")) {
				return fmt.Errorf("%s: %s account has an incompatible CPUC classification", service.ID, role.name)
			}
			for owned, owner := range owners {
				if owned == role.account || strings.HasPrefix(owned, role.account+":") || strings.HasPrefix(role.account, owned+":") {
					return fmt.Errorf("%s: account %s overlaps ownership by %s", service.ID, role.account, owner)
				}
			}
			owners[role.account] = service.ID
		}
	}
	return nil
}

type serviceAccountRole struct{ name, account string }

func (s Service) roles() []serviceAccountRole {
	roles := []serviceAccountRole{{"receivable", s.ReceivableAccount}}
	if s.CreditAccount != "" {
		roles = append(roles, serviceAccountRole{"credit", s.CreditAccount})
	}
	if s.DepositAccount != "" {
		roles = append(roles, serviceAccountRole{"deposit", s.DepositAccount})
	}
	return roles
}

func (s Service) accounts() []string {
	var accounts []string
	for _, role := range s.roles() {
		accounts = append(accounts, role.account)
	}
	return accounts
}

func (r AccountRegistry) accounts() []string {
	accounts := slices.Compact(slices.Sorted(maps.Values(r.BillingClasses)))
	for _, service := range r.Services {
		accounts = append(accounts, service.accounts()...)
	}
	return accounts
}

func (r AccountRegistry) payees() []string {
	payees := make([]string, 0, len(r.Accounts))
	for _, account := range r.Accounts {
		payees = append(payees, account.Payee)
	}
	slices.Sort(payees)
	return slices.Compact(payees)
}

// An ID from another namespace must not accidentally match a display name.
var registrySelectorID = regexp.MustCompile(`^(A|C|S|CN|SA)-[0-9]+$`)

func (r AccountRegistry) Account(selector string) (Account, error) {
	var matches []Account
	idOnly := registrySelectorID.MatchString(selector)
	for _, account := range r.Accounts {
		if account.ID == selector {
			return account, nil
		}
		if !idOnly && account.Payee == selector {
			matches = append(matches, account)
		}
	}
	if len(matches) != 1 {
		return Account{}, fmt.Errorf("account %q matches %d records; use an A- account ID", selector, len(matches))
	}
	return matches[0], nil
}

func (r AccountRegistry) Connection(selector string) (Connection, error) {
	var matches []Connection
	idOnly := registrySelectorID.MatchString(selector)
	for _, connection := range r.Connections {
		if connection.ID == selector {
			return connection, nil
		}
		if !idOnly && connection.Name == selector {
			matches = append(matches, connection)
		}
	}
	if len(matches) != 1 {
		return Connection{}, fmt.Errorf("connection %q matches %d records; use a connection ID", selector, len(matches))
	}
	return matches[0], nil
}

func (r AccountRegistry) Service(selector string) (Service, error) {
	for _, service := range r.Services {
		if service.ID == selector {
			return service, nil
		}
	}
	return Service{}, fmt.Errorf("unknown service %q", selector)
}

func (r AccountRegistry) serviceLabel(service Service) string {
	parts := []string{service.ID, service.Account, service.Connection}
	if service.ServiceThrough != nil {
		parts = append(parts, "closed through "+*service.ServiceThrough)
	}
	for _, account := range r.Accounts {
		if account.ID == service.Account {
			parts = append(parts, account.Payee)
		}
	}
	for _, connection := range r.Connections {
		if connection.ID == service.Connection {
			parts = append(parts, connection.Name, strings.Join(connection.ServiceAddress.Lines, ", "))
		}
	}
	return strings.Join(parts, " | ")
}

func (b *Books) inputStates() map[string]fileState {
	states := make(map[string]fileState)
	for path, state := range b.chartStates {
		states[path] = state
	}
	if b.Config.configPath != "" {
		states[b.Config.configPath] = b.Config.configState
	}
	if b.registry != nil {
		states[b.Config.Registry] = b.registryState
	}
	if b.payeeRegistry != nil {
		states[b.Config.PayeeRegistryFile] = b.payeeRegistryState
	}
	return states
}

func unchangedInputs(states map[string]fileState, chartPaths []string) error {
	for path, original := range states {
		label := "workspace input"
		if slices.Contains(chartPaths, path) {
			label = "account chart definition"
		}
		current, err := readNonsymlinkFileState(path, label)
		if err != nil {
			return err
		}
		if current.mode != original.mode || !bytes.Equal(current.data, original.data) {
			return fmt.Errorf("%s changed: %s; cancel and reopen Wat", label, path)
		}
	}
	return nil
}

func (b *Books) checkInputs() error {
	if b.registryError != nil {
		return b.registryError
	}
	return unchangedInputs(b.inputStates(), b.Config.ChartDefs)
}

func (b *Books) ReadAccountRegistry() (AccountRegistry, error) {
	if err := b.checkInputs(); err != nil {
		return AccountRegistry{}, err
	}
	if b.registry == nil {
		return AccountRegistry{}, fmt.Errorf("account registry is disabled; run account init, then set account_registry: true in wat.yaml and restart")
	}
	registry, err := decodeRegistry(b.registryState.data, b.chart)
	if err != nil {
		return AccountRegistry{}, err
	}
	return *registry, nil
}

func (b *Books) checkAccountPayees(r AccountRegistry) error {
	payees, err := b.declaredPayees()
	if err != nil {
		return err
	}
	for _, account := range r.Accounts {
		if !slices.Contains(payees, account.Payee) {
			return fmt.Errorf("%s: generated declaration for account %q is missing; restart Wat to regenerate account declarations", account.ID, account.Payee)
		}
	}
	return nil
}

func (b *Books) NewRegistryDraft() (*RegistryDraft, error) {
	registry, err := b.ReadAccountRegistry()
	if err != nil {
		return nil, err
	}
	draft, err := b.NewDraft()
	if err != nil {
		return nil, err
	}
	return &RegistryDraft{Registry: registry, books: b, draft: draft}, nil
}

func (d *RegistryDraft) AddAccount(payee string, address []string) (string, error) {
	var ids []string
	for _, account := range d.Registry.Accounts {
		ids = append(ids, account.ID)
	}
	id, err := nextRegistryID("A", ids)
	if err != nil {
		return "", err
	}
	d.Registry.Accounts = append(d.Registry.Accounts, Account{id, payee, RegistryAddress{address}})
	return id, nil
}

func (d *RegistryDraft) AddConnection(name string, address []string, class, billingStart string) (string, error) {
	var ids []string
	for _, connection := range d.Registry.Connections {
		ids = append(ids, connection.ID)
	}
	id, err := nextRegistryID("C", ids)
	if err != nil {
		return "", err
	}
	d.Registry.Connections = append(d.Registry.Connections, Connection{ID: id, Name: name, ServiceAddress: RegistryAddress{address}, BillingClass: class, BillingStart: billingStart})
	return id, nil
}

func (d *RegistryDraft) OpenService(service Service) (string, error) {
	account, err := d.Registry.Account(service.Account)
	if err != nil {
		return "", err
	}
	connection, err := d.Registry.Connection(service.Connection)
	if err != nil {
		return "", err
	}
	var ids []string
	for _, existing := range d.Registry.Services {
		ids = append(ids, existing.ID)
	}
	id, err := nextRegistryID("S", ids)
	if err != nil {
		return "", err
	}
	service.ID, service.Account, service.Connection = id, account.ID, connection.ID
	if service.ReceivableAccount == "" {
		service.ReceivableAccount = "Asset:141.000:Accounts:" + id
	}
	d.Registry.Services = append(d.Registry.Services, service)
	return id, nil
}

func (d *RegistryDraft) Save() (string, error) {
	if d.saved {
		return "", fmt.Errorf("registry draft already saved")
	}
	b := d.books
	if err := d.Registry.checkConfirmationVersion(b.Config.EvidenceVersion); err != nil {
		return "", err
	}
	if err := d.Registry.validate(b.chart); err != nil {
		return "", err
	}
	if b.payeeRegistry != nil {
		if err := b.payeeRegistry.validate(d.Registry.payees()); err != nil {
			return "", err
		}
	}
	for _, prior := range b.registry.Accounts {
		if current, err := d.Registry.Account(prior.ID); err != nil || current.ID != prior.ID {
			return "", fmt.Errorf("cannot remove account %s", prior.ID)
		}
	}
	checkFinals := !reflect.DeepEqual(b.registry.BillingClasses, d.Registry.BillingClasses)
	for _, prior := range b.registry.Connections {
		current, err := d.Registry.Connection(prior.ID)
		if err != nil || current.ID != prior.ID {
			return "", fmt.Errorf("cannot remove connection %s", prior.ID)
		}
		if current.BillingStart != prior.BillingStart || current.BillingClass != prior.BillingClass {
			checkFinals = true
		}
	}
	for _, prior := range b.registry.Services {
		current, err := d.Registry.Service(prior.ID)
		identity := current
		identity.ServiceThrough, identity.FinalBilling = prior.ServiceThrough, prior.FinalBilling
		if err != nil || !reflect.DeepEqual(identity, prior) {
			return "", fmt.Errorf("existing service %s cannot be removed or reassigned", prior.ID)
		}
		if prior.ServiceThrough != nil && !reflect.DeepEqual(current.ServiceThrough, prior.ServiceThrough) {
			return "", fmt.Errorf("service %s is already closed; cannot change its service end date", prior.ID)
		}
	}
	data, err := encodeRegistry(d.Registry)
	if err != nil {
		return "", err
	}
	candidate, err := decodeRegistry(data, b.chart)
	if err != nil {
		return "", err
	}
	var changedServices []Service
	for _, service := range candidate.Services {
		prior, err := b.registry.Service(service.ID)
		if err != nil || !reflect.DeepEqual(prior, service) {
			changedServices = append(changedServices, service)
		}
	}
	cfg := b.Config
	cfg.registryAccounts = d.Registry.accounts()
	cfg.registryPayees = d.Registry.payees()
	validate := func() error {
		return d.draft.withProposedBooks(map[string][]byte{
			cfg.LocalAccounts: generatedAccounts(cfg),
			cfg.AccountPayees: generatedAccountPayees(cfg),
		}, func(journal string) error {
			// Metadata saves retain structural checks, not unrelated historical-entry audits.
			if err := b.checkSyntax(journal); err != nil {
				return err
			}
			if len(changedServices) == 0 && !checkFinals {
				return nil
			}
			transactions, err := b.transactions(journal)
			if err != nil {
				return err
			}
			if checkFinals && hasFinalAssessment(transactions) {
				proposed := *b
				proposed.registry = candidate
				if _, _, err := proposed.billingRecords(transactions); err != nil {
					return err
				}
			}
			var affected []journalTransaction
			for _, tx := range transactions {
				for _, service := range changedServices {
					if service.touches(tx) {
						affected = append(affected, tx)
						break
					}
				}
			}
			accounts := cfg.postingAccounts()
			for _, bank := range cfg.BankAccounts {
				accounts = append(accounts, bank.Account)
			}
			if err := checkPostingAccounts(affected, accounts); err != nil {
				return err
			}
			if err := checkServiceTransactions(candidate, affected); err != nil {
				return err
			}
			for _, service := range changedServices {
				prior, _ := b.registry.Service(service.ID)
				if service.FinalBilling != nil && !reflect.DeepEqual(prior.FinalBilling, service.FinalBilling) {
					evidence, err := serviceEvidence(service, transactions, cfg.EvidenceVersion)
					if err != nil {
						return err
					}
					if !reflect.DeepEqual(evidence, service.FinalBilling.Evidence) {
						return fmt.Errorf("%s: billing evidence changed; review and confirm again", service.ID)
					}
					for _, tx := range transactions {
						if service.touches(tx) && tx.Date > service.FinalBilling.ConfirmedOn {
							return fmt.Errorf("%s: confirmation date precedes recorded activity", service.ID)
						}
					}
				}
			}
			return nil
		})
	}
	backup, saved, err := saveSingleFile(cfg.Registry, b.registryState, data, d.draft.unchanged, validate)
	d.saved = saved
	if !saved {
		return backup, err
	}
	b.registryState = fileState{data: data, mode: b.registryState.mode}
	b.registry = candidate
	b.Config.registryAccounts = cfg.registryAccounts
	b.Config.registryPayees = cfg.registryPayees
	if generationErr := writeGeneratedDeclarations(cfg); generationErr != nil {
		b.registryError = fmt.Errorf("registry saved, but declaration generation failed; restart Wat to regenerate before continuing: %w", generationErr)
		err = errors.Join(err, b.registryError)
	}
	return backup, err
}

func (b *Books) DeclarePayee(payee string) (backup string, saved bool, err error) {
	if !validPayeeName(payee) {
		return "", false, fmt.Errorf("payee must be nonempty single-line text without ';' or '|'")
	}
	if b.payeeRegistry != nil {
		registry, err := b.Payees()
		if err != nil {
			return "", false, err
		}
		if _, exists := registry.names[payeeKey(payee)]; exists || slices.Contains(b.Config.registryPayees, payee) {
			return "", false, fmt.Errorf("payee %q is already declared", payee)
		}
		registry.Payees = append(registry.Payees, PayeeRecord{Name: payee})
		return b.savePayees(registry)
	}
	draft, err := b.NewDraft()
	if err != nil {
		return "", false, err
	}
	payees, err := b.declaredPayees()
	if err != nil {
		return "", false, err
	}
	if slices.Contains(payees, payee) {
		return "", false, fmt.Errorf("payee %q is already declared", payee)
	}
	draft.target = b.Config.Payees
	state, ok := draft.files[draft.target]
	if !ok {
		return "", false, fmt.Errorf("payee journal is not included in the books")
	}
	data := withPayeeDeclaration(state.data, payee)
	return saveSingleFile(draft.target, state, data, draft.unchanged, func() error {
		return draft.withProposedBooks(map[string][]byte{draft.target: data}, b.checkSyntax)
	})
}
