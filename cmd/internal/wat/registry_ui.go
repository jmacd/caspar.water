package wat

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func RunAccountRegistryTerminal(books *Books) error {
	if _, err := books.ReadAccountRegistry(); err != nil {
		return err
	}
	applyTUITheme()
	ui := &terminal{app: tview.NewApplication(), books: books}
	ui.captureGlobalInput()
	ui.registryMenu()
	return ui.app.Run()
}

func (ui *terminal) registryMenu() {
	registry, err := ui.books.ReadAccountRegistry()
	if err != nil {
		ui.message(" Account registry ", err.Error(), ui.menu)
		return
	}
	list := themedList().ShowSecondaryText(true)
	list.SetBorder(true).SetTitle(" Accounts / services ")
	list.AddItem("Add account", "Save the name and billing address in the registry", 'a', func() { ui.accountForm("") }).
		AddItem("Add connection", "Create a physical service point", 'n', func() { ui.connectionForm("") }).
		AddItem("Open service", "Link an account to a connection without posting money", 'o', ui.serviceForm)
	for _, account := range registry.Accounts {
		list.AddItem(account.ID+" | "+account.Payee, strings.Join(account.BillingAddress.Lines, ", "), 0,
			func() { ui.accountDetails("account", account.ID) })
	}
	for _, connection := range registry.Connections {
		list.AddItem(connection.ID+" | "+connection.Name, strings.Join(connection.ServiceAddress.Lines, ", "), 0,
			func() { ui.accountDetails("connection", connection.ID) })
	}
	for _, service := range registry.Services {
		list.AddItem(registry.serviceLabel(service), service.ReceivableAccount, 0,
			func() { ui.accountDetails("service", service.ID) })
	}
	list.AddItem("Browse by connection", "Current responsible account and posted balances", '1', func() { ui.currentDirectory("connection") }).
		AddItem("Browse by account", "Current connections and per-service balances", '2', func() { ui.currentDirectory("account") }).
		AddItem("Back", "", 'q', ui.menu)
	list.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			ui.menu()
			return nil
		}
		return event
	})
	ui.screen("Accounts / services", list, "Enter Open | 1 Connections | 2 Accounts | Esc Back\na Add account | n Add connection | o Open service")
}

func (ui *terminal) accountDetails(kind, id string) {
	list := themedList().ShowSecondaryText(false)
	list.SetBorder(true).SetTitle(" " + id + " ")
	list.AddItem("Statement / history", "", 's', func() { ui.accountReportForm(kind, id) })
	if kind == "account" {
		list.AddItem("Customer history", "", 'h', func() {
			ui.customerHistory(id, func() { ui.accountDetails(kind, id) })
		})
		list.AddItem("Edit account", "", 'e', func() { ui.accountForm(id) })
	}
	if kind == "connection" {
		list.AddItem("Edit connection", "", 'e', func() { ui.connectionForm(id) })
	}
	if kind == "service" {
		list.AddItem("Close service (no money moves)", "", 'c', func() { ui.serviceLifecycleForm(id, "close") }).
			AddItem("Confirm final billing (separate registry save)", "", 'b', func() { ui.serviceLifecycleForm(id, "confirm-billing") }).
			AddItem("Review settlement", "", 'r', func() { ui.accountReportForm("settlement", id) }).
			AddItem("Binding final assessment at move-out", "", 'm', func() { ui.serviceTransactionForm(id, "final-assessment") }).
			AddItem("Reviewed adjustment / credit", "", 'a', func() { ui.serviceTransactionForm(id, "adjust") }).
			AddItem("Apply approved deposit / credit", "", 'd', func() { ui.serviceTransactionForm(id, "apply") }).
			AddItem("Allocate actual recorded refund", "", 'f', func() { ui.serviceTransactionForm(id, "refund") })
	}
	list.AddItem("Back", "", 'q', ui.registryMenu)
	list.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			ui.registryMenu()
			return nil
		}
		return event
	})
	ui.screen("Account details", list, "Enter Select | Esc Back")
}

func addressLines(text string) []string {
	lines := strings.Split(text, ";")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return lines
}

func (ui *terminal) registryForm(title string, form *tview.Form, draft *RegistryDraft, prepare func() (string, error)) {
	original, err := encodeRegistry(draft.Registry)
	if err != nil {
		ui.message(" Registry ", err.Error(), ui.registryMenu)
		return
	}
	ui.accountSaveForm(title, form, func() (string, bool, error) {
		registry, err := decodeRegistry(original, ui.books.chart, ui.books.Config.BillingClasses)
		if err != nil {
			return "", false, err
		}
		draft.Registry = *registry
		id, err := prepare()
		if err != nil {
			return "", false, err
		}
		backup, err := draft.Save()
		return fmt.Sprintf("Saved %s.\nRecovery copy: %s", id, backup), draft.saved, err
	})
}

