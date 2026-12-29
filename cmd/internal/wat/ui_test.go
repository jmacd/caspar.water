package wat

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
)

type terminalFrame struct {
	text          string
	invisibleText string
	focus         string
	value         string
	x, y          int
}

func assertMutedListExplanation(t *testing.T, list *tview.List, primary, secondary string) {
	t.Helper()
	screen := tcell.NewSimulationScreen("UTF-8")
	require.NoError(t, screen.Init())
	t.Cleanup(screen.Fini)
	screen.SetSize(120, 24)
	list.SetRect(0, 0, 120, 24)
	selected := list.GetCurrentItem()
	list.SetCurrentItem(list.GetItemCount() - 1)
	list.Draw(screen)
	list.SetCurrentItem(selected)
	colors := make(map[string]tcell.Color)
	for y := 0; y < 24; y++ {
		var line strings.Builder
		for x := 0; x < 120; x++ {
			r, _, _, _ := screen.GetContent(x, y)
			line.WriteRune(r)
		}
		for _, text := range []string{primary, secondary} {
			if index := strings.Index(line.String(), text); index >= 0 {
				x := len([]rune(line.String()[:index]))
				_, _, style, _ := screen.GetContent(x, y)
				colors[text], _, _ = style.Decompose()
			}
		}
	}
	require.Contains(t, colors, primary)
	require.Contains(t, colors, secondary)
	brightness := func(color tcell.Color) float64 {
		r, g, b := color.RGB()
		return 0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(b)
	}
	require.Less(t, brightness(colors[secondary]), brightness(colors[primary]),
		"explanatory text should render dimmer than primary text")
}

func TestTerminalSecondaryTextAcrossPages(t *testing.T) {
	styles := tview.Styles
	applyTUITheme()
	t.Cleanup(func() { tview.Styles = styles })
	ui := &terminal{app: tview.NewApplication(), books: &Books{}}
	ui.quickBooksMappingAccount(&quickBooksMappingReview{}, "Utilities")
	assertMutedListExplanation(t, ui.app.GetFocus().(*tview.List),
		"UNRESOLVED", "Do not permit a deterministic account mapping")
}

func TestScreenHelpPreservesDraftAndFocus(t *testing.T) {
	b, _ := fixture(t, "")
	frame, key := registryTestTerminal(t, b, func(ui *terminal) { ui.entry() })
	require.Contains(t, frame.text, "F1 Help")
	require.NotContains(t, frame.text, "Ctrl-N/P")
	key(tcell.KeyTab, 0)
	key(tcell.KeyRune, 'X')
	frame = key(tcell.KeyF1, 0)
	require.Contains(t, frame.text, "Shortcuts")
	require.Contains(t, frame.text, "Ctrl-N/P")
	require.Contains(t, frame.text, b.Config.Journal)
	frame = key(tcell.KeyF2, 0)
	require.Contains(t, frame.text, "Shortcuts", "help must not dispatch Save")
	frame = key(tcell.KeyEscape, 0)
	require.Contains(t, frame.text, "UNSAVED")
	require.Equal(t, "X", frame.value, "return to the same field, with the draft intact")
	require.Empty(t, read(t, b.Config.fixtureManual()))
}

func TestLaptopReceiptWorkflow(t *testing.T) {
	const journal = `2021-04-05 ! Electric company | Power bill
    Expense:615.000:Utility  $12
    Equity:218.000:Owner
`
	b, _ := fixture(t, journal)
	b.Config.Shortcuts = laptopShortcuts
	frame, key := registryTestTerminal(t, b, func(ui *terminal) { ui.checkBooks() })
	require.Contains(t, frame.text, "Ctrl-G Help")
	require.Contains(t, frame.text, "Ctrl-R Receipts")
	require.NotContains(t, frame.text, "F7")
	require.Contains(t, key(tcell.KeyCtrlG, 0).text, "Shortcuts")
	require.Contains(t, key(tcell.KeyCtrlR, 0).text, "Shortcuts", "help must not open a picker")
	key(tcell.KeyCtrlG, 0)
	frame = key(tcell.KeyCtrlR, 0)
	require.Contains(t, frame.text, "Ctrl-G Help")
	require.Contains(t, frame.text, "Ctrl-O Use links")
	require.Contains(t, frame.text, "Ctrl-F Unused/all")
	require.NotContains(t, frame.text, "F2")
	key(tcell.KeyRune, 'a')
	require.Equal(t, "a?", key(tcell.KeyRune, '?').value, "letters are text in a filter")
	require.Contains(t, key(tcell.KeyCtrlG, 0).text, "Ctrl-G Back")
	require.Equal(t, "a?", key(tcell.KeyEscape, 0).value)
	key(tcell.KeyCtrlU, 0)
	require.Contains(t, key(tcell.KeyCtrlF, 0).text, "Unused + attached")
	key(tcell.KeyEnter, 0)
	frame = key(tcell.KeyCtrlO, 0)
	require.Contains(t, frame.text, "Ctrl-O Save")
	require.Contains(t, frame.text, "receipt: receipts/power.pdf")
	require.Equal(t, journal, read(t, b.Config.fixtureManual()))
	require.Contains(t, key(tcell.KeyCtrlO, 0).text, "Transaction saved")
	require.Contains(t, key(tcell.KeyEnter, 0).text, "The books pass")
}

