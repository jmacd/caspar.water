package wat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
)

const checkOperatorConfig = `
billable_expenses: [Expense:615.000:Utility]
billing: {bill_from: "2021-01", revenue_account: Income:460.100:Service}
billing_checks:
  operator:
    payee: Electric company
    expense: Expense:615.000:Utility
    payable: Liability:241.000:Treatment
    owner_paid: Equity:218.000:Owner
    coverage_condition: Is there one documented service expense for this month?
    settlement_condition: Was service paid directly or accrued and any subsequent payment correctly applied?
    followup_days: 35
`

func checkOperatorFixture(t *testing.T) *Books {
	t.Helper()
	b := accountFixture(t)
	path := b.Config.configPath
	cfgText := strings.Replace(read(t, path), "  - Expense:615.000:Utility\n", "  - Liability:241.000:Treatment\n", 1) + checkOperatorConfig
	require.NoError(t, os.WriteFile(path, []byte(cfgText), 0600))
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	b, err = Open(cfg)
	require.NoError(t, err)
	return b
}

func TestBillingChecksRecognitionAndCadence(t *testing.T) {
	b, _ := recognitionFixture(t)
	b.Config.RecognitionRules = []RecognitionRuleConfig{{Kind: "plant_tax", Asset: testTaxAsset, Expense: testTaxExpense, Liability: testTaxLiability, BillingCheck: "monthly_expense"}, {Kind: "insurance", Asset: testInsuranceAsset, Expense: "Expense:684.000:Insurance:General", BillingCheck: "monthly_expense"}}
	b.Config.BillingChecks = &BillingCheckSettings{RegularFrom: "2022-04-01"}
	var journal strings.Builder
	for m := 4; m <= 9; m++ {
		fmt.Fprintf(&journal, "2022-%02d-28 Journal | Tax\n    %s  $10\n    %s  $-10\n\n", m, testTaxExpense, testTaxAsset)
		if m != 5 {
			fmt.Fprintf(&journal, "2022-%02d-28 Journal | Insurance\n    Expense:684.000:Insurance:General  $5\n    %s  $-5\n\n", m, testInsuranceAsset)
		}
	}
	journal.WriteString("2022-09-30 Journal | Duplicate insurance\n    Expense:684.000:Insurance:General  $5\n    " + testInsuranceAsset + "  $-5\n")
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(journal.String()), 0600))
	txs, err := b.transactions(b.Config.Journal)
	require.NoError(t, err)
	r, err := b.localReadiness(billingSpan{"2022-04-01", "2022-09-30"}, txs)
	require.NoError(t, err)
	require.Contains(t, r.String(), "Yes | Six-month cycle")
	require.Equal(t, 6, strings.Count(r.String(), "| "+testTaxExpense+":"))
	require.Contains(t, r.String(), "No | 2022-05 | Expense:684.000")
	require.Contains(t, r.String(), "Needs review | 2022-09 | Expense:684.000")
	r, err = b.localReadiness(billingSpan{"2021-01-15", "2022-03-31"}, nil)
	require.NoError(t, err)
	require.Len(t, r.Checks, 31, "opening period plus fifteen named months per rule")
	r, err = b.localReadiness(billingSpan{"2022-05-01", "2022-10-31"}, nil)
	require.NoError(t, err)
	require.Contains(t, r.String(), "No | Six-month cycle")
}