func (ui *terminal) accountSaveForm(title string, form *tview.Form, save func() (string, bool, error)) {
	var show func()
	show = func() {
		ui.formScreen(title, form, "F2 Save this step | Esc Discard draft\nEarlier saves are retained.", formSave)
		ui.app.SetFocus(form)
	}
	discard := func() {
		modal := themedModal().SetText("Discard this unsaved draft? Earlier saved steps remain.").
			AddButtons([]string{"Keep editing", "Discard"})
		modal.SetDoneFunc(func(index int, _ string) {
			if index == 1 {
				ui.registryMenu()
			} else {
				show()
			}
		})
		ui.app.SetRoot(modal, true).SetFocus(modal)
	}
	commit := func() {
		text, saved, err := save()
		if err != nil {
			back := show
			if saved {
				back = ui.registryMenu
			}
			ui.message(" Save result ", err.Error(), back)
			return
		}
		ui.message(" Saved ", text, ui.registryMenu)
	}
	form.SetBorder(true).SetTitle(" " + title + " - UNSAVED ")
	form.AddButton("Save ("+ui.books.Config.Shortcuts.label(formSave)+")", commit).AddButton("Back (Esc)", discard)
	form.SetCancelFunc(discard)
	form.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		for i := 0; i < form.GetFormItemCount(); i++ {
			if dropdown, ok := form.GetFormItem(i).(*tview.DropDown); ok && dropdown.IsOpen() {
				return event
			}
		}
		switch event.Key() {
		case tcell.KeyF2:
			commit()
			return nil
		case tcell.KeyEscape:
			discard()
			return nil
		}
		return formNavigation(event)
	})
	show()
}

func (ui *terminal) accountForm(id string) {
	draft, err := ui.books.NewRegistryDraft()
	if err != nil {
		ui.message(" Account ", err.Error(), ui.registryMenu)
		return
	}
	payee, address := "", ""
	if id != "" {
		account, err := draft.Registry.Account(id)
		if err != nil {
			ui.message(" Account ", err.Error(), ui.registryMenu)
			return
		}
		payee, address = account.Payee, strings.Join(account.BillingAddress.Lines, "; ")
	}
	form := themedForm().
		AddInputField("Account name", payee, 48, nil, func(text string) { payee = text }).
		AddInputField("Billing address (; separates lines)", address, 60, nil, func(text string) { address = text })
	ui.registryForm("Account", form, draft, func() (string, error) {
		if id == "" {
			return draft.AddAccount(payee, addressLines(address))
		}
		for i := range draft.Registry.Accounts {
			if draft.Registry.Accounts[i].ID == id {
				draft.Registry.Accounts[i].Payee = payee
				draft.Registry.Accounts[i].BillingAddress = RegistryAddress{addressLines(address)}
			}
		}
		return id, nil
	})
}

func (ui *terminal) connectionForm(id string) {
	draft, err := ui.books.NewRegistryDraft()
	if err != nil {
		ui.message(" Connection ", err.Error(), ui.registryMenu)
		return
	}
	name, address, class, billingStart := "", "", "", ""
	if id != "" {
		connection, err := draft.Registry.Connection(id)
		if err != nil {
			ui.message(" Connection ", err.Error(), ui.registryMenu)
			return
		}
		name, address, class = connection.Name, strings.Join(connection.ServiceAddress.Lines, "; "), connection.BillingClass
		billingStart = connection.BillingStart
	}
	form := themedForm().
		AddInputField("Connection name", name, 48, nil, func(text string) { name = text }).
		AddInputField("Service address (; separates lines)", address, 60, nil, func(text string) { address = text }).
		AddInputField("Billing start (YYYY-MM-DD; blank = not enrolled)", billingStart, 10, nil, func(text string) { billingStart = text })
	if classes := ui.books.Config.BillingClasses; classes != nil {
		options := append([]string{"Select billing class"}, slices.Sorted(maps.Keys(classes))...)
		form.AddDropDown("Billing class", options, max(0, slices.Index(options, class)), func(text string, i int) {
			class = ""
			if i > 0 {
				class = text
			}
		})
	}
	ui.registryForm("Connection", form, draft, func() (string, error) {
		if id == "" {
			return draft.AddConnection(name, addressLines(address), class, billingStart)
		}
		for i := range draft.Registry.Connections {
			if draft.Registry.Connections[i].ID == id {
				draft.Registry.Connections[i].Name = name
				draft.Registry.Connections[i].ServiceAddress = RegistryAddress{addressLines(address)}
				draft.Registry.Connections[i].BillingClass = class
				draft.Registry.Connections[i].BillingStart = billingStart
			}
		}
		return id, nil
	})
}