func TestLaptopJournalAndEntryShortcuts(t *testing.T) {
	b, _ := recognitionFixture(t)
	b.Config.Shortcuts = laptopShortcuts
	frame, key := registryTestTerminal(t, b, func(ui *terminal) { ui.journalEntryList("test-tax") })
	require.Contains(t, frame.text, "Ctrl-T Amortize posting")
	key(tcell.KeyRune, '/')
	key(tcell.KeyRune, 'a')
	require.Equal(t, "a?", key(tcell.KeyRune, '?').value)
	require.Contains(t, key(tcell.KeyEscape, 0).text, "Ctrl-T Amortize posting")
	require.Contains(t, key(tcell.KeyCtrlT, 0).text, "Select the asset posting")
	key(tcell.KeyEscape, 0)
	frame = key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "Save (Ctrl-O)")
	require.Contains(t, frame.text, "Ctrl-R Receipts")
	require.Contains(t, frame.text, "Ctrl-T Amortize")
	frame = key(tcell.KeyF1, 0)
	require.Contains(t, frame.text, "Ctrl-J Ledger editor")
	require.Contains(t, frame.text, "Ctrl-F Service")
	require.NotContains(t, frame.text, "F1 Back")
	key(tcell.KeyCtrlG, 0)
	require.Contains(t, key(tcell.KeyCtrlR, 0).text, "Find receipt")
	require.Contains(t, key(tcell.KeyF3, 0).text, "Unused + attached")
	key(tcell.KeyEscape, 0)
	require.Contains(t, key(tcell.KeyCtrlO, 0).text, "Transaction saved")
}

func TestCheckBooksListsUndeclaredPayeesAndKeepsNativeDetail(t *testing.T) {
	const journal = `2021-03-02 Missing vendor | Later
    ; memo: private check number
    Expense:615.000:Utility  $8
    Bank:131.200:Checking  $-8

2021-03-01 Missing vendor|Earlier
    Expense:615.000:Utility  $12
    Bank:131.200:Checking  $-12

2021-03-03 Another name
    Expense:615.000:Utility  $7
    Bank:131.200:Checking  $-7

2021-03-04 POWER ONLINE | Known alias
    Expense:615.000:Utility  $7
    Bank:131.200:Checking  $-7
`
	b, _ := fixture(t, journal)
	b = enableTestPayees(t, b)
	_, _, err := b.AddPayeeAlias("Electric company", "POWER ONLINE")
	require.NoError(t, err)
	before, err := b.snapshot()
	require.NoError(t, err)
	var app *tview.Application
	_, key := registryTestTerminal(t, b, func(ui *terminal) {
		app = ui.app
		ui.menu()
	})
	frame := key(tcell.KeyRune, '4')
	require.Contains(t, frame.text, "Undeclared payees (2)")
	require.Contains(t, frame.text, "payees.yaml")
	require.Contains(t, frame.text, "Another name")
	require.Contains(t, frame.text, "D hledger error")
	require.NotContains(t, frame.text, "private check number")
	require.NotContains(t, frame.text, "POWER ONLINE")
	table := app.GetFocus().(*tview.Table)
	require.Equal(t, "Missing vendor", table.GetCell(2, 0).Text)
	require.Equal(t, "2", table.GetCell(2, 1).Text)
	require.Equal(t, "2021-03-01  books/2021/manual.journal:6", table.GetCell(2, 2).Text)
	key(tcell.KeyDown, 0)
	frame = key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "2021-03-01  books/2021/manual.journal:6")
	require.Contains(t, frame.text, "2021-03-02  books/2021/manual.journal:1")
	key(tcell.KeyEscape, 0)
	frame = key(tcell.KeyRune, 'd')
	require.Contains(t, frame.text, "hledger check --strict payees")
	require.Contains(t, frame.text, "has not been declared")
	key(tcell.KeyEscape, 0)
	row, _ := table.GetSelection()
	require.Equal(t, 2, row)
	require.Contains(t, key(tcell.KeyEscape, 0).text, "Bank statements")
	after, err := b.snapshot()
	require.NoError(t, err)
	require.Equal(t, before, after)
}