func TestBillingChecksExplainMonthEndOutsideCutoff(t *testing.T) {
	b := checkOperatorFixture(t)
	b.Config.RecognitionRules = []RecognitionRuleConfig{
		{Asset: testInsuranceAsset, Expense: "Expense:684.000:Insurance:General", BillingCheck: "monthly_expense"},
		{Asset: testTaxAsset, Expense: testTaxExpense, Liability: testTaxLiability, BillingCheck: "monthly_expense"},
	}
	const journal = `2022-03-30 Journal | Insurance effective tomorrow
    Expense:684.000:Insurance:General  $149.90  ; date: 2022-03-31
    ` + testInsuranceAsset + `  $-149.90  ; date: 2022-03-31

2022-03-31 Journal | Tax
    ` + testTaxExpense + `  $209.18
    ` + testTaxAsset + `  $-209.18

2022-03-31 Journal | Accrual
    Expense:615.000:Utility  $200.00  ; service-month: 2022-03
    Liability:241.000:Treatment  $-200.00

2022-04-15 Electric company
    Liability:241.000:Treatment  $200.00
    Bank:131.200:Checking  $-200.00
`
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(journal), 0600))
	txs, err := b.transactions(b.Config.fixtureManual())
	require.NoError(t, err)
	short := billingSpan{"2022-03-01", "2022-03-30"}
	r, err := b.localReadiness(short, txs)
	require.NoError(t, err)
	require.False(t, r.ready())
	require.NotContains(t, r.missing, "2022-03", "the already-booked accrual must never be drafted again")
	report := r.String()
	require.Equal(t, 4, strings.Count(report, "\nNo |"))
	require.Contains(t, report, "preview through 2022-03-31")
	require.Contains(t, report, "$149.90 on 2022-03-31")
	require.Contains(t, report, "$209.18 on 2022-03-31")
	require.Contains(t, report, "Tagged for 2022-03 but outside cutoff")
	require.Contains(t, report, "$200.00 expense posted after cutoff")
	require.Contains(t, r.summary(), "Tagged for 2022-03 but outside cutoff")
	require.NotContains(t, r.summary(), "No tagged charge")
	w, err := billingTotals(short, txs)
	require.NoError(t, err)
	require.Empty(t, w.expenseRows, "the diagnostic does not extend the bill")

	r, err = b.localReadiness(billingSpan{short.first, "2022-03-31"}, txs)
	require.NoError(t, err)
	require.True(t, r.ready(), r.String())
	require.Empty(t, r.cutoffHint())
	require.Contains(t, r.summary(), "READY  |  2022-03-01 through 2022-03-31  |  4/4 checks passed")
	r, err = b.localReadiness(billingSpan{"2022-02-01", "2022-02-25"}, nil)
	require.NoError(t, err)
	require.Empty(t, r.cutoffHint(), "do not suggest another date without actual evidence")
}

func TestBillingCheckSummarySeparatesUntaggedExpensesFromCoverageGaps(t *testing.T) {
	b := checkOperatorFixture(t)
	const journal = `2023-01-31 Electric company
    Expense:615.000:Utility  $160  ; service-month: 2023-01
    Bank:131.200:Checking  $-160

2023-03-30 Electric company | February service
    Expense:615.000:Utility  $200
    Equity:218.000:Owner  $75
    Bank:131.200:Checking  $-275

2023-04-20 Electric company
    Expense:615.000:Utility  $200
    Bank:131.200:Checking  $-200
`
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(journal), 0600))
	d := BillingDates{From: "2023-01-01", Through: "2023-03-31"}
	report, err := b.BillingCheckSummary(context.Background(), d)
	require.NoError(t, err)
	plain := strings.Join(strings.Fields(report), " ")
	require.Contains(t, plain, "BLOCKED")
	require.Contains(t, plain, "Covered: 2023-01")
	require.Contains(t, plain, "No tagged charge: 2023-02, 2023-03", "a memo is not a month tag")
	require.Contains(t, plain, "2023-03-30 $200.00 $275.00 By cutoff books/2021/manual.journal:5")
	require.Contains(t, plain, "2023-04-20 $200.00 $200.00 After cutoff books/2021/manual.journal:10")
	require.Contains(t, report, "service-month: YYYY-MM")
	require.NotContains(t, report, "February service")
	require.NotContains(t, report, "Yes |")
	details, err := b.BillingReadiness(context.Background(), d, false)
	require.NoError(t, err)
	require.Contains(t, details, "February service")
	require.Contains(t, details, "Yes | 2023-01 | Operator coverage")
	require.Equal(t, journal, read(t, b.Config.fixtureManual()))
}

