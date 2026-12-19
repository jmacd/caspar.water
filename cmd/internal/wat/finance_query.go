package wat

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
)

type financeKey struct{ scope, from, through, metric string }

// The independent hledger worksheet defines exactly which cells may cross
// the boundary. Never pass through arbitrary query columns, even on success.
func (r *CostReport) controls() (map[financeKey]int64, error) {
	cells := make(map[financeKey]int64)
	for month, amounts := range r.Months {
		span, err := monthSpan(month)
		if err != nil {
			return nil, err
		}
		for code, n := range amounts {
			cells[financeKey{"month", max(span.first, r.From), min(span.last, r.Through), "cost_" + code}] = n
		}
	}
	for _, s := range r.Statements {
		for code, n := range s.Billable {
			cells[financeKey{"cycle", s.From, s.Through, "cost_" + code}] = n
		}
		b, p := s.Balance, s.Results
		for metric, n := range map[string]int64{
			"water_revenue": p.Water, "other_income": p.OtherIncome, "other_expense": p.OtherExpense,
			"non_utility": p.NonUtility, "depreciation": p.Depreciation,
			"plant": b.Plant, "other_plant": b.OtherPlant, "construction": b.Construction,
			"accumulated_depreciation": b.Accumulated, "cash": b.Cash, "receivables": b.Receivables,
			"other_assets": b.OtherAssets, "liabilities": b.Liabilities, "equity": b.Equity,
		} {
			cells[financeKey{"cycle", s.From, s.Through, metric}] = n
		}
	}
	return cells, nil
}

func checkedFinanceCSV(raw []byte, expected map[financeKey]int64) ([]byte, error) {
	rows, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
	if err != nil {
		return nil, err
	}
	if len(rows) != len(expected)+1 || !slices.Equal(rows[0], []string{"scope", "starts", "ends", "metric", "cents"}) {
		return nil, fmt.Errorf("unexpected finance query shape: %d rows; expected %d plus header", len(rows), len(expected))
	}
	for _, row := range rows[1:] {
		key := financeKey{row[0], row[1], row[2], row[3]}
		want, ok := expected[key]
		if !ok {
			return nil, fmt.Errorf("unapproved or duplicate finance cell")
		}
		if row[4] != strconv.FormatInt(want, 10) {
			return nil, fmt.Errorf("Watertown and hledger disagree at %s for %s", key.through, key.metric)
		}
		delete(expected, key)
	}
	var buf bytes.Buffer
	if err := csv.NewWriter(&buf).WriteAll(rows); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// QueryFinances stages only included transaction journals. In particular,
// the master include file, backups, and recognition sources are not inputs.
func (b *Books) QueryFinances(pond, query string, allowed []string) (out []byte, err error) {
	files, err := b.snapshot()
	if err != nil {
		return nil, err
	}
	snapshot := Draft{books: b, files: files, inputs: b.inputStates()}
	report, err := b.FinancialReport(allowed)
	if err != nil {
		return nil, err
	}
	cells, err := report.controls()
	if err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp("", "wat-private-")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(root)) }()
	if err := os.Mkdir(filepath.Join(root, "entries"), 0700); err != nil {
		return nil, err
	}
	paths := slices.Concat(b.Config.HistoricalJournals, b.Config.writableJournals())
	for i, path := range paths {
		file, ok := files[path]
		if !ok {
			return nil, fmt.Errorf("configured transaction journal missing from snapshot")
		}
		if err := os.WriteFile(filepath.Join(root, "entries", fmt.Sprintf("%d.journal", i)), file.data, 0600); err != nil {
			return nil, err
		}
	}
	classes := [][]string{{"path", "metric"}}
	for _, name := range b.Config.BillableExpenses {
		a, ok := parsePostingAccount(name)
		if !ok {
			return nil, fmt.Errorf("invalid billable account")
		}
		a, err := b.chart.resolve(a)
		if err != nil {
			return nil, err
		}
		classes = append(classes, []string{name, "cost_" + a.FormalNumber})
	}
	periods := [][]string{{"scope", "starts", "ends", "metric"}}
	for key := range cells {
		periods = append(periods, []string{key.scope, key.from, key.through, key.metric})
	}
	for name, rows := range map[string][][]string{"classes.csv": classes, "periods.csv": periods} {
		var buf bytes.Buffer
		if err := csv.NewWriter(&buf).WriteAll(rows); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(root, name), buf.Bytes(), 0600); err != nil {
			return nil, err
		}
	}
	config, err := os.ReadFile(query)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(root, "private.yaml"), config, 0600); err != nil {
		return nil, err
	}
	cmd := exec.Command(pond, "cat", "-d", root, "--hostmount", "/totals=host+sql-derived-table:///private.yaml",
		"host+file:///totals", "--sql", "SELECT * FROM source ORDER BY scope, starts, metric", "--format=csv")
	cmd.Dir, cmd.Stderr = root, os.Stderr
	cmd.Env = []string{}
	raw, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("private Watertown finance query: %w", err)
	}
	if err := snapshot.unchanged(); err != nil {
		return nil, err
	}
	return checkedFinanceCSV(raw, cells)
}