func TestCheckBooksOtherFailureScrolls(t *testing.T) {
	b, _ := fixture(t, "2021-01-01 Deposit | Invalid\n    Expense:615.000:Utility  $1\n    Bank:131.200:Checking  $-1\n")
	var app *tview.Application
	frame, key := registryTestTerminal(t, b, func(ui *terminal) {
		app = ui.app
		ui.checkBooks()
	})
	require.IsType(t, (*tview.TextView)(nil), app.GetFocus())
	require.Contains(t, frame.text, "Deposit transaction must not contain Expense postings")
	require.Contains(t, frame.text, "PgUp/PgDn Scroll")
	require.Contains(t, key(tcell.KeyEscape, 0).text, "Bank statements")
}

func TestProgressScreenFramesStatusBetweenBannerAndControls(t *testing.T) {
	styles := tview.Styles
	applyTUITheme()
	t.Cleanup(func() { tview.Styles = styles })
	s := tcell.NewSimulationScreen("UTF-8")
	app := tview.NewApplication().SetScreen(s)
	t.Cleanup(s.Fini)
	s.SetSize(60, 10)
	showWatScreen(app, "AI account suggestions", "", progressPanel().SetText("Matching statement rows to accounts..."), "Esc Skip suggestions")
	app.ForceDraw()
	background := func(x, y int) tcell.Color {
		_, _, style, _ := s.GetContent(x, y)
		_, bg, _ := style.Decompose()
		return bg
	}
	require.Equal(t, background(2, 0), background(59, 0), "the banner extends beyond its title")
	require.NotEqual(t, background(59, 0), background(58, 4), "the workspace is distinct from the banner")
	left, _, _, _ := s.GetContent(0, 1)
	right, _, _, _ := s.GetContent(59, 8)
	require.Equal(t, tview.Borders.TopLeftFocus, left)
	require.Equal(t, tview.Borders.BottomRightFocus, right)
	f, _, _, _ := s.GetContent(1, 9)
	require.Equal(t, 'F', f, "the action bar stays below the frame")
}

func TestNarrowActionBarKeepsHelpAndWholeShortcuts(t *testing.T) {
	s := tcell.NewSimulationScreen("UTF-8")
	require.NoError(t, s.Init())
	t.Cleanup(s.Fini)
	bar := actionBar("F1 Help | F2 Save | F6 Split deposit by payer")
	draw := func(width int) string {
		s.SetSize(width, 24)
		bar.SetRect(0, 23, width, 1)
		bar.Draw(s)
		var line strings.Builder
		for x := 0; x < width; x++ {
			r, _, _, _ := s.GetContent(x, 23)
			line.WriteRune(r)
		}
		return line.String()
	}
	line := draw(26)
	require.Contains(t, line, "F1 Help")
	require.Contains(t, line, "F2 Save")
	require.NotContains(t, line, "F6")
	_, _, keyStyle, _ := s.GetContent(1, 23)
	_, _, labelStyle, _ := s.GetContent(4, 23)
	fg, bg, _ := keyStyle.Decompose()
	require.NotEqual(t, fg, bg)
	require.NotEqual(t, labelStyle, keyStyle)
	require.Contains(t, draw(80), "F6 Split deposit by payer")
}