func (ui *terminal) serviceForm() {
	draft, err := ui.books.NewRegistryDraft()
	if err != nil {
		ui.message(" Open service ", err.Error(), ui.registryMenu)
		return
	}
	accounts, connections := []string{"Select account"}, []string{"Select connection"}
	for _, account := range draft.Registry.Accounts {
		accounts = append(accounts, account.ID+" | "+account.Payee)
	}
	for _, connection := range draft.Registry.Connections {
		connections = append(connections, connection.ID+" | "+connection.Name)
	}
	var service Service
	form := themedForm().
		AddDropDown("Account", accounts, 0, func(_ string, i int) {
			service.Account = ""
			if i > 0 {
				service.Account = draft.Registry.Accounts[i-1].ID
			}
		}).
		AddDropDown("Connection", connections, 0, func(_ string, i int) {
			service.Connection = ""
			if i > 0 {
				service.Connection = draft.Registry.Connections[i-1].ID
			}
		}).
		AddInputField("Service from (YYYY-MM-DD)", "", 12, nil, func(text string) { service.ServiceFrom = text }).
		AddInputField("Receivable (blank = new 141 account)", "", 65, nil, func(text string) { service.ReceivableAccount = text }).
		AddInputField("Credit liability (optional, approved)", "", 65, nil, func(text string) { service.CreditAccount = text }).
		AddInputField("Security deposit (optional, 233)", "", 65, nil, func(text string) { service.DepositAccount = text })
	ui.registryForm("Open service (no financial posting)", form, draft, func() (string, error) {
		return draft.OpenService(service)
	})
}

func (ui *terminal) accountReportForm(kind, id string) {
	asOf, from := time.Now().Format("2006-01-02"), ""
	form := themedForm().
		AddInputField("As of (inclusive)", asOf, 12, nil, func(text string) { asOf = text })
	if kind != "settlement" {
		form.AddInputField("From (blank = service start)", from, 12, nil, func(text string) { from = text })
	}
	var show func()
	show = func() {
		ui.formScreen("Statement period", form, "Enter Select | Esc Back")
		ui.app.SetFocus(form)
	}
	back := func() {
		if kind == "settlement" {
			ui.accountDetails("service", id)
		} else {
			ui.accountDetails(kind, id)
		}
	}
	form.AddButton("Show report", func() {
		var text string
		var err error
		if kind == "settlement" {
			var status ServiceSettlement
			status, err = ui.books.ServiceSettlement(id, asOf)
			text = status.String()
		} else {
			text, err = ui.books.AccountReport(kind, id, from, asOf)
		}
		if err != nil {
			ui.message(" Report failed ", err.Error(), show)
			return
		}
		view := tview.NewTextView().SetWrap(true).SetWordWrap(true).SetText(text)
		view.SetBorder(true).SetTitle(" Recorded activity / settlement review ")
		view.SetDoneFunc(func(_ tcell.Key) { show() })
		ui.screen("Account statement", view, "Arrows/PgUp/PgDn Scroll | Esc Back")
	})
	if kind == "service" {
		form.AddButton("Issue closing statement", func() {
			if from != "" {
				ui.message(" Issue statement ", "Clear From to issue the complete service history.", show)
				return
			}
			path, err := ui.books.IssueClosingStatement(id, asOf)
			if err != nil {
				ui.message(" Issue statement ", err.Error(), show)
				return
			}
			ui.message(" Statement issued ", path+"\nNo financial posting.", back)
		})
	}
	form.AddButton("Back", back)
	form.SetCancelFunc(back).SetInputCapture(formNavigation)
	show()
}

