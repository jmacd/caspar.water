package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/term"
)

type inventoryRow struct {
	service, instance, arch, selected, disk, observed, status string
	failed                                                    bool
}

type colors bool

func terminalColors(out io.Writer) colors {
	f, ok := out.(*os.File)
	return colors(ok && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" && term.IsTerminal(int(f.Fd())))
}

func (c colors) paint(code, text string) string {
	if !c {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (c colors) status(text string, failed, mixed bool) string {
	switch {
	case failed:
		return c.paint("1;31", text)
	case mixed || strings.Contains(text, "mixed") || strings.Contains(text, "pending") ||
		strings.Contains(text, "waiting") || text == "package inactive":
		return c.paint("33", text)
	case text == "disabled" || text == "local only":
		return c.paint("2", text)
	case strings.Contains(text, "running"):
		return c.paint("36", text)
	default:
		return c.paint("32", text)
	}
}

func (c colors) promotion(text string) string {
	if strings.Contains(text, "blocked:") {
		return c.paint("33", text)
	}
	return text
}

// Color only the final column before alignment. Escape sequences elsewhere
// would count towards tabwriter's column widths.
func printTable(out io.Writer, color colors, header string, rows []string) error {
	var buf strings.Builder
	table := tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, header)
	for _, row := range rows {
		fmt.Fprintln(table, row)
	}
	if err := table.Flush(); err != nil {
		return err
	}
	title, body, _ := strings.Cut(buf.String(), "\n")
	_, err := fmt.Fprint(out, color.paint("1;36", title), "\n", body)
	return err
}

func printInventory(out io.Writer, color colors, inventory []inventoryRow, latest string, opts reportOptions) error {
	compact := opts.status && !opts.verbose
	header := "Service\tInstance\tArch\tTarget\tOn disk\tObserved\tStatus"
	if !compact {
		header = "Service\tInstance\tArch\tSelected\tOn disk\tObserved\tConfig\tLatest\tStatus"
	}
	var rows []string
	hasCollectors := false
	for _, r := range inventory {
		isCollector := r.service == "collector"
		hasCollectors = hasCollectors || isCollector
		if compact {
			r.selected = strings.TrimSuffix(r.selected, "-"+r.arch)
			r.status = strings.TrimSuffix(r.status, ", unpinned")
		}
		cells := []string{r.service, r.instance, r.arch, r.selected, r.disk, r.observed}
		if !compact {
			release := "-"
			if isCollector {
				release = latest
			}
			cells = append(cells, "unknown", release)
		}
		status := color.status(r.status, r.failed, r.observed == "mixed")
		rows = append(rows, strings.Join(append(cells, status), "\t"))
	}
	if err := printTable(out, color, header, rows); err != nil {
		return err
	}
	if compact {
		note := "Config revision: unknown"
		if hasCollectors {
			note = "Latest Watermon: " + latest + "    " + note
		}
		_, err := fmt.Fprintln(out, color.paint("2", note))
		return err
	}
	return nil
}

func minute(value string) string {
	t, err := time.Parse(time.DateTime, value)
	if err != nil {
		return unknown(value)
	}
	return t.Format("2006-01-02 15:04")
}

func (r jobReport) printTable(out io.Writer, color colors) error {
	if len(r.Jobs) == 0 {
		return nil
	}
	if _, err := fmt.Fprintln(out); err != nil {
		return err
	}
	var rows []string
	for _, j := range r.Jobs {
		state, err := j.state()
		version := unknown(strings.Join(j.Versions, ", "))
		if len(j.Versions) > 1 {
			version = "mixed"
		}
		rows = append(rows, strings.Join([]string{j.Name, version, minute(j.LastOK), minute(j.Next),
			color.status(state, err != nil, version == "mixed")}, "\t"))
	}
	return printTable(out, color, "Job\tObserved\tLast OK (UTC)\tNext (UTC)\tStatus", rows)
}
