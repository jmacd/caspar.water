package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
)

type rehearsal struct {
	t             *testing.T
	dir           string
	width, height int
}

func newRehearsal(t *testing.T) rehearsal {
	t.Helper()
	styles := tview.Styles
	t.Cleanup(func() { tview.Styles = styles })
	r := rehearsal{t: t, dir: t.TempDir(), width: 120, height: 32}
	r.run("init", "--operator", "Example Operator")
	return r
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return data
}

func (r rehearsal) deliver(name string, data []byte) string {
	r.t.Helper()
	require.NoError(r.t, os.WriteFile(filepath.Join(r.dir, "inbox", name), data, 0600))
	return firstField(r.t, r.run("inbox"), `"`+name+`"`)
}

// Each command reopens the workspace. Only the terminal device is simulated.
func (r rehearsal) execute(script func(*keyboard), args ...string) (string, error) {
	r.t.Helper()
	var out bytes.Buffer
	opened := false
	cmd := command(func(app *tview.Application) error {
		if script == nil {
			return fmt.Errorf("unexpected editor for %q", args)
		}
		opened = true
		return r.play(app, script)
	})
	cmd.SetArgs(append([]string{"--workspace", r.dir}, args...))
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	r.t.Logf("wat2 %q", args)
	err := cmd.Execute()
	if script != nil && !opened && err == nil {
		r.t.Fatal("expected the terminal editor to open")
	}
	if out.Len() > 4096 {
		r.t.Logf("captured %d bytes", out.Len())
	} else if out.Len() > 0 {
		r.t.Log("\n" + out.String())
	}
	if err != nil {
		r.t.Logf("wat2: %v", err)
	}
	return out.String(), err
}

func (r rehearsal) run(args ...string) string {
	r.t.Helper()
	out, err := r.execute(nil, args...)
	require.NoError(r.t, err)
	return out
}

func (r rehearsal) edit(script func(*keyboard), args ...string) string {
	r.t.Helper()
	out, err := r.execute(script, args...)
	require.NoError(r.t, err)
	return out
}

func firstField(t *testing.T, output, contains string) string {
	t.Helper()
	for line := range strings.Lines(output) {
		if strings.Contains(line, contains) {
			return strings.Fields(line)[0]
		}
	}
	t.Fatalf("missing row containing %q:\n%s", contains, output)
	return ""
}

type keyboard struct {
	t      *testing.T
	app    *tview.Application
	frames chan string
	done   chan struct{}
	err    error
	screen string
}

func (r rehearsal) play(app *tview.Application, script func(*keyboard)) error {
	t := r.t
	device := tcell.NewSimulationScreen("UTF-8")
	app.SetScreen(device)
	device.SetSize(r.width, r.height)
	t.Logf("editor: %dx%d", r.width, r.height)
	k := &keyboard{t: t, app: app, frames: make(chan string, 2), done: make(chan struct{})}
	// Synchronize with the redraw of the actual key, not a resize or a timer.
	draw := true
	capture := app.GetInputCapture()
	app.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		draw = true
		if capture != nil {
			return capture(event)
		}
		return event
	})
	app.SetAfterDrawFunc(func(s tcell.Screen) {
		if !draw {
			return
		}
		draw = false
		var frame strings.Builder
		width, height := s.Size()
		for y := 0; y < height; y++ {
			for x := 0; x < width; x++ {
				ch, _, _, _ := s.GetContent(x, y)
				frame.WriteRune(ch)
			}
			frame.WriteByte('\n')
		}
		k.frames <- frame.String()
	})
	go func() {
		k.err = app.Run()
		close(k.done)
	}()
	defer func() {
		app.Stop()
		select {
		case <-k.done:
		case <-time.After(5 * time.Second):
			t.Error("editor failed to stop")
		}
	}()
	k.next("initial draw")
	script(k)
	select {
	case <-k.done:
		return k.err
	case frame := <-k.frames:
		t.Fatalf("expected editor to exit, got another frame:\n%s", frame)
	case <-time.After(5 * time.Second):
		t.Fatalf("editor still open after last key:\n%s", k.screen)
	}
	return nil
}

func (k *keyboard) next(action string) {
	k.t.Helper()
	select {
	case k.screen = <-k.frames:
	case <-k.done:
		k.t.Fatalf("unexpected editor exit after %s: %v\n%s", action, k.err, k.screen)
	case <-time.After(10 * time.Second):
		k.t.Fatalf("no redraw after %s:\n%s", action, k.screen)
	}
}

func (k *keyboard) key(keys ...tcell.Key) {
	k.t.Helper()
	for _, key := range keys {
		event := tcell.NewEventKey(key, 0, tcell.ModNone)
		k.app.QueueEvent(event)
		k.next(event.Name())
	}
}

func (k *keyboard) typeText(text string) {
	k.t.Helper()
	for _, ch := range text {
		k.app.QueueEvent(tcell.NewEventKey(tcell.KeyRune, ch, tcell.ModNone))
		k.next(fmt.Sprintf("typing %q", ch))
	}
}

func (k *keyboard) tabTo(label string) {
	k.t.Helper()
	for range 32 {
		if field, ok := k.app.GetFocus().(*tview.InputField); ok && field.GetLabel() == label {
			return
		}
		k.key(tcell.KeyTab)
	}
	k.t.Fatalf("cannot tab to %q:\n%s", label, k.screen)
}