func TestBillingOperatorMixedChecks(t *testing.T) {
	b := checkOperatorFixture(t)
	const journal = `2021-03-31 Electric company
    Expense:615.000:Utility  $175
    Liability:241.000:Treatment  $-175

2021-04-29 Electric company
    Bank:131.200:Checking  $-400
    Expense:615.000:Utility  $225  ; service-month: 2021-04
    Liability:241.000:Treatment  $175

2021-04-30 Electric company
    Expense:615.000:Utility  $42  ; operator-extra: yes, service-month: 2021-04
    Equity:218.000:Owner  $-42

2021-05-31 Electric company
    ; service-month: 2021-05
    Expense:615.000:Utility  $81
    Liability:241.000:Treatment  $-81

2021-06-07 Electric company
    Liability:241.000:Treatment  $81
    Bank:131.200:Checking  $-81
`
	read := func(j string) *billingReadiness {
		require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(j), 0600))
		txs, err := b.transactions(b.Config.Journal)
		require.NoError(t, err)
		r, err := b.localReadiness(billingSpan{"2021-04-01", "2021-05-31"}, txs)
		require.NoError(t, err)
		return r
	}
	r := read(journal)
	require.True(t, r.ready(), r.String())
	require.Contains(t, r.String(), "Yes | Operator payments and payable")
	require.Contains(t, r.String(), "owner-paid")
	require.Contains(t, r.String(), "owed at opening: $175.00; at cutoff: $81.00; after recorded follow-up: $0.00")
	r = read(strings.Replace(journal, "Liability:241.000:Treatment  $81\n    Bank", "Expense:615.000:Utility  $81  ; service-month: 2021-05\n    Bank", 1))
	require.False(t, r.ready())
	require.Contains(t, r.String(), "No | Operator payments and payable")
	require.Contains(t, r.String(), "expense posted after cutoff")
	r = read(strings.Replace(journal, "; service-month: 2021-04\n", "; April 2021\n", 1))
	require.Contains(t, r.String(), "Expected one explicit service-month")
	require.Empty(t, r.missing, "do not draft duplicate charges while an expense is untagged")
	require.False(t, r.ready())
	// Untagged clearings use the opening payable and must not overdraw it,
	// even if a subsequent accrual brings the final balance back into credit.
	r = read(strings.NewReplacer("$-400", "$-401", "Treatment  $175\n", "Treatment  $176\n").Replace(journal))
	require.Contains(t, r.String(), "Payable debits exceed available credits by $1.00 on 2021-04-29")
	require.False(t, r.ready())
	// A later payment already debiting the payable is not another charge.
	first, rest, _ := strings.Cut(journal, "2021-05-31")
	_, later, _ := strings.Cut(rest, "2021-06-07")
	r = read(first + "2021-06-07" + later)
	require.Contains(t, r.missing, "2021-05", "offer to draft a supported missing accrual")
	require.False(t, r.ready())

	const combined = `2021-05-31 Electric company
    Expense:615.000:Utility  $175  ; service-month: 2021-04
    Expense:615.000:Utility  $225  ; service-month: 2021-05
    Bank:131.200:Checking  $-400
`
	r = read(combined)
	require.True(t, r.ready(), r.String())
	r = read(strings.NewReplacer(
		"Electric company\n", "Electric company | April and May 2021\n    ; service-month: 2021-04\n",
		"$175  ; service-month: 2021-04", "$175",
	).Replace(combined))
	require.False(t, r.ready(), "a header tag cannot attribute one of two expense lines")
	require.Contains(t, r.String(), "Expected one explicit service-month")
	r = read(strings.Replace(combined, "service-month: 2021-04", "service-month: 2021-04, service-month: 2021-05", 1))
	require.False(t, r.ready(), "two months on a single expense do not allocate its amount")
}

func TestBillingOperatorLinkedCheckIsNotAnAccrual(t *testing.T) {
	b, st, _ := statementFixture(t)
	b.Config.BillingChecks = &BillingCheckSettings{Operator: &OperatorCheck{Payee: "Electric company", Expense: "Expense:615.000:Utility", Payable: "Liability:241.000:Treatment", FollowupDays: 30}}
	tx := fmt.Sprintf(`2021-03-31 Electric company | Service Mar 2021
    Expense:615.000:Utility  $12.34  ; service-month: 2021-03
    Liability:241.000:Treatment  $-12.34

2021-04-05 Electric company | Service Mar 2021
    ; bank-row: %s
    ; bank-description: %s
    Expense:615.000:Utility  $12.34  ; service-month: 2021-03
    Liability:241.000:Treatment  $-12.34
`, st.key(1), descriptionKey(st.Rows[1].Description))
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(tx), 0600))
	txs, err := b.transactions(b.Config.Journal)
	require.NoError(t, err)
	r, err := b.localReadiness(billingSpan{"2021-03-01", "2021-03-31"}, txs)
	require.NoError(t, err)
	require.Contains(t, r.String(), "Yes | 2021-03 | Operator coverage")
	require.Contains(t, r.String(), "No | Operator payments and payable")
	require.Contains(t, r.String(), "journal bank posting is $0.00")
	require.Contains(t, r.String(), "at cutoff: $12.34; after recorded follow-up: $24.68", "show the actual posted payable, including the erroneous second credit")
	settlement := r.Checks[len(r.Checks)-1]
	yes := readinessAnswer{Key: settlement.Key, Answer: checkYes}
	for _, id := range settlement.Refs {
		yes.Citations = append(yes.Citations, readinessCitation{id, r.Facts[id-1].Flow})
	}
	require.NoError(t, r.applyAnswers([]readinessQuestion{{settlement.Key, "Valid clearing?", settlement.Refs}}, readinessResponse{[]readinessAnswer{yes}}))
	require.Equal(t, checkNo, r.Checks[len(r.Checks)-1].Status, "a cited AI Yes cannot override the bank mismatch")
}

