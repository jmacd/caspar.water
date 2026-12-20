package wat

import (
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const splashDuration = 1500 * time.Millisecond

// Start the clock on the first visible frame, not while the terminal initializes.
func (ui *terminal) splash() func() {
	box := tview.NewBox().SetBackgroundColor(tuiBackground)
	var start time.Time
	var timer *time.Timer
	stop := func() {
		if timer != nil {
			timer.Stop()
		}
	}
	advance := func() {
		ui.app.QueueUpdateDraw(func() {
			if ui.app.GetFocus() != box {
				return
			}
			left := splashDuration - time.Since(start)
			if left <= 0 {
				ui.menu()
				return
			}
			timer.Reset(min(left, time.Second/30))
		})
	}
	box.SetDrawFunc(func(s tcell.Screen, x, y, w, h int) (int, int, int, int) {
		if start.IsZero() {
			start = time.Now()
			timer = time.AfterFunc(time.Second/30, advance)
		}
		drawSplash(s, ui.books.Config.Name, time.Since(start))
		return x, y, w, h
	})
	box.SetInputCapture(func(*tcell.EventKey) *tcell.EventKey {
		stop()
		ui.menu()
		return nil
	})
	ui.app.SetRoot(box, true)
	return stop
}

func drawSplash(s tcell.Screen, name string, elapsed time.Duration) {
	width, height := s.Size()
	if width < 27 || height < 12 {
		tview.Print(s, "WAT", 0, height/2, width, tview.AlignCenter, tuiHighlight)
		return
	}
	depth := min(6, height-10)
	x, y := (width-27)/2, max(0, (height-depth-13)/2)
	draw := func(col, row int, text string, color tcell.Color) {
		tview.Print(s, text, x+col, y+row, width-x-col, tview.AlignLeft, color)
	}
	draw(5, 0, "●━━━┳━━━●", tuiHighlight)
	draw(8, 1, "╭┴╮", tuiText)
	draw(0, 2, "╥───────╯ ╰──────────╮", tuiText)
	draw(0, 3, "║                    │", tuiMutedText)
	draw(0, 4, "╨─────────────────╮  │", tuiText)
	draw(18, 5, "╘══╛", tuiText)

	// The stream lands first, then the water rises in eighths of a cell.
	const fall = 250 * time.Millisecond
	const fill = time.Second
	level := int(max(0, min(elapsed-fall, fill)) * time.Duration(depth*8) / fill)
	bottom := 9 + depth
	draw(13, 8, "╷            ╷", tuiText)
	draw(13, bottom, "╰────────────╯", tuiText)
	blocks := []rune(" ▁▂▃▄▅▆▇█")
	frame := int(elapsed / (75 * time.Millisecond))
	for row := 9; row < bottom; row++ {
		draw(13, row, "│            │", tuiText)
		for col := 0; col < 12; col++ {
			n := level - 8*(bottom-1-row)
			if level > 0 && level < depth*8 && (col+frame)%4 < 2 {
				n++
			}
			if n > 0 {
				color := tuiAccent
				if col == 1 {
					color = tuiText
				}
				s.SetContent(x+14+col, y+row, blocks[min(n, 8)], nil, tcell.StyleDefault.Foreground(color).Background(tuiBackground))
			}
		}
	}
	length := bottom - 6
	head := min(bottom-level/8, 6+int(elapsed*time.Duration(length)/fall))
	// The last water only travels the three rows to the full glass.
	tail := 6 + int(max(0, elapsed-fill)*3/fall)
	for row := tail; row < head; row++ {
		draw(19, row, []string{"┃┆", "┆┃", "│┃", "┃│"}[(row+frame)%4], tuiAccent)
	}
	if y+bottom+2 < height {
		tview.Print(s, "[::b]Water Accounting Terminal", 0, y+bottom+2, width, tview.AlignCenter, tuiHighlight)
	}
	if y+bottom+3 < height {
		tview.Print(s, tview.Escape(name), 0, y+bottom+3, width, tview.AlignCenter, tuiText)
	}
}