func TestTerminalRecordReviewAndCancel(t *testing.T) {
	books, _ := fixture(t, "; original text\n")
	t.Setenv("VISUAL", helperEditor(t, books))
	screen := tcell.NewSimulationScreen("UTF-8")
	app := tview.NewApplication().SetScreen(screen)
	screen.SetSize(120, 40)
	ui := &terminal{app: app, books: books}
	frames := make(chan terminalFrame, 100)
	app.SetAfterDrawFunc(func(_ tcell.Screen) {
		width, height := screen.Size()
		var text strings.Builder
		for y := 0; y < height; y++ {
			for x := 0; x < width; x++ {
				r, _, _, _ := screen.GetContent(x, y)
				text.WriteRune(r)
			}

			text.WriteByte('\n')
		}
		frames <- terminalFrame{text: text.String()}
	})
	ui.menu()
	done := make(chan error, 1)
	go func() { done <- app.Run() }()
	t.Cleanup(app.Stop)
	next := func() terminalFrame {
		t.Helper()
		select {
		case frame := <-frames:
			switch focus := app.GetFocus().(type) {
			case *tview.Button:
				frame.focus = focus.GetLabel()
			case *tview.InputField:
				frame.focus = focus.GetLabel()
				frame.value = focus.GetText()
				frame.x, frame.y, _, _ = focus.GetRect()
			}
			return frame
		case err := <-done:
			t.Fatalf("terminal exited unexpectedly: %v", err)
		case <-time.After(5 * time.Second):
			t.Fatal("terminal did not draw")
		}
		return terminalFrame{}
	}
	key := func(key tcell.Key, r rune) terminalFrame {
		t.Helper()
		app.QueueEvent(tcell.NewEventKey(key, r, tcell.ModNone))
		return next()
	}
	typeText := func(text string) {
		t.Helper()
		for _, r := range text {
			key(tcell.KeyRune, r)
		}
	}
	require.Contains(t, next().text, "Water Accounting Terminal")
	frame := key(tcell.KeyRune, '5')
	require.Contains(t, frame.text, "UNSAVED")
	require.Equal(t, "Date (YYYY-MM-DD)", frame.focus)
	frame = key(tcell.KeyF2, 0)
	require.Contains(t, frame.text, "date must be")
	require.Equal(t, "; original text\n", read(t, books.Config.fixtureManual()))
	key(tcell.KeyEnter, 0)
	frame = key(tcell.KeyBacktab, 0)
	require.Equal(t, "Back (Esc)", frame.focus)
	frame = key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "Discard this unsaved transaction")
	frame = key(tcell.KeyEnter, 0)
	require.Equal(t, "Back (Esc)", frame.focus)
	frame = key(tcell.KeyTab, 0)
	require.Equal(t, "Date (YYYY-MM-DD)", frame.focus)
	frame = key(tcell.KeyDown, 0)
	require.Equal(t, "Payee", frame.focus)
	frame = key(tcell.KeyUp, 0)
	require.Equal(t, "Date (YYYY-MM-DD)", frame.focus)
	typeText("2021-04-05")
	key(tcell.KeyTab, 0)
	typeText("Electric company")
	key(tcell.KeyTab, 0)
	typeText("Power bill")
	key(tcell.KeyTab, 0)
	typeText("check-7")
	key(tcell.KeyTab, 0)
	typeText("receipts/power.pdf")
	frame = key(tcell.KeyDown, 0)
	accountX, firstY := frame.x, frame.y
	typeText("pow")
	frame = key(tcell.KeyTab, 0)
	require.Equal(t, firstY, frame.y)
	require.Greater(t, frame.x, accountX)
	key(tcell.KeyBacktab, 0)
	key(tcell.KeyEnter, 0)
	frame = key(tcell.KeyDown, 0)
	require.Equal(t, accountX, frame.x)
	require.Equal(t, firstY+1, frame.y)
	frame = key(tcell.KeyUp, 0)
	require.Equal(t, accountX, frame.x)
	require.Equal(t, firstY, frame.y)
	key(tcell.KeyTab, 0)
	typeText("12.34")
	key(tcell.KeyTab, 0)
	typeText("bank")
	key(tcell.KeyEnter, 0)
	key(tcell.KeyTab, 0)
	typeText("-12.34")
	frame = key(tcell.KeyTab, 0)
	require.Equal(t, "Save (F2)", frame.focus)
	frame = key(tcell.KeyTab, 0)
	require.Equal(t, "Add posting", frame.focus)
	frame = key(tcell.KeyEnter, 0)
	require.Equal(t, accountX, frame.x)
	require.Equal(t, firstY+2, frame.y)
	key(tcell.KeyTab, 0)
	key(tcell.KeyTab, 0)
	key(tcell.KeyTab, 0)
	frame = key(tcell.KeyTab, 0)
	require.Equal(t, "Remove last posting", frame.focus)
	frame = key(tcell.KeyEnter, 0)
	require.Equal(t, accountX, frame.x)
	require.Equal(t, firstY+1, frame.y)
	frame = key(tcell.KeyTab, 0)
	require.Equal(t, "-12.34", frame.value)
	frame = key(tcell.KeyTab, 0)
	require.Equal(t, "Save (F2)", frame.focus)
	require.Contains(t, frame.text, "Balance: $0.00 | Balanced")
	require.Contains(t, frame.text, "Back (Esc)")
	require.Equal(t, "; original text\n", read(t, books.Config.fixtureManual()))
	frame = key(tcell.KeyF4, 0)
	require.Contains(t, frame.text, "Edited power")
	require.Contains(t, frame.text, "$-15.00")
	require.Equal(t, "; original text\n", read(t, books.Config.fixtureManual()))
	frame = key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "Transaction saved and validated")
	saved := read(t, books.Config.fixtureManual())
	require.Contains(t, saved, "2021-04-05 Electric company | Edited power")
	require.Contains(t, saved, "Expense:615.000:Utility  $15.00")
	require.Contains(t, saved, "Bank:131.200:Checking  $-15.00")
	key(tcell.KeyEnter, 0)
	frame = key(tcell.KeyRune, '2')
	require.Contains(t, frame.text, "Electric company")
	frame = key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "Revise working transaction")
	key(tcell.KeyTab, 0)
	key(tcell.KeyTab, 0)
	frame = key(tcell.KeyTab, 0)
	require.Equal(t, "Memo", frame.focus)
	require.Equal(t, "check-7", frame.value)
	for range "check-7" {
		key(tcell.KeyBackspace2, 0)
	}
	typeText("check-8")
	for i := 0; i < 6; i++ {
		frame = key(tcell.KeyTab, 0)
	}
	require.Equal(t, "Save (F2)", frame.focus, "Save must immediately follow the final field when revising")
	frame = key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "Transaction saved and validated")
	saved = read(t, books.Config.fixtureManual())
	require.Contains(t, saved, "; memo: check-8")
	require.Equal(t, 1, strings.Count(saved, "; id:"))
	frame = key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "Review / revise journal")
	key(tcell.KeyEnter, 0)
	key(tcell.KeyTab, 0)
	typeText("UNSAVED")
	frame = key(tcell.KeyEscape, 0)
	require.Contains(t, frame.text, "Press Esc again to discard")
	require.Equal(t, saved, read(t, books.Config.fixtureManual()))
	frame = key(tcell.KeyEscape, 0)
	require.Contains(t, frame.text, "Review / revise journal")
	require.Equal(t, saved, read(t, books.Config.fixtureManual()), "cancelling a revision must preserve the saved entry")
	key(tcell.KeyEscape, 0)
	key(tcell.KeyRune, '5')
	key(tcell.KeyTab, 0)
	typeText("elect")
	frame = key(tcell.KeyEnter, 0)
	require.Equal(t, "Electric company", frame.value)
	key(tcell.KeyTab, 0)
	typeText("edited")
	frame = key(tcell.KeyEnter, 0)
	require.Equal(t, "Edited power", frame.value)
	frame = key(tcell.KeyEscape, 0)
	require.Contains(t, frame.text, "Discard this unsaved transaction")
	frame = key(tcell.KeyEscape, 0)
	require.Contains(t, frame.text, "Water Accounting Terminal")
	require.Equal(t, saved, read(t, books.Config.fixtureManual()))
	key(tcell.KeyRune, '5')
	for _, value := range []string{
		"2021-04-06", "Electric company", "Direct save", "", "",
		"Expense:615.000:Utility", "12.34", "Bank:131.200:Checking", "-12.34",
	} {
		typeText(value)
		key(tcell.KeyTab, 0)
	}
	frame = key(tcell.KeyF2, 0)
	require.Contains(t, frame.text, "Transaction saved and validated")
	require.Contains(t, read(t, books.Config.fixtureManual()), "2021-04-06 Electric company | Direct save")
	key(tcell.KeyEnter, 0)
	app.QueueEvent(tcell.NewEventKey(tcell.KeyRune, 'q', tcell.ModNone))
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("terminal did not exit")
	}
}