func TestBillingReadinessGatesPostingLocallyAndValidatesOptionalAdvice(t *testing.T) {
	b := checkOperatorFixture(t)
	d := BillingDates{Month: "2021-03"}
	opt := BillingOptions{MarginPercent: "0"}
	plan, err := b.previewBillingClose(d, opt)
	require.NoError(t, err)
	require.Contains(t, plan.journal, "POSTING BLOCKED")
	for line := range strings.SplitSeq(plan.journal, "\n") {
		require.True(t, strings.TrimSpace(line) == "" || strings.HasPrefix(line, ";"), "blocked output must never be postable: %q", line)
	}
	require.NotContains(t, plan.journal, "Operator evidence (follow-up")
	_, err = plan.apply(plan.token)
	require.ErrorContains(t, err, "every billing check")
	_, err = b.BillingClosePeriod(d, BillingOptions{MarginPercent: "0", Apply: true})
	require.ErrorContains(t, err, "posting blocked")
	require.NoFileExists(t, plan.snapshot.target)
	export := filepath.Join(t.TempDir(), "out.journal")
	_, err = b.BillingClosePeriod(d, BillingOptions{MarginPercent: "0", Output: export})
	require.ErrorContains(t, err, "export blocked")
	require.NoFileExists(t, export)
	draft, _, err := plan.operatorAccrual("2021-03", "17.83", "Invoice reviewed")
	require.NoError(t, err)
	require.Empty(t, read(t, b.Config.fixtureManual()))
	_, err = draft.Save()
	require.NoError(t, err)
	_, _, err = plan.operatorAccrual("2021-03", "17.83", "again")
	require.ErrorContains(t, err, "changed")
	plan, err = b.previewBillingClose(d, opt)
	require.NoError(t, err)
	_, _, err = plan.operatorAccrual("2021-03", "17.83", "again")
	require.ErrorContains(t, err, "missing")
	require.True(t, plan.readiness.ready(), "supported accrual suffices without a configured model")
	token := plan.token
	_, err = b.BillingClosePeriod(d, BillingOptions{MarginPercent: "0", Output: export})
	require.NoError(t, err)
	require.FileExists(t, export)
	var calls atomic.Int32
	var invented atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		var msg struct{ Messages []chatMessage }
		if err := json.NewDecoder(req.Body).Decode(&msg); err != nil {
			t.Error(err)
			return
		}
		var in struct {
			Questions []readinessQuestion
			Postings  []operatorFact
			Payable   operatorBalance
		}
		if err := json.Unmarshal([]byte(msg.Messages[1].Content), &in); err != nil {
			t.Error(err)
			return
		}
		if len(in.Postings) != 1 || in.Postings[0].Amount != "17.83" || in.Postings[0].Flow != "accrued" {
			t.Errorf("unexpected scoped evidence: %+v", in.Postings)
			return
		}
		if in.Payable.AtCutoff != "$17.83" || strings.Contains(msg.Messages[1].Content, "Treatment operator accrual") {
			t.Error("AI should receive tagged months and the payable balance, not transaction memos")
			return
		}
		resp := readinessResponse{}
		for _, q := range in.Questions {
			quote := in.Postings[0].Flow
			if invented.Load() {
				quote = "invented"
			}
			resp.Answers = append(resp.Answers, readinessAnswer{q.Key, checkNo, []readinessCitation{{1, quote}}})
		}
		raw, err := json.Marshal(resp)
		if err != nil {
			t.Error(err)
			return
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"message": chatMessage{Content: string(raw)}}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	b.Config.Statement.APIBase, b.Config.Statement.Model = server.URL, "ollama/test-review"
	invented.Store(true)
	_, err = b.BillingReadiness(context.Background(), d, true)
	require.ErrorContains(t, err, "AI quote")
	require.NoDirExists(t, filepath.Join(b.Config.root, "review", "billing-checks"))
	invented.Store(false)
	report, err := b.BillingReadiness(context.Background(), d, true)
	require.NoError(t, err)
	require.Contains(t, report, "Yes | 2021-03 | Operator coverage")
	require.Contains(t, report, "AI advice: No")
	_, err = b.BillingReadiness(context.Background(), d, true)
	require.NoError(t, err)
	require.Equal(t, int32(2), calls.Load(), "explicit advice with identical evidence can reuse its cache")
	caches, err := filepath.Glob(filepath.Join(b.Config.root, "review", "billing-checks", "*.json"))
	require.NoError(t, err)
	require.Len(t, caches, 1)
	require.NoError(t, os.WriteFile(caches[0], []byte("{broken"), 0600))
	plan, err = b.previewBillingClose(d, opt)
	require.NoError(t, err)
	require.True(t, plan.readiness.ready())
	require.Equal(t, token, plan.token, "neither a model verdict nor a corrupt advice cache can affect a financial preview")
	_, err = plan.apply(token)
	require.NoError(t, err)
	require.Equal(t, int32(2), calls.Load(), "preview and apply must not invoke the model")
	report, err = b.BillingReadiness(context.Background(), d, false)
	require.NoError(t, err, "historical checks after posting")
	require.NotContains(t, report, "AI")
	changed := strings.ReplaceAll(read(t, b.Config.fixtureManual()), "17.83", "18.01")
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(changed), 0600))
	report, err = b.BillingReadiness(context.Background(), d, false)
	require.NoError(t, err)
	require.Contains(t, report, "$18.01")
	require.NotContains(t, report, "AI")
}