func (k *keyboard) replace(label, text string) {
	k.t.Helper()
	k.tabTo(label)
	k.key(tcell.KeyEnd, tcell.KeyCtrlU)
	k.typeText(text)
}

func (k *keyboard) expect(text string) {
	k.t.Helper()
	if !strings.Contains(k.screen, text) {
		k.t.Fatalf("expected %q on screen:\n%s", text, k.screen)
	}
	k.t.Logf("screen: %s", text)
}

func (k *keyboard) exit(key tcell.Key) {
	k.t.Helper()
	k.t.Log("\n" + k.screen)
	k.app.QueueEvent(tcell.NewEventKey(key, 0, tcell.ModNone))
}

func TestRehearsal(t *testing.T) {
	if _, err := exec.LookPath("hledger"); err != nil {
		t.Skip("rehearsal requires hledger on PATH")
	}
	t.Run("paper", rehearsePaper)
	t.Run("year", rehearseYear)
	t.Run("pdf", rehearsePDF)
	t.Run("terminal", rehearseTerminal)
}

func rehearsePaper(t *testing.T) {
	r := newRehearsal(t)
	original := fixture(t, "first-month.journal")
	doc := r.deliver("first-month.journal", original)
	r.run("inbox", "accept", doc, "--apply")
	month := r.run("month", "2022-01")
	require.Contains(t, month, "Find expense evidence")
	require.NotContains(t, month, "Example Lab")
	entry := firstField(t, month, "Example Operator")
	review := []string{"history", "review", entry, "--paper", "December binder p4", "--service-month", "2021-12"}
	require.Contains(t, r.run(review...), "2021-12-31 Example Operator")
	require.NotContains(t, r.run("month", "2021-12"), entry)
	r.run(append(review, "--apply")...)
	require.Contains(t, r.run("month", "2021-12"), entry)
	require.Contains(t, r.run("month", "2022-01"), "Example Power")
	require.Equal(t, 1, strings.Count(r.run("history", "journal"), "Equity:218.402:Owner:Cash"))
	after, err := os.ReadFile(filepath.Join(r.dir, "inbox", "first-month.journal"))
	require.NoError(t, err)
	require.Equal(t, original, after)

	// Start a paper bill, save the incomplete draft, then resume in a new CLI.
	pending := r.edit(func(k *keyboard) {
		k.expect("Record invoice")
		k.key(tcell.KeyF1)
		k.expect("Shortcuts")
		k.key(tcell.KeyEscape, tcell.KeyF3)
		k.expect("Paper record: February binder p7")
		k.key(tcell.KeyEscape)
		k.typeText("2022-02-28")
		k.tabTo("Payee")
		k.typeText("Example Operator")
		k.tabTo("Description")
		k.typeText("February treatment")
		k.tabTo("Service (YYYY-MM)")
		k.typeText("2022-02")
		k.tabTo("Total due (USD)")
		k.typeText("210.00")
		k.key(tcell.KeyF2)
		k.expect("Posting blocked")
		k.expect("posting 1: choose an account")
		k.exit(tcell.KeyF2)
	}, "invoice", "paper", "February binder p7")
	require.Contains(t, pending, "pending review")
	invoice := firstField(t, r.run("month", "2022-02"), "Example Operator")
	_, err = r.execute(nil, "invoice", "post", invoice, "--apply")
	require.ErrorContains(t, err, "not been confirmed")

	confirmed := r.edit(func(k *keyboard) {
		k.expect("February treatment")
		k.tabTo("Total due (USD)")
		k.key(tcell.KeyTab)
		k.typeText("650.2")
		k.key(tcell.KeyEnter, tcell.KeyTab)
		k.key(tcell.KeyF2)
		k.expect("posting 1: enter the USD amount for Expense:650.200:Operations:Operator")
		k.key(tcell.KeyEscape)
		k.typeText("180.00")
		k.key(tcell.KeyTab, tcell.KeyTab)
		k.typeText("-210.00")
		k.expect("To balance: +30.00")
		k.key(tcell.KeyTab, tcell.KeyTab, tcell.KeyEnter)
		k.typeText("618")
		k.key(tcell.KeyEnter, tcell.KeyTab)
		k.typeText("30.00")
		k.expect("Balance: $0.00 | Balanced")
		k.key(tcell.KeyF2)
		k.expect("Confirm invoice")
		k.expect("Expense:618.000:Chemical:Chlorine")
		k.exit(tcell.KeyF2)
	}, "invoice", "review", invoice)
	require.Contains(t, confirmed, "Confirmed")
	require.Contains(t, r.run("invoice", "post", invoice), "PREVIEW ONLY")
	require.Contains(t, r.run("payables", "--as-of", "2022-02-28"), "Owed (A line 17.2): $0.00")
	r.run("invoice", "post", invoice, "--apply")
	require.Contains(t, r.run("invoice", "post", invoice, "--apply"), "Already posted")
	require.Contains(t, r.run("payables", "--as-of", "2022-02-27"), "Owed (A line 17.2): $0.00")
	report := r.run("payables", "--as-of", "2022-02-28")
	require.Contains(t, report, "Owed (A line 17.2): $210.00")
	require.Contains(t, report, "650.2  $180.00")
	require.Contains(t, report, "618  $30.00")
	require.Contains(t, r.run("check"), "1 posted invoices, 0 pending")
}