func TestJournalBrowserUsesRightAlignedBankColumns(t *testing.T) {
	books, _ := fixture(t, testEntry().journalText("entry"))
	ui := &terminal{app: tview.NewApplication(), books: books}
	ui.journalEntries()
	table, ok := ui.app.GetFocus().(*tview.Table)
	require.True(t, ok)
	require.Equal(t, 5, table.GetColumnCount())
	require.Equal(t, "Bank change", table.GetCell(0, 3).Text)
	require.Equal(t, tview.AlignRight, table.GetCell(0, 3).Align)
	require.Equal(t, "Bank balance", table.GetCell(0, 4).Text)
	require.Equal(t, tview.AlignRight, table.GetCell(0, 4).Align)
	require.Equal(t, "-12.34", table.GetCell(1, 3).Text)
	require.Equal(t, tview.AlignRight, table.GetCell(1, 3).Align)
	require.Equal(t, "-12.34", table.GetCell(1, 4).Text)
	require.Equal(t, tview.AlignRight, table.GetCell(1, 4).Align)
	for row := 0; row < table.GetRowCount(); row++ {
		for column := 0; column < table.GetColumnCount(); column++ {
			require.NotContains(t, table.GetCell(row, column).Text, "Enter to revise")
		}
	}
}

func TestEmptyJournalBrowserCanReturnToMenu(t *testing.T) {
	for name, event := range map[string]*tcell.EventKey{
		"enter":  tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone),
		"escape": tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone),
		"q":      tcell.NewEventKey(tcell.KeyRune, 'q', tcell.ModNone),
	} {
		t.Run(name, func(t *testing.T) {
			books, _ := fixture(t, "")
			ui := &terminal{app: tview.NewApplication(), books: books}
			ui.journalEntries()
			list, ok := ui.app.GetFocus().(*tview.List)
			require.True(t, ok)
			require.Equal(t, 1, list.GetItemCount())
			empty, detail := list.GetItemText(0)
			require.Equal(t, "Back to menu", empty)
			require.Equal(t, "No journal transactions have been recorded", detail)
			list.InputHandler()(event, func(tview.Primitive) {})
			menu, ok := ui.app.GetFocus().(*tview.List)
			require.True(t, ok)
			label, _ := menu.GetItemText(0)
			require.Equal(t, "Bank statements", label)
		})
	}
}