func TestBillingPreviewLocatesUntaggedFollowupExpense(t *testing.T) {
	b := checkOperatorFixture(t)
	const journal = `2021-03-31 Electric company
    Expense:615.000:Utility  $160  ; service-month: 2021-03
    Bank:131.200:Checking  $-160

2021-04-20 Electric company
    Bank:131.200:Checking  $-400
    Expense:615.000:Utility  $200  ; service-month: 2021-04
    Expense:615.000:Utility  $200
`
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(journal), 0600))
	p, err := b.previewBillingClose(BillingDates{Month: "2021-03"}, BillingOptions{MarginPercent: "0"})
	require.NoError(t, err)
	require.False(t, p.readiness.ready())
	require.Equal(t, int64(16000), p.cost, "follow-up evidence stays outside the bill")
	const finding = "2021-04-20  $200.00  After cutoff (not in bill)  Electric company"
	const source = "books/2021/manual.journal:5  |  posting 3"
	require.Contains(t, p.journal, "; Operator service month: "+finding)
	require.Contains(t, p.journal, ";   Entry starts at "+source)
	require.Contains(t, p.journal, ";   Expected one service-month: YYYY-MM on Expense:615.000:Utility")
	_, key := registryTestTerminal(t, b, func(ui *terminal) { ui.closePeriodPreview(p, ui.menu, ui.menu) })
	require.Contains(t, key(tcell.KeyRune, '4').text, finding)
	require.Contains(t, key(tcell.KeyEnter, 0).text, source)
	require.Equal(t, journal, read(t, b.Config.fixtureManual()))
}

func TestBillingChecksPageBlocksPost(t *testing.T) {
	b := checkOperatorFixture(t)
	p, err := b.previewBillingClose(BillingDates{Month: "2021-03"}, BillingOptions{MarginPercent: "0"})
	require.NoError(t, err)
	f, key := registryTestTerminal(t, b, func(ui *terminal) { ui.closePeriodPreview(p, ui.menu, ui.menu) })
	require.Contains(t, f.text, "Proposed allocations")
	f = key(tcell.KeyRune, 'p')
	require.Contains(t, f.text, "Ready to bill?")
	require.NotContains(t, f.text, "Post reviewed charges")
	f = key(tcell.KeyRune, 'd')
	require.Contains(t, f.text, "Amount supported by invoice")
	require.Empty(t, read(t, b.Config.fixtureManual()))
}

