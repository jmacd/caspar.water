package wat

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type directoryLink struct {
	other    *directoryGroup
	service  Service
	balances map[string]int64
}

type directoryGroup struct {
	id, name, address, class string
	links                    []directoryLink
	totals                   map[string]int64
}

type registryDirectory struct {
	asOf   string
	groups map[string]map[string]*directoryGroup
}

// Use the full ledger history through the requested day, not the dates of the
// current occupancy, for balances on its explicitly owned account subtrees.
func (b *Books) registryDirectory(asOf string) (*registryDirectory, error) {
	if !validServiceDate(asOf) {
		return nil, fmt.Errorf("as-of must be a valid YYYY-MM-DD date before 9999-12-31")
	}
	r, err := b.ReadAccountRegistry()
	if err != nil {
		return nil, err
	}
	d := &registryDirectory{asOf: asOf, groups: map[string]map[string]*directoryGroup{"account": {}, "connection": {}}}
	for _, a := range r.Accounts {
		d.groups["account"][a.ID] = &directoryGroup{id: a.ID, name: a.Payee, address: strings.Join(a.BillingAddress.Lines, ", "), totals: map[string]int64{}}
	}
	for _, c := range r.Connections {
		d.groups["connection"][c.ID] = &directoryGroup{id: c.ID, name: c.Name, address: strings.Join(c.ServiceAddress.Lines, ", "), class: c.BillingClass, totals: map[string]int64{}}
	}
	var current []Service
	sums := map[string]int64{}
	for _, s := range r.Services {
		if s.ServiceFrom > asOf || (s.ServiceThrough != nil && *s.ServiceThrough < asOf) {
			continue
		}
		current = append(current, s)
		for _, role := range s.roles() {
			sums[role.account] = 0
		}
	}
	if err := b.sumServicePostings(&r, asOf, sums, ""); err != nil {
		return nil, err
	}
	for _, s := range current {
		a, c := d.groups["account"][s.Account], d.groups["connection"][s.Connection]
		balances := map[string]int64{}
		for _, role := range s.roles() {
			n := sums[role.account]
			balances[role.name] = n
			for _, group := range []*directoryGroup{a, c} {
				if group.totals[role.name], err = addBillingCents(group.totals[role.name], n); err != nil {
					return nil, err
				}
			}
		}
		a.links = append(a.links, directoryLink{c, s, balances})
		c.links = append(c.links, directoryLink{a, s, balances})
	}
	for _, a := range d.groups["account"] {
		slices.SortFunc(a.links, func(l, r directoryLink) int { return strings.Compare(l.other.id, r.other.id) })
	}
	return d, nil
}

// Sum postings under each requested account, including its subaccounts.
func (b *Books) sumServicePostings(r *AccountRegistry, asOf string, sums map[string]int64, excludeID string) error {
	txs, err := b.transactions(b.Config.Journal, "--strict", "--end", billingDay(asOf, 1))
	if err != nil {
		return err
	}
	if err := checkServiceTransactions(r, txs); err != nil {
		return err
	}
	excluded := 0
	for _, tx := range txs {
		if excludeID != "" && transactionTag(tx, "id") == excludeID {
			excluded++
			continue
		}
		for _, p := range tx.Postings {
			for path := p.Account; ; {
				if total, ok := sums[path]; ok {
					n, err := usdAmountsCents(p.Amounts)
					if err != nil {
						return fmt.Errorf("%s %s: %w", tx.Date, path, err)
					}
					if sums[path], err = addBillingCents(total, n); err != nil {
						return err
					}
					break
				}
				i := strings.LastIndexByte(path, ':')
				if i < 0 {
					break
				}
				path = path[:i]
			}
		}
	}
	if excludeID != "" && excluded != 1 {
		return fmt.Errorf("expected one saved deposit %q through %s, found %d; reopen the transaction", excludeID, asOf, excluded)
	}
	return nil
}

type unpaidAddress struct {
	service Service
	address string
	owed    int64
}

type unpaidPayer struct {
	name      string
	addresses []unpaidAddress
	owed      int64
}

func (b *Books) unpaidPayers(asOf, excludeID string) ([]unpaidPayer, error) {
	if !validServiceDate(asOf) {
		return nil, fmt.Errorf("as-of must be a valid YYYY-MM-DD date before 9999-12-31")
	}
	r, err := b.ReadAccountRegistry()
	if err != nil {
		return nil, err
	}
	receivables := map[string]int64{}
	for _, s := range r.Services {
		receivables[s.ReceivableAccount] = 0
	}
	if err := b.sumServicePostings(&r, asOf, receivables, excludeID); err != nil {
		return nil, err
	}
	byAccount := map[string][]unpaidAddress{}
	for _, s := range r.Services {
		// An overpayment on another service is not an applied payment on this one.
		if n := receivables[s.ReceivableAccount]; n > 0 {
			c, err := r.Connection(s.Connection)
			if err != nil {
				return nil, err
			}
			address := strings.Join(c.ServiceAddress.Lines, ", ")
			if s.ServiceThrough != nil && *s.ServiceThrough < asOf {
				address += " (service ended " + *s.ServiceThrough + ")"
			}
			byAccount[s.Account] = append(byAccount[s.Account], unpaidAddress{s, address, n})
		}
	}
	var payers []unpaidPayer
	for _, a := range r.Accounts {
		addresses := byAccount[a.ID]
		if len(addresses) == 0 {
			continue
		}
		slices.SortFunc(addresses, func(l, r unpaidAddress) int { return strings.Compare(l.service.ID, r.service.ID) })
		p := unpaidPayer{name: a.Payee, addresses: addresses}
		for _, address := range addresses {
			if p.owed, err = addBillingCents(p.owed, address.owed); err != nil {
				return nil, err
			}
		}
		payers = append(payers, p)
	}
	return payers, nil
}