func TestSplashFillsGlassAndOpensMenu(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		screen := tcell.NewSimulationScreen("UTF-8")
		app := tview.NewApplication().SetScreen(screen)
		screen.SetSize(40, 24)
		ui := &terminal{app: app, books: &Books{Config: Config{Name: "Example Water"}}}
		ui.captureGlobalInput()
		stop := ui.splash()
		defer stop()
		done := make(chan error, 1)
		go func() { done <- app.Run() }()
		defer func() {
			app.Stop()
			require.NoError(t, <-done)
		}()
		frame := func() string {
			synctest.Wait()
			var out strings.Builder
			w, h := screen.Size()
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					ch, _, _, _ := screen.GetContent(x, y)
					out.WriteRune(ch)
				}
				out.WriteByte('\n')
			}
			return out.String()
		}
		empty := frame()
		require.Contains(t, empty, "Example Water")
		require.NotContains(t, empty, "█")
		time.Sleep(750 * time.Millisecond)
		filling := frame()
		require.Contains(t, filling, "┃")
		require.Contains(t, filling, "█")
		time.Sleep(749 * time.Millisecond)
		full := frame()
		require.Greater(t, strings.Count(full, "█"), strings.Count(filling, "█"))
		require.NotContains(t, full, "Bank statements")
		time.Sleep(time.Millisecond)
		require.Contains(t, frame(), "Bank statements")
	})
}

func TestSplashSkipConsumesShortcut(t *testing.T) {
	app := tview.NewApplication()
	ui := &terminal{app: app, books: &Books{}}
	stop := ui.splash()
	defer stop()
	app.GetFocus().InputHandler()(tcell.NewEventKey(tcell.KeyRune, '5', tcell.ModNone), func(p tview.Primitive) { app.SetFocus(p) })
	require.IsType(t, (*tview.List)(nil), app.GetFocus(), "skip should land on the menu, not enter a transaction")
}