func TestBillingOperatorAccrualWithSupplies(t *testing.T) {
	b := checkOperatorFixture(t)
	const journal = `account Expense:615.001:Chlorine
2021-05-01 Journal | Treatment accrual
    Expense:615.001:Chlorine  $40
    Expense:615.000:Utility  $160  ; service-month: 2021-04
    Liability:241.000:Treatment  $-200
`
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(journal), 0600))
	txs, err := b.transactions(b.Config.Journal)
	require.NoError(t, err)
	r, err := b.localReadiness(billingSpan{"2021-04-01", "2021-05-01"}, txs)
	require.NoError(t, err)
	require.Len(t, r.Facts, 1, "supplies are not another service charge")
	require.Equal(t, "2021-04", r.Facts[0].Month)
	require.Equal(t, "160.00", r.Facts[0].Amount)
	require.Equal(t, "accrued", r.Facts[0].Flow)
	require.Contains(t, r.Facts[0].Funding, "$40.00 Expense:615.001:Chlorine")
	require.Equal(t, "$200.00", r.payable.AtCutoff)
	require.Contains(t, r.String(), "Yes | 2021-04 | Operator coverage: 1 regular service expense")
	require.Contains(t, r.String(), "Yes | Operator payments and payable")
}

func TestBillingReadinessInspectBlockedSplit(t *testing.T) {
	b := checkOperatorFixture(t)
	const journal = `2021-04-01 Electric company
    Expense:615.000:Utility  $175  ; service-month: 2021-03
    Equity:218.000:Owner    $-175

2021-05-01 Electric company | Accrual
    Equity:218.000:Owner  $40
    Expense:615.000:Utility  $160  ; service-month: 2021-04
    Liability:241.000:Treatment  $-200
`
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(journal), 0600))
	txs, err := b.transactions(b.Config.Journal)
	require.NoError(t, err)
	span := billingSpan{"2021-03-01", "2021-05-31"}
	r, err := b.localReadiness(span, txs)
	require.NoError(t, err)
	t.Setenv("NO_COLOR", "")
	var app *tview.Application
	frame, key := registryTestTerminal(t, b, func(ui *terminal) {
		app = ui.app
		ui.closePeriodPreviewAt(&billingClosePlan{span: span, readiness: r}, ui.menu, ui.menu, "4")
	})
	require.Contains(t, frame.text, "passed hidden")
	require.Contains(t, frame.text, "By cutoff: one operator charge in 2/3 months")
	require.NotContains(t, frame.text, "2021-03 | Operator coverage")
	table := app.GetFocus().(*tview.Table)
	require.Equal(t, checkNo, table.GetCell(1, 0).Text)
	require.Equal(t, checkNo, table.GetCell(2, 0).Text)
	require.Equal(t, checkReview, table.GetCell(3, 0).Text)
	no, _, _ := table.GetCell(2, 0).Style.Decompose()
	review, _, _ := table.GetCell(3, 0).Style.Decompose()
	require.NotEqual(t, no, review)
	key(tcell.KeyDown, 0) // Select the period settlement, not the missing May expense.
	frame = key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "Local check: No")
	require.NotContains(t, frame.text, "AI review:")
	require.Contains(t, frame.text, "Service month: 2021-04")
	require.Contains(t, frame.text, "$40.00  Equity:218.000:Owner")
	require.Contains(t, frame.text, "$160.00  Expense:615.000:Utility")
	require.Contains(t, frame.text, "$200.00  Liability:241.000:Treatment")
	require.Less(t, strings.Index(frame.text, "O2  2021-05-01"), strings.Index(frame.text, "O1  2021-04-01"))
	key(tcell.KeyEscape, 0)
	frame = key(tcell.KeyRune, 'v')
	require.Contains(t, frame.text, "all checks")
	require.Equal(t, checkYes, table.GetCell(4, 0).Text)
	yes, _, _ := table.GetCell(4, 0).Style.Decompose()
	require.NotEqual(t, no, yes)
	require.NotEqual(t, review, yes)
	frame = key(tcell.KeyRune, 'p')
	require.NotContains(t, frame.text, "Post reviewed charges", "viewing evidence cannot bypass the posting gate")
	require.Equal(t, journal, read(t, b.Config.fixtureManual()))
}