func (ui *terminal) serviceLifecycleForm(id, action string) {
	draft, err := ui.books.NewRegistryDraft()
	if err != nil {
		ui.message(" Service ", err.Error(), ui.registryMenu)
		return
	}
	service, err := draft.Registry.Service(id)
	if err != nil {
		ui.message(" Service ", err.Error(), ui.registryMenu)
		return
	}
	through, date, review := "", time.Now().Format("2006-01-02"), ""
	if service.ServiceThrough != nil {
		through = *service.ServiceThrough
	}
	form := themedForm().AddInputField("Last inclusive service date", through, 12, nil, func(text string) { through = text })
	if action == "confirm-billing" {
		form.AddInputField("Review date", date, 12, nil, func(text string) { date = text }).
			AddInputField("Billing-completeness review / evidence", "", 60, nil, func(text string) { review = text })
	}
	ui.registryForm(action+" "+id+" (no financial posting)", form, draft, func() (string, error) {
		if action == "close" {
			return id, draft.CloseService(id, through)
		}
		return id, draft.ConfirmServiceBilling(id, through, date, review)
	})
}

func (ui *terminal) serviceTransactionForm(id, action string) {
	date, through, amount, account, reference, transaction := time.Now().Format("2006-01-02"), "", "", "", "", ""
	role := "deposit"
	form := themedForm()
	if action == "refund" {
		form.AddInputField("Existing disbursement transaction ID", "", 40, nil, func(text string) { transaction = text })
	} else if action == "final-assessment" {
		form.AddInputField("Final charge only (no prior balance) USD", "", 16, nil, func(text string) { amount = text }).
			AddInputField("Binding agreement / approval", "", 60, nil, func(text string) { reference = text })
	} else {
		form.AddInputField("Posting date", date, 12, nil, func(text string) { date = text }).
			AddInputField("USD amount (adjust: negative = credit)", "", 16, nil, func(text string) { amount = text }).
			AddInputField("Approval", "", 60, nil, func(text string) { reference = text })
	}
	if action == "adjust" {
		form.AddInputField("Service covered through (inclusive)", "", 12, nil, func(text string) { through = text }).
			AddInputField("Approved nonbank counteraccount", "", 65, nil, func(text string) { account = text })
	} else if action != "final-assessment" {
		roles := []string{"deposit", "credit"}
		if action == "refund" {
			roles = append(roles, "receivable")
		}
		form.AddDropDown("Account role", roles, 0, func(text string, _ int) { role = text })
	}
	var show func()
	show = func() {
		help := "Preview before saving. No automatic tariff or refund."
		if action == "final-assessment" {
			help = "Replaces regular billing through move-out. No later true-up or payment is posted."
		}
		ui.formScreen(action+" "+id, form, "Tab Choose field or button | Esc Back\n"+help)
		ui.app.SetFocus(form)
	}
	back := func() { ui.accountDetails("service", id) }
	form.AddButton("Preview journal step", func() {
		var draft *Draft
		var text string
		var err error
		switch action {
		case "final-assessment":
			draft, text, err = ui.books.ServiceFinalDraft(id, amount, reference)
		case "adjust":
			draft, text, err = ui.books.ServiceAdjustmentDraft(id, date, through, amount, account, reference)
		case "apply":
			draft, text, err = ui.books.ServiceApplyDraft(id, role, amount, date, reference)
		case "refund":
			draft, text, err = ui.books.ServiceRefundDraft(transaction, id, role)
		}
		if err != nil {
			ui.message(" Journal step ", err.Error(), show)
			return
		}
		ui.preview(draft, text, back, func() { ui.edit(draft, text, back) })
	}).AddButton("Back", back)
	form.SetCancelFunc(back).SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		for i := 0; i < form.GetFormItemCount(); i++ {
			if dropdown, ok := form.GetFormItem(i).(*tview.DropDown); ok && dropdown.IsOpen() {
				return event
			}
		}
		return formNavigation(event)
	})
	show()
}

func (ui *terminal) chooseServicePosting(draft *Draft, choose func(string), back func()) {
	if err := draft.unchanged(); err != nil {
		ui.message(" Services ", err.Error(), back)
		return
	}
	registry, err := ui.books.ReadAccountRegistry()
	if err != nil {
		ui.message(" Services ", err.Error(), back)
		return
	}
	list := themedList().ShowSecondaryText(true)
	list.SetBorder(true).SetTitle(" Select service and posting role ")
	for _, service := range registry.Services {
		for _, role := range service.roles() {
			list.AddItem(registry.serviceLabel(service)+" | "+role.name, role.account, 0,
				func() { choose(role.account) })
		}
	}
	list.AddItem("Back (no change)", "", 'q', back)
	list.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			back()
			return nil
		}
		return event
	})
	ui.screen("Allocate to service", list, "Enter Select account only (amount unchanged) | Esc Back")
}