func (b *Books) Uncollected(asOf string, out io.Writer) error {
	payers, err := b.unpaidPayers(asOf, "")
	if err != nil {
		return err
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Uncollected balances as of %s\n", asOf)
	var total int64
	for _, p := range payers {
		if total, err = addBillingCents(total, p.owed); err != nil {
			return err
		}
		fmt.Fprintf(&text, "%s: %s\n", p.name, closeUSD(p.owed))
	}
	if total == 0 {
		text.WriteString("No uncollected balances.\n")
	}
	fmt.Fprintf(&text, "Total uncollected: %s\n", closeUSD(total))
	_, err = io.WriteString(out, text.String())
	return err
}

func directoryBalances(balances map[string]int64) string {
	var parts []string
	for _, role := range []string{"receivable", "credit", "deposit"} {
		if n, ok := balances[role]; ok {
			parts = append(parts, role+" $"+formatCents(n))
		}
	}
	return strings.Join(parts, " | ")
}

func (g directoryGroup) label() string {
	label := g.id + "  " + g.name
	if g.class != "" {
		label += "  (" + g.class + ")"
	}
	return label
}

func (g directoryGroup) summary(kind string) string {
	if len(g.links) == 0 {
		return "No current service"
	}
	if kind == "connection" {
		return g.links[0].other.label() + " | " + g.links[0].service.ID + " | " + directoryBalances(g.totals)
	}
	return fmt.Sprintf("Current connections: %d | %s", len(g.links), directoryBalances(g.totals))
}

func (l directoryLink) detail() string {
	through := "open"
	if l.service.ServiceThrough != nil {
		through = *l.service.ServiceThrough
	}
	return fmt.Sprintf("%s | %s through %s | %s", l.service.ID, l.service.ServiceFrom, through, directoryBalances(l.balances))
}

const directoryNote = "Current services only; closed-service balances stay with the original service. Amounts are signed USD, not netted across roles."

func (b *Books) BrowseRegistry(kind, id, asOf string, out io.Writer, interactive bool) error {
	d, err := b.registryDirectory(asOf)
	if err != nil {
		return err
	}
	groups, ok := d.groups[kind]
	if !ok {
		return fmt.Errorf("browse by account or connection")
	}
	if id != "" && groups[id] == nil {
		return fmt.Errorf("unknown %s ID %q", kind, id)
	}
	if interactive {
		applyTUITheme()
		ui := &terminal{app: tview.NewApplication(), books: b}
		ui.captureGlobalInput()
		ui.directoryPage(d, kind, id, ui.app.Stop)
		return ui.app.Run()
	}
	var text strings.Builder
	fmt.Fprintf(&text, "By %s as of %s (inclusive)\n%s\n", kind, asOf, directoryNote)
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		if id != "" && id != key {
			continue
		}
		g := groups[key]
		fmt.Fprintf(&text, "\n%s | %s\n", g.label(), g.summary(kind))
		for _, link := range g.links {
			fmt.Fprintf(&text, "  %s | %s | %s\n", link.other.label(), link.other.address, link.detail())
		}
	}
	_, err = io.WriteString(out, text.String())
	return err
}

func (ui *terminal) currentDirectory(kind string) {
	d, err := ui.books.registryDirectory(time.Now().Format(time.DateOnly))
	if err != nil {
		ui.message(" Cannot browse registry ", err.Error(), ui.registryMenu)
		return
	}
	ui.directoryPage(d, kind, "", ui.registryMenu)
}

func (ui *terminal) directoryPage(d *registryDirectory, kind, id string, quit func()) {
	list := themedList().ShowSecondaryText(true)
	groups := d.groups[kind]
	title := "By " + kind
	if id == "" {
		for _, key := range slices.Sorted(maps.Keys(groups)) {
			g := groups[key]
			list.AddItem(tview.Escape(g.label()), tview.Escape(g.summary(kind)), 0,
				func() { ui.directoryPage(d, kind, key, quit) })
		}
		if len(groups) == 0 {
			list.AddItem("No records", "", 0, nil)
		}
	} else {
		g := groups[id]
		title = g.label() + " | " + g.address
		otherKind := "connection"
		if kind == "connection" {
			otherKind = "account"
		}
		for _, link := range g.links {
			list.AddItem(tview.Escape(link.other.label()+" | "+link.other.address), tview.Escape(link.detail()), 0,
				func() { ui.directoryPage(d, otherKind, link.other.id, quit) })
		}
		if len(g.links) == 0 {
			list.AddItem("No current service", "Use show for service history.", 0, nil)
		}
	}
	list.SetBorder(true).SetTitle(" " + tview.Escape(title) + " ")
	list.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch {
		case event.Rune() == 'a':
			ui.directoryPage(d, "account", "", quit)
		case event.Rune() == 'c':
			ui.directoryPage(d, "connection", "", quit)
		case event.Key() == tcell.KeyEscape && id != "":
			ui.directoryPage(d, kind, "", quit)
		case event.Key() == tcell.KeyEscape || event.Rune() == 'q':
			quit()
		default:
			return event
		}
		return nil
	})
	ui.screen("Current services as of "+d.asOf, list, "Enter Inspect / follow link | a Accounts | c Connections | PgUp/PgDn Page | Esc Back | q Quit\n "+directoryNote)
}
