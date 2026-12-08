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
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(journal.String()), 0600))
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

func TestBillingOperatorMixedChecks(t *testing.T) {
	b := checkOperatorFixture(t)
	const journal = `2021-03-31 Electric company | March open fee
    ; service-month: 2021-03
    Expense:615.000:Utility  $175
    Liability:241.000:Treatment  $-175

2021-04-29 Electric company | Two service months, one payment
    Bank:131.200:Checking  $-400
    Expense:615.000:Utility  $225  ; service-month: 2021-04
    Liability:241.000:Treatment  $175  ; service-month: 2021-03

2021-04-30 Electric company | Emergency inspection Apr 2021
    Expense:615.000:Utility  $42  ; operator-extra: yes
    Equity:218.000:Owner  $-42

2021-05-31 Electric company | May 2021
    Expense:615.000:Utility  $81
    Liability:241.000:Treatment  $-81

2021-06-07 Electric company | May 2021
    Liability:241.000:Treatment  $81
    Bank:131.200:Checking  $-81
`
	read := func(j string) *billingReadiness {
		require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(j), 0600))
		txs, err := b.transactions(b.Config.Journal)
		require.NoError(t, err)
		r, err := b.localReadiness(billingSpan{"2021-04-01", "2021-05-31"}, txs)
		require.NoError(t, err)
		return r
	}
	r := read(journal)
	require.True(t, r.ready(), r.String())
	require.Contains(t, r.String(), "Yes | 2021-03 | Prior service")
	require.Contains(t, r.String(), "owner-paid")
	require.Contains(t, r.String(), "Open at cutoff: $81.00; after recorded follow-up: $0.00")
	r = read(strings.Replace(journal, "Liability:241.000:Treatment  $81\n    Bank", "Expense:615.000:Utility  $81\n    Bank", 1))
	require.False(t, r.ready())
	require.Contains(t, r.String(), "No | 2021-05 | Operator payment")
	require.Contains(t, r.String(), "expense posted after cutoff")
	r = read(strings.Replace(journal, "  ; service-month: 2021-03\n\n2021-04-30", "\n\n2021-04-30", 1))
	require.Contains(t, r.String(), "Month unclear")
	require.False(t, r.ready())
	// A later payment already debiting the payable is not another charge.
	first, rest, _ := strings.Cut(journal, "2021-05-31")
	_, later, _ := strings.Cut(rest, "2021-06-07")
	r = read(first + "2021-06-07" + later)
	require.Contains(t, r.missing, "2021-05", "offer to draft a supported missing accrual")
	require.False(t, r.ready())
}

func TestBillingOperatorLinkedCheckIsNotAnAccrual(t *testing.T) {
	b, st, _ := statementFixture(t)
	b.Config.BillingChecks = &BillingCheckSettings{Operator: &OperatorCheck{Payee: "Electric company", Expense: "Expense:615.000:Utility", Payable: "Liability:241.000:Treatment", FollowupDays: 30}}
	tx := fmt.Sprintf(`2021-03-31 Electric company | Service Mar 2021
    Expense:615.000:Utility  $12.34
    Liability:241.000:Treatment  $-12.34

2021-04-05 Electric company | Service Mar 2021
    ; bank-row: %s
    ; bank-description: %s
    Expense:615.000:Utility  $12.34
    Liability:241.000:Treatment  $-12.34
`, st.key(1), descriptionKey(st.Rows[1].Description))
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(tx), 0600))
	txs, err := b.transactions(b.Config.Journal)
	require.NoError(t, err)
	r, err := b.localReadiness(billingSpan{"2021-03-01", "2021-03-31"}, txs)
	require.NoError(t, err)
	require.Contains(t, r.String(), "Yes | 2021-03 | Operator coverage")
	require.Contains(t, r.String(), "No | 2021-03 | Operator payment")
	require.Contains(t, r.String(), "journal bank posting is $0.00")
	require.Contains(t, r.String(), "Open at cutoff: $12.34; after recorded follow-up: $12.34")
	settlement := r.Checks[len(r.Checks)-1]
	yes := readinessAnswer{Key: settlement.Key, Answer: checkYes}
	for _, id := range settlement.Refs {
		yes.Citations = append(yes.Citations, readinessCitation{id, r.Facts[id-1].Flow})
	}
	require.NoError(t, r.applyAnswers([]readinessQuestion{{settlement.Key, "Valid clearing?", settlement.Refs}}, readinessResponse{[]readinessAnswer{yes}}))
	require.Equal(t, checkNo, r.Checks[len(r.Checks)-1].Status, "a cited AI Yes cannot override the bank mismatch")
}

func TestBillingReadinessGatesPostingAndValidatesAI(t *testing.T) {
	b := checkOperatorFixture(t)
	d := BillingDates{Month: "2021-03"}
	opt := BillingOptions{MarginPercent: "0"}
	plan, err := b.previewBillingClose(d, opt)
	require.NoError(t, err)
	draft, _, err := plan.operatorAccrual("2021-03", "17.83", "Invoice reviewed")
	require.NoError(t, err)
	require.Empty(t, read(t, b.Config.ManualJournal))
	_, err = draft.Save()
	require.NoError(t, err)
	_, _, err = plan.operatorAccrual("2021-03", "17.83", "again")
	require.ErrorContains(t, err, "changed")
	plan, err = b.previewBillingClose(d, opt)
	require.NoError(t, err)
	_, _, err = plan.operatorAccrual("2021-03", "17.83", "again")
	require.ErrorContains(t, err, "missing")
	require.Contains(t, plan.journal, "POSTING BLOCKED")
	_, err = plan.apply(plan.token)
	require.ErrorContains(t, err, "every billing check")
	export := filepath.Join(t.TempDir(), "out.journal")
	_, err = b.BillingClosePeriod(d, BillingOptions{MarginPercent: "0", Output: export})
	require.ErrorContains(t, err, "export blocked")
	require.NoFileExists(t, export)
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
		}
		if err := json.Unmarshal([]byte(msg.Messages[1].Content), &in); err != nil {
			t.Error(err)
			return
		}
		if len(in.Postings) != 1 || in.Postings[0].Amount != "17.83" || in.Postings[0].Flow != "accrued" {
			t.Errorf("unexpected scoped evidence: %+v", in.Postings)
			return
		}
		resp := readinessResponse{}
		for _, q := range in.Questions {
			quote := in.Postings[0].Flow
			if invented.Load() {
				quote = "invented"
			}
			resp.Answers = append(resp.Answers, readinessAnswer{q.Key, checkYes, []readinessCitation{{1, quote}}})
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
	require.Contains(t, report, "AI Yes")
	plan, err = b.previewBillingClose(d, opt)
	require.NoError(t, err)
	require.True(t, plan.readiness.ready())
	_, err = plan.apply(plan.token)
	require.NoError(t, err)
	require.Equal(t, int32(2), calls.Load(), "preview and apply must not invoke the model")
	report, err = b.BillingReadiness(context.Background(), d, false)
	require.NoError(t, err, "historical checks after posting")
	require.Contains(t, report, "AI Yes")
	changed := strings.ReplaceAll(read(t, b.Config.ManualJournal), "17.83", "18.01")
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(changed), 0600))
	report, err = b.BillingReadiness(context.Background(), d, false)
	require.NoError(t, err)
	require.Contains(t, report, "awaiting AI judgment")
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
	require.Empty(t, read(t, b.Config.ManualJournal))
}
