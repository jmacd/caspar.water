package wat

import (
	"fmt"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func (ui *terminal) attachReceipts(d *Draft, entry *Entry, use, back func()) {
	paths, err := ui.books.receiptPaths()
	if err != nil {
		ui.message(" Cannot list receipts ", err.Error(), back)
		return
	}
	txs, err := ui.books.transactions(ui.books.Config.Journal)
	if err != nil {
		ui.message(" Cannot list receipt links ", err.Error(), back)
		return
	}
	used := map[string]int{}
	for i, tx := range txs {
		if d.revision != nil && d.revision.receiptOnly != nil && d.revision.receiptOnly.index == i {
			continue
		}
		if d.id != "" && transactionTag(tx, "id") == d.id {
			continue
		}
		for _, r := range tx.receipts {
			used[r.path]++
		}
	}
	draft := *entry
	draft.receipts = slices.Clone(entry.receipts)
	// A missing attachment must still be selectable for removal.
	links := []string{draft.Source}
	for _, link := range draft.receipts {
		links = append(links, link.path)
	}
	for _, path := range links {
		if path != "" && !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 {
		ui.message(" Receipts ", "Place the evidence files under receipts/ next to wat.yaml.", back)
		return
	}
	filter := themedInputField().SetLabel("Find receipt: ")
	list := themedList().ShowSecondaryText(false).SetUseStyleTags(false, false)
	list.SetBorder(true)
	var matches []string
	unlinked := false
	refresh := func(query string) {
		list.Clear()
		matches = nil
		attached := 0
		for _, path := range paths {
			mark := "[ ] "
			if draft.hasReceipt(path) {
				mark = "[x] "
				attached++
			}
			if used[path] > 0 {
				if unlinked && !draft.hasReceipt(path) {
					continue
				}
				mark += fmt.Sprintf("(%d other) ", used[path])
			}
			if strings.Contains(strings.ToLower(path), strings.ToLower(query)) {
				matches = append(matches, path)
				list.AddItem(mark+path, "", 0, nil)
			}
		}
		mode := "All"
		if unlinked {
			mode = "Unused + attached"
		}
		list.SetTitle(fmt.Sprintf(" %s | %d attached | %d matching ", mode, attached, len(matches)))
	}
	filter.SetChangedFunc(refresh)
	refresh("")
	body := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(filter, 1, 0, true).AddItem(list, 0, 1, false)
	show := func() {
		ui.formScreen("Receipts | Unsaved | "+entry.Date+" "+entry.Payee, body, "Enter Toggle | F2 Use links | F3 Unused/all | Esc Cancel\nType to filter by path | Up/Down Select | PgUp/PgDn Scroll | The statement source stays attached.", formSave, formChoose)
	}
	body.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch ev.Key() {
		case tcell.KeyEscape:
			back()
		case tcell.KeyF2:
			*entry = draft
			use()
		case tcell.KeyF3:
			unlinked = !unlinked
			refresh(filter.GetText())
		case tcell.KeyUp, tcell.KeyDown, tcell.KeyPgUp, tcell.KeyPgDn:
			list.InputHandler()(ev, func(p tview.Primitive) { ui.app.SetFocus(p) })
		case tcell.KeyEnter:
			index := list.GetCurrentItem()
			if index >= 0 && index < len(matches) {
				if err := ui.books.toggleReceipt(&draft, matches[index]); err != nil {
					ui.message(" Cannot attach receipt ", err.Error(), show)
					return nil
				}
				refresh(filter.GetText())
				list.SetCurrentItem(index)
			}
		default:
			return ev
		}
		return nil
	})
	show()
}