func TestControlCStopsTerminalCleanly(t *testing.T) {
	app := tview.NewApplication()
	screen := tcell.NewSimulationScreen("UTF-8")
	require.NoError(t, screen.Init())
	app.SetScreen(screen)
	ui := &terminal{app: app}
	ui.captureGlobalInput()
	app.SetRoot(tview.NewBox(), true)
	done := make(chan error, 1)
	go func() { done <- app.Run() }()
	app.QueueEvent(tcell.NewEventKey(tcell.KeyCtrlC, 0, tcell.ModNone))
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("Ctrl-C did not stop the terminal")
	}
}

func TestEntryGridCompletionAndNavigation(t *testing.T) {
	app := tview.NewApplication()
	screen := tcell.NewSimulationScreen("UTF-8")
	require.NoError(t, screen.Init())
	t.Cleanup(screen.Fini)
	screen.SetSize(100, 24)
	bank := "Bank:131.200:Checking"
	savings := "Asset:131.300:Savings"
	payee := "City [red] Water"
	draft := &Draft{
		books:    &Books{},
		payees:   []string{payee},
		accounts: []string{bank, savings, "Expense:615.000:Utility"},
		history:  completionHistory{payees: []string{payee}, descriptions: []string{"Power bill"}},
	}
	entry := Entry{Postings: make([]Posting, 2)}
	focus := 0
	added, saved := false, false
	grid := newEntryGrid(app, &entry, draft, &focus,
		func() { added = true }, func() {}, func() { saved = true }, func() {})
	grid.SetRect(0, 0, 100, 24)
	app.SetFocus(grid.controls[0].primitive)
	draw := func() { grid.Draw(screen) }
	draw()
	key := func(key tcell.Key, r rune) {
		t.Helper()
		grid.InputHandler()(tcell.NewEventKey(key, r, tcell.ModNone), func(p tview.Primitive) { app.SetFocus(p) })
		draw()
	}
	typeText := func(text string) {
		for _, r := range text {
			key(tcell.KeyRune, r)
		}
	}
	assertFocus := func(index int) {
		t.Helper()
		require.Equal(t, index, focus)
		require.Same(t, grid.controls[index].primitive, app.GetFocus())
	}
	key(tcell.KeyBacktab, 0)
	assertFocus(12)
	key(tcell.KeyTab, 0)
	assertFocus(0)
	key(tcell.KeyUp, 0)
	assertFocus(0)
	key(tcell.KeyDown, 0)
	typeText("city")
	key(tcell.KeyDown, 0)
	assertFocus(2)
	require.Equal(t, "city", entry.Payee, "arrows must not accept completion")
	key(tcell.KeyUp, 0)
	key(tcell.KeyEnter, 0)
	require.Equal(t, payee, entry.Payee, "completion must preserve literal color-tag text")
	key(tcell.KeyEnter, 0)
	assertFocus(2)
	typeText("BILL")
	key(tcell.KeyEnter, 0)
	require.Equal(t, "Power bill", entry.Description)
	key(tcell.KeyTab, 0)
	key(tcell.KeyDown, 0)
	key(tcell.KeyDown, 0)
	assertFocus(5)
	typeText("13")
	key(tcell.KeyTab, 0)
	assertFocus(6)
	require.Equal(t, "13", entry.Postings[0].Account)
	x1, y1, _, _ := grid.controls[5].primitive.GetRect()
	x2, y2, _, _ := grid.controls[6].primitive.GetRect()
	require.Equal(t, y1, y2)
	require.Greater(t, x2, x1, "account and amount must occupy separate columns")
	key(tcell.KeyDown, 0)
	assertFocus(8)
	key(tcell.KeyDown, 0)
	assertFocus(8)
	key(tcell.KeyUp, 0)
	assertFocus(6)
	key(tcell.KeyBacktab, 0)
	assertFocus(5)
	key(tcell.KeyCtrlN, 0)
	require.Equal(t, "13", entry.Postings[0].Account, "cycling must preserve the query")
	key(tcell.KeyCtrlP, 0)
	key(tcell.KeyCtrlN, 0)
	key(tcell.KeyEnter, 0)
	require.Equal(t, savings, entry.Postings[0].Account)
	key(tcell.KeyDown, 0)
	assertFocus(7)
	typeText("131.2")
	key(tcell.KeyEnter, 0)
	require.Equal(t, bank, entry.Postings[1].Account)
	key(tcell.KeyTab, 0)
	assertFocus(8)
	key(tcell.KeyTab, 0)
	assertFocus(9)
	key(tcell.KeyEnter, 0)
	require.True(t, saved)
	require.False(t, added)
	key(tcell.KeyTab, 0)
	assertFocus(10)
	key(tcell.KeyEnter, 0)
	require.True(t, added)
	key(tcell.KeyTab, 0)
	assertFocus(12) // The disabled remove button is skipped.
	key(tcell.KeyBacktab, 0)
	assertFocus(10)
	key(tcell.KeyBacktab, 0)
	assertFocus(9)
	key(tcell.KeyUp, 0)
	assertFocus(7)

	entry.Postings[0].Account = bank
	focus = 5
	grid = newEntryGrid(app, &entry, draft, &focus,
		func() {}, func() {}, func() {}, func() {})
	grid.SetRect(0, 0, 100, 24)
	app.SetFocus(grid.controls[5].primitive)
	draw()
	key(tcell.KeyEnter, 0)
	assertFocus(5)
	require.Equal(t, bank, entry.Postings[0].Account, "opening the chooser must not clear the current account")
	key(tcell.KeyDown, 0)
	assertFocus(5)
	key(tcell.KeyEnter, 0)
	require.Equal(t, savings, entry.Postings[0].Account)
	assertFocus(5)
	key(tcell.KeyTab, 0)
	assertFocus(6)

	entry.Postings = make([]Posting, 30)
	grid = newEntryGrid(app, &entry, draft, &focus,
		func() {}, func() {}, func() {}, func() {})
	grid.SetRect(0, 0, 60, 10)
	app.SetFocus(grid.controls[64].primitive)
	grid.Draw(screen)
	_, y, _, height := app.GetFocus().GetRect()
	require.GreaterOrEqual(t, y, 1)
	require.LessOrEqual(t, y+height, 9, "focused posting must scroll into the viewport")
	for _, index := range []int{65, 67, 68} {
		_, buttonY, _, buttonHeight := grid.controls[index].primitive.GetRect()
		require.GreaterOrEqual(t, buttonY, 1)
		require.LessOrEqual(t, buttonY+buttonHeight, 9, "actions must stay visible while posting rows scroll")
	}
	field, ok := grid.controls[64].primitive.(*tview.InputField)
	require.True(t, ok)
	field.SetText("-100")
	require.Contains(t, grid.balance.GetText(false), "To balance: +100.00 USD (debit)")
	other, ok := grid.controls[62].primitive.(*tview.InputField)
	require.True(t, ok)
	other.SetText("40")
	require.Contains(t, grid.balance.GetText(false), "To balance: +60.00 USD (debit)")
	other.SetText("100")
	require.Equal(t, "Balance: $0.00 | Balanced", grid.balance.GetText(false))
	other.SetText("-")
	require.Contains(t, grid.balance.GetText(false), "Balance unavailable: posting 29")
	other.SetText("")
	account, ok := grid.controls[63].primitive.(*tview.InputField)
	require.True(t, ok)
	app.SetFocus(account)
	account.SetText("13")
	account.Autocomplete()
	draw()
	_, balanceY, _, _ := grid.balance.GetRect()
	var balanceRow strings.Builder
	for x := 1; x < 59; x++ {
		r, _, _, _ := screen.GetContent(x, balanceY)
		balanceRow.WriteRune(r)
	}
	require.Contains(t, balanceRow.String(), "To balance: +100.00")
	_, backY, _, _ := grid.controls[68].primitive.GetRect()
	var actionRow strings.Builder
	for x := 1; x < 59; x++ {
		r, _, _, _ := screen.GetContent(x, backY)
		actionRow.WriteRune(r)
	}
	require.Contains(t, actionRow.String(), "Back (Esc)")
	app.SetFocus(grid.controls[64].primitive)
	key(tcell.KeyUp, 0)
	assertFocus(62)
	key(tcell.KeyBacktab, 0)
	assertFocus(61)
}
