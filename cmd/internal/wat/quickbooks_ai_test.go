package wat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func testQuickBooksGroup(id string, records ...quickBooksRecord) quickBooksTransactionGroup {
	return quickBooksTransactionGroup{
		ID: id, Date: records[0].Date, MatchBasis: "single",
		SourceAmountsMayOverlap: quickBooksSourceAmountsMayOverlap(records),
		Records:                 records,
	}
}

func TestQuickBooksOllamaCompletion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		require.Equal(t, "/api/chat", request.URL.Path)
		var payload struct {
			Model  string `json:"model"`
			Format string `json:"format"`
		}
		require.NoError(t, json.NewDecoder(request.Body).Decode(&payload))
		require.Equal(t, "test-model", payload.Model)
		require.Equal(t, "json", payload.Format)
		content := `{"candidates":[{"group_id":"group-1","date":"2021-01-02","payee":"Vendor",` +
			`"description":"","reference":"","confidence":"high","postings":[` +
			`{"account":"Expense:615.000:Electricity","amount":"10.00"},` +
			`{"account":"Bank:131.200:SBMC:0000","amount":"-10.00"}]}],` +
			`"unresolved":[],"warnings":[]}`
		require.NoError(t, json.NewEncoder(writer).Encode(map[string]any{
			"message": map[string]string{"role": "assistant", "content": content},
		}))
	}))
	defer server.Close()

	books := &Books{Config: Config{Statement: StatementConfig{
		APIBase: server.URL, Model: "ollama/test-model",
	}}}
	response, err := books.quickBooksCompletion(context.Background(), quickBooksAIInput{
		Year: 2021, Month: "2021-01",
		ConfiguredAccounts: []string{
			"Expense:615.000:Electricity", "Bank:131.200:SBMC:0000",
		},
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "source:2", Date: "2021-01-02",
				Fields: map[string]string{"Amount": "10.00"},
			},
		)},
	})
	require.NoError(t, err)
	require.Len(t, response.Candidates, 1)
	text, err := renderQuickBooksCandidates(response, quickBooksAIInput{
		Year: 2021, Month: "2021-01",
		ConfiguredAccounts: []string{
			"Expense:615.000:Electricity", "Bank:131.200:SBMC:0000",
		},
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "source:2", Date: "2021-01-02",
				Fields: map[string]string{"Amount": "10.00"},
			},
		)},
	})
	require.NoError(t, err)
	require.Contains(t, text, "2021-01-02 Vendor")
	require.Contains(t, text, "Expense:615.000:Electricity  $10.00")
	require.NotContains(t, text, "source:")
}

func TestQuickBooksCandidatesRejectUnbalancedModelOutput(t *testing.T) {
	_, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{{
			GroupID: "group-1",
			Date:    "2021-01-02", Payee: "Vendor", Confidence: "low",
			Postings: []quickBooksAIPosting{
				{Account: "Expense:615.000:Electricity", Amount: "10.00"},
				{Account: "Bank:131.200:SBMC:0000", Amount: "-9.00"},
			},
		}},
		Warnings: []string{},
	}, quickBooksAIInput{
		Year: 2021, Month: "2021-01",
		ConfiguredAccounts: []string{
			"Expense:615.000:Electricity", "Bank:131.200:SBMC:0000",
		},
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "source:2", Date: "2021-01-02",
				Fields: map[string]string{"Amount": "10.00"},
			},
		)},
	})
	require.ErrorContains(t, err, "postings do not balance")
}

func TestQuickBooksCandidatesRejectUnknownAccount(t *testing.T) {
	_, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{{
			GroupID: "group-1",
			Date:    "2021-01-02", Payee: "Vendor", Confidence: "low",
			Postings: []quickBooksAIPosting{
				{Account: "Expense:999.000:Invented", Amount: "10.00"},
				{Account: "Bank:131.200:SBMC:0000", Amount: "-10.00"},
			},
		}},
		Warnings: []string{},
	}, quickBooksAIInput{
		Year: 2021, Month: "2021-01",
		ConfiguredAccounts: []string{
			"Expense:615.000:Electricity", "Bank:131.200:SBMC:0000",
		},
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "source:2", Date: "2021-01-02",
				Fields: map[string]string{"Amount": "10.00"},
			},
		)},
	})
	require.ErrorContains(t, err, "unconfigured account")
}

func TestQuickBooksCandidatesRequireHumanApprovedMapping(t *testing.T) {
	_, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{{
			GroupID: "group-1",
			Date:    "2021-01-02", Payee: "Vendor", Confidence: "high",
			Postings: []quickBooksAIPosting{
				{Account: "Expense:664.000:Maintenance", Amount: "10.00"},
				{Account: "Equity:Owner", Amount: "-10.00"},
			},
		}},
		Unresolved: []quickBooksAIUnresolved{},
		Warnings:   []string{},
	}, quickBooksAIInput{
		Year: 2021, Month: "2021-01",
		ConfiguredAccounts: []string{
			"Expense:615.000:Utility", "Expense:664.000:Maintenance", "Equity:Owner",
		},
		AccountMappings: []quickBooksAccountMapping{{
			Label: "Utilities", Account: "Expense:615.000:Utility",
		}},
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "report:2", Date: "2021-01-02", Section: "Utilities",
				Fields: map[string]string{"Amount": "10.00"},
			},
		)},
	})
	require.ErrorContains(t, err, `omits human-approved mapped account "Expense:615.000:Utility"`)
}

func TestQuickBooksCandidatesRejectCanonicalDuplicate(t *testing.T) {
	candidate := quickBooksAICandidate{
		GroupID: "group-1",
		Date:    "2021-01-02", Payee: "Vendor", Confidence: "medium",
		Postings: []quickBooksAIPosting{
			{Account: "Expense:615.000:Electricity", Amount: "10.0"},
			{Account: "Bank:131.200:SBMC:0000", Amount: "-10.00"},
		},
	}
	reversed := candidate
	reversed.GroupID = "group-2"
	reversed.Postings = []quickBooksAIPosting{
		{Account: "Bank:131.200:SBMC:0000", Amount: "-10.0"},
		{Account: "Expense:615.000:Electricity", Amount: "10.00"},
	}
	_, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{candidate, reversed},
		Unresolved: []quickBooksAIUnresolved{},
		Warnings:   []string{},
	}, quickBooksAIInput{
		Year: 2021, Month: "2021-01",
		ConfiguredAccounts: []string{
			"Expense:615.000:Electricity", "Bank:131.200:SBMC:0000",
		},
		Groups: []quickBooksTransactionGroup{
			testQuickBooksGroup(
				"group-1",
				quickBooksRecord{
					ID: "source:2", Date: "2021-01-02",
					Fields: map[string]string{"Amount": "10.00"},
				},
			),
			testQuickBooksGroup(
				"group-2",
				quickBooksRecord{
					ID: "source:3", Date: "2021-01-02",
					Fields: map[string]string{"Amount": "10.00"},
				},
			),
		},
	})
	require.ErrorContains(t, err, "duplicates another generated transaction")
}

func TestQuickBooksCandidatesRejectAmountAbsentFromSource(t *testing.T) {
	_, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{{
			GroupID: "group-1",
			Date:    "2021-01-02", Payee: "Vendor", Confidence: "medium",
			Postings: []quickBooksAIPosting{
				{Account: "Expense:615.000:Electricity", Amount: "11.00"},
				{Account: "Bank:131.200:SBMC:0000", Amount: "-11.00"},
			},
		}},
		Warnings: []string{},
	}, quickBooksAIInput{
		Year: 2021, Month: "2021-01",
		ConfiguredAccounts: []string{
			"Expense:615.000:Electricity", "Bank:131.200:SBMC:0000",
		},
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "register:2", Date: "2021-01-02",
				Fields: map[string]string{"Payment": "$10.00"},
			},
		)},
	})
	require.ErrorContains(
		t,
		err,
		`total 11.00 is not present in cited transaction group "group-1"; `+
			`source amounts: 10.00`,
	)
}

func TestQuickBooksCandidatesRejectOmittedSplitAmount(t *testing.T) {
	_, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{{
			GroupID: "group-1",
			Date:    "2021-01-02", Payee: "Vendor", Confidence: "medium",
			Postings: []quickBooksAIPosting{
				{Account: "Expense:615.000:Electricity", Amount: "10.00"},
				{Account: "Equity:Owner", Amount: "-10.00"},
			},
		}},
		Warnings: []string{},
	}, quickBooksAIInput{
		Year:               2021,
		Month:              "2021-01",
		ConfiguredAccounts: []string{"Expense:615.000:Electricity", "Equity:Owner"},
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "expense:2", Date: "2021-01-02",
				Fields: map[string]string{"Amount": "10.00"},
			},
			quickBooksRecord{
				ID: "income:2", Date: "2021-01-02",
				Fields: map[string]string{"Amount": "-4.00"},
			},
		)},
	})
	require.ErrorContains(
		t,
		err,
		`omits QuickBooks transaction amount 4.00 from cited group "group-1"`,
	)
}

func TestQuickBooksCandidatesAcceptCompleteSplitAmounts(t *testing.T) {
	text, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{{
			GroupID: "group-1",
			Date:    "2021-01-02", Payee: "Vendor", Confidence: "medium",
			Postings: []quickBooksAIPosting{
				{Account: "Expense:One", Amount: "60.00"},
				{Account: "Expense:Two", Amount: "40.00"},
				{Account: "Equity:Owner", Amount: "-100.00"},
			},
		}},
		Warnings: []string{},
	}, quickBooksAIInput{
		Year: 2021, Month: "2021-01",
		ConfiguredAccounts: []string{"Expense:One", "Expense:Two", "Equity:Owner"},
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "expense-one:2", Date: "2021-01-02",
				Fields: map[string]string{"Amount": "60.00"},
			},
			quickBooksRecord{
				ID: "expense-two:2", Date: "2021-01-02",
				Fields: map[string]string{"Amount": "40.00"},
			},
		)},
	})
	require.NoError(t, err)
	require.Contains(t, text, "Expense:One  $60.00")
	require.Contains(t, text, "Expense:Two  $40.00")
	require.Contains(t, text, "Equity:Owner  $-100.00")
}

func TestQuickBooksUnresolvedRendersEditableTemplate(t *testing.T) {
	text, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{},
		Unresolved: []quickBooksAIUnresolved{{
			GroupID:     "group-1",
			Date:        "2021-01-02",
			Payee:       "Professional firm",
			Description: "Business service",
			KnownPostings: []quickBooksAIKnownPosting{{
				QuickBooksAccount: "Professional services",
				Amount:            "10.00",
			}},
			MissingFact: "The personal cash-side record is unavailable.",
			Question:    "Was this due to the owner or contributed capital?",
		}},
		Warnings: []string{},
	}, quickBooksAIInput{
		Year: 2021, Month: "2021-01",
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "report:2", Date: "2021-01-02",
				Fields: map[string]string{"Amount": "10.00"},
			},
		)},
	})
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	require.Equal(t, []string{
		"; Sources: report:2 | QuickBooks: Professional services | " +
			"Missing: The personal cash-side record is unavailable. | " +
			"Question: Was this due to the owner or contributed capital?",
		";",
		"2021-01-02 ! Professional firm | Business service",
		"    [TODO:Account-1]  $10.00",
		"    [TODO:Counterposting]  $-10.00",
	}, lines)
	requireHledgerParses(t, text)
}

func TestQuickBooksUnresolvedMayEntryRendersUnsignedSourceEvidence(t *testing.T) {
	text, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{},
		Unresolved: []quickBooksAIUnresolved{{
			GroupID: "group-1", Date: "2021-05-09",
			Description: "Paint over graffiti, fire extinguisher, roof on pump house",
			KnownPostings: []quickBooksAIKnownPosting{
				{QuickBooksAccount: "Labor invested", Amount: "-299.00"},
				{QuickBooksAccount: "Maintenance", Amount: "499.00"},
			},
			MissingFact: "Posting directions and the materials component are unavailable.",
			Question:    "What are the complete postings for this transaction?",
		}},
		Warnings: []string{},
	}, quickBooksAIInput{
		Year: 2021, Month: "2021-05",
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "income:4", Source: "income.xlsx", Date: "2021-05-09",
				Fields: map[string]string{"Amount": "299.00"},
			},
			quickBooksRecord{
				ID: "expense:5", Source: "expenses.xlsx", Date: "2021-05-09",
				Fields: map[string]string{"Amount": "499.00"},
			},
		)},
	})
	require.NoError(t, err)
	require.Contains(t, text, "; UNCERTAIN: cross-report source amounts may overlap")
	require.Contains(t, text, "; Sources: income:4, expense:5 | QuickBooks: Labor invested, Maintenance")
	require.Contains(t, text, "    (TODO:Source-Magnitude:Account-1)  $299.00")
	require.Contains(t, text, "    (TODO:Source-Magnitude:Account-2)  $499.00")
	require.NotContains(t, text, "798.00")
	require.NotContains(t, text, "TODO:Counterposting")
	requireHledgerParses(t, text)
}

func TestQuickBooksCandidatesRejectOverlappingCrossReportAmounts(t *testing.T) {
	_, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{{
			GroupID: "group-1",
			Date:    "2021-05-09", Payee: "Owner", Confidence: "low",
			Postings: []quickBooksAIPosting{
				{Account: "Equity:Labor", Amount: "299.00"},
				{Account: "Expense:Maintenance", Amount: "499.00"},
				{Account: "Equity:Owner", Amount: "-798.00"},
			},
		}},
		Warnings: []string{},
	}, quickBooksAIInput{
		Year: 2021, Month: "2021-05",
		ConfiguredAccounts: []string{
			"Equity:Labor", "Expense:Maintenance", "Equity:Owner",
		},
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "income:4", Source: "income.xlsx", Date: "2021-05-09",
				Fields: map[string]string{"Amount": "299.00"},
			},
			quickBooksRecord{
				ID: "expense:5", Source: "expenses.xlsx", Date: "2021-05-09",
				Fields: map[string]string{"Amount": "499.00"},
			},
		)},
	})
	require.ErrorContains(
		t,
		err,
		`cross-report source amounts may overlap; it must remain unresolved`,
	)
}

func TestQuickBooksUnresolvedWrongGroupAmountReportsAllowedAmounts(t *testing.T) {
	_, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Unresolved: []quickBooksAIUnresolved{{
			GroupID: "group-1",
			Date:    "2021-01-15",
			KnownPostings: []quickBooksAIKnownPosting{{
				QuickBooksAccount: "Land",
				Amount:            "150000.00",
			}},
			MissingFact: "The remaining transaction lines are unavailable.",
			Question:    "Which transaction group contains this split line?",
		}},
		Warnings: []string{},
	}, quickBooksAIInput{
		Year: 2021, Month: "2021-01",
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "assets:2", Date: "2021-01-15",
				Fields: map[string]string{"Amount": "25000.00"},
			},
			quickBooksRecord{
				ID: "assets:3", Date: "2021-01-15",
				Fields: map[string]string{"Amount": "400000.00"},
			},
		)},
	})
	require.ErrorContains(
		t,
		err,
		`unresolved item 1 amount 150000.00 is not present in cited transaction `+
			`group "group-1"; source amounts: 25000.00, 400000.00`,
	)
}

func requireHledgerParses(t *testing.T, text string) {
	t.Helper()
	hledger, err := exec.LookPath("hledger")
	if err != nil {
		t.Skip("hledger is required to validate unresolved journal syntax")
	}
	path := filepath.Join(t.TempDir(), "unresolved.journal")
	require.NoError(t, os.WriteFile(path, []byte(text), 0600))
	output, err := exec.Command(hledger, "-f", path, "print").CombinedOutput()
	require.NoError(t, err, string(output))
}

func TestQuickBooksCandidatesRequireDispositionForEveryGroup(t *testing.T) {
	_, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{},
		Unresolved: []quickBooksAIUnresolved{},
		Warnings:   []string{},
	}, quickBooksAIInput{
		Year: 2021, Month: "2021-01",
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "report:2", Date: "2021-01-02",
				Fields: map[string]string{"Amount": "10.00"},
			},
		)},
	})
	require.ErrorContains(
		t,
		err,
		`transaction group "group-1" has no candidate or unresolved disposition`,
	)
}

func TestQuickBooksCandidatesRejectUnknownGroup(t *testing.T) {
	_, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{},
		Unresolved: []quickBooksAIUnresolved{{
			GroupID: "unknown", Date: "2021-01-02",
			KnownPostings: []quickBooksAIKnownPosting{{
				QuickBooksAccount: "Electricity", Amount: "10.00",
			}},
			MissingFact: "Missing cash side", Question: "Which account paid?",
		}},
		Warnings: []string{},
	}, quickBooksAIInput{
		Year: 2021, Month: "2021-01",
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "report:2", Date: "2021-01-02",
				Fields: map[string]string{"Amount": "10.00"},
			},
		)},
	})
	require.ErrorContains(t, err, `cites unknown transaction group "unknown"`)
}

func TestQuickBooksCandidatesRejectMissingGroupID(t *testing.T) {
	_, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{{
			Date: "2021-01-02", Payee: "Vendor", Confidence: "high",
			Postings: []quickBooksAIPosting{
				{Account: "Expense:Electricity", Amount: "10.00"},
				{Account: "Equity:Owner", Amount: "-10.00"},
			},
		}},
		Unresolved: []quickBooksAIUnresolved{},
		Warnings:   []string{},
	}, quickBooksAIInput{
		Year:               2021,
		Month:              "2021-01",
		ConfiguredAccounts: []string{"Expense:Electricity", "Equity:Owner"},
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "report:2", Date: "2021-01-02",
				Fields: map[string]string{"Amount": "10.00"},
			},
		)},
	})
	require.ErrorContains(t, err, "cites no transaction group")
}

func TestQuickBooksCandidatesRejectGroupDateMismatch(t *testing.T) {
	_, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{},
		Unresolved: []quickBooksAIUnresolved{},
		Warnings:   []string{},
	}, quickBooksAIInput{
		Year: 2021, Month: "2021-01",
		Groups: []quickBooksTransactionGroup{{
			ID:   "group-1",
			Date: "2021-01-02",
			Records: []quickBooksRecord{{
				ID: "report:2", Date: "2021-01-03",
				Fields: map[string]string{"Amount": "10.00"},
			}},
		}},
	})
	require.ErrorContains(t, err, "disagrees with source")
}

func TestQuickBooksCandidatesRejectSourceReusedAcrossGroups(t *testing.T) {
	record := quickBooksRecord{
		ID: "report:2", Date: "2021-01-02",
		Fields: map[string]string{"Amount": "10.00"},
	}
	_, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{},
		Unresolved: []quickBooksAIUnresolved{},
		Warnings:   []string{},
	}, quickBooksAIInput{
		Year: 2021, Month: "2021-01",
		Groups: []quickBooksTransactionGroup{
			testQuickBooksGroup("group-1", record),
			testQuickBooksGroup("group-2", record),
		},
	})
	require.ErrorContains(t, err, `reuses source id "report:2" across groups`)
}

func TestQuickBooksCandidatesRejectAmbiguousGroup(t *testing.T) {
	group := testQuickBooksGroup(
		"group-1",
		quickBooksRecord{
			ID: "report:2", Date: "2021-01-02",
			Fields: map[string]string{"Amount": "10.00"},
		},
	)
	group.Ambiguous = true
	_, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{{
			GroupID: "group-1",
			Date:    "2021-01-02", Payee: "Vendor", Confidence: "high",
			Postings: []quickBooksAIPosting{
				{Account: "Expense:615.000:Electricity", Amount: "10.00"},
				{Account: "Equity:Owner", Amount: "-10.00"},
			},
		}},
		Unresolved: []quickBooksAIUnresolved{},
		Warnings:   []string{},
	}, quickBooksAIInput{
		Year:               2021,
		Month:              "2021-01",
		ConfiguredAccounts: []string{"Expense:615.000:Electricity", "Equity:Owner"},
		Groups:             []quickBooksTransactionGroup{group},
	})
	require.ErrorContains(t, err, "ambiguous transaction group")
}

func TestQuickBooksCandidatesRejectReusedGroup(t *testing.T) {
	_, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{{
			GroupID: "group-1",
			Date:    "2021-01-02", Payee: "Vendor", Confidence: "high",
			Postings: []quickBooksAIPosting{
				{Account: "Expense:615.000:Electricity", Amount: "10.00"},
				{Account: "Bank:131.200:SBMC:0000", Amount: "-10.00"},
			},
		}},
		Unresolved: []quickBooksAIUnresolved{{
			GroupID: "group-1", Date: "2021-01-02",
			KnownPostings: []quickBooksAIKnownPosting{{
				QuickBooksAccount: "Electricity", Amount: "10.00",
			}},
			MissingFact: "Missing cash side", Question: "Which account paid?",
		}},
		Warnings: []string{},
	}, quickBooksAIInput{
		Year: 2021, Month: "2021-01",
		ConfiguredAccounts: []string{
			"Expense:615.000:Electricity", "Bank:131.200:SBMC:0000",
		},
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "report:2", Date: "2021-01-02",
				Fields: map[string]string{"Amount": "10.00"},
			},
		)},
	})
	require.ErrorContains(t, err, `reuses transaction group "group-1"`)
}

func TestQuickBooksCandidatesRejectBankWithoutCashEvidence(t *testing.T) {
	_, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{{
			GroupID: "group-1",
			Date:    "2021-01-02", Payee: "Vendor", Confidence: "high",
			Postings: []quickBooksAIPosting{
				{Account: "Expense:615.000:Electricity", Amount: "10.00"},
				{Account: "Bank:131.200:SBMC:0000", Amount: "-10.00"},
			},
		}},
		Unresolved: []quickBooksAIUnresolved{},
		Warnings:   []string{},
	}, quickBooksAIInput{
		Year: 2021, Month: "2021-01",
		ConfiguredAccounts: []string{
			"Expense:615.000:Electricity", "Bank:131.200:SBMC:0000",
		},
		BankAccounts: []string{"Bank:131.200:SBMC:0000"},
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "report:2", Date: "2021-01-02",
				Fields: map[string]string{"Amount": "10.00"},
			},
		)},
	})
	require.ErrorContains(
		t,
		err,
		`posts to bank account "Bank:131.200:SBMC:0000" without a cited cash-source row`,
	)
}

func TestQuickBooksUnresolvedRejectsBankWithoutCashEvidence(t *testing.T) {
	_, err := renderQuickBooksCandidates(quickBooksAIResponse{
		Candidates: []quickBooksAICandidate{},
		Unresolved: []quickBooksAIUnresolved{{
			GroupID: "group-1", Date: "2021-01-02",
			KnownPostings: []quickBooksAIKnownPosting{{
				Account: "Bank:131.200:SBMC:0000", Amount: "-10.00",
			}},
			MissingFact: "Missing expense account", Question: "Which expense account?",
		}},
		Warnings: []string{},
	}, quickBooksAIInput{
		Year: 2021, Month: "2021-01",
		ConfiguredAccounts: []string{
			"Expense:615.000:Electricity", "Bank:131.200:SBMC:0000",
		},
		BankAccounts: []string{"Bank:131.200:SBMC:0000"},
		Groups: []quickBooksTransactionGroup{testQuickBooksGroup(
			"group-1",
			quickBooksRecord{
				ID: "report:2", Date: "2021-01-02",
				Fields: map[string]string{"Amount": "10.00"},
			},
		)},
	})
	require.ErrorContains(
		t,
		err,
		`presents bank account "Bank:131.200:SBMC:0000" without a cited cash-source row`,
	)
}

func TestParseQuickBooksCents(t *testing.T) {
	for value, expected := range map[string]int64{
		"$1,234.56": 123456,
		"(123.45)":  -12345,
		"123.45-":   -12345,
		"10.0":      1000,
	} {
		actual, err := parseQuickBooksCents(value)
		require.NoError(t, err, value)
		require.Equal(t, expected, actual, value)
	}
}

func TestQuickBooksSourceAmountsIncludesDecreaseAndIncrease(t *testing.T) {
	amounts, err := quickBooksSourceAmounts([]quickBooksRecord{
		{ID: "assets:2", Fields: map[string]string{"Decrease": "25000.00"}},
		{ID: "assets:3", Fields: map[string]string{"Increase": "150000.00"}},
	})
	require.NoError(t, err)
	require.Equal(t, map[int64]bool{
		2500000:  true,
		15000000: true,
	}, amounts)
}

func TestGenerateQuickBooksJournalEndToEnd(t *testing.T) {
	prior := testEntry()
	prior.Date = "2022-01-02"
	priorText := prior.journalText("later-example")
	books, root := fixture(t, priorText)
	require.NoError(t, books.saveQuickBooksMappings([]quickBooksAccountMapping{{
		Label: "Power", Account: "Expense:615.000:Utility",
	}}))

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct {
			Messages []chatMessage `json:"messages"`
		}
		require.NoError(t, json.NewDecoder(request.Body).Decode(&payload))
		require.Len(t, payload.Messages, 2)
		require.Contains(t, payload.Messages[1].Content, `"date":"2021-03-02"`)
		require.Contains(t, payload.Messages[1].Content, `"date":"2022-01-02"`)
		var modelInput quickBooksAIInput
		require.NoError(t, json.Unmarshal([]byte(payload.Messages[1].Content), &modelInput))
		require.Len(t, modelInput.Groups, 1)
		require.Equal(t, []quickBooksAccountMapping{{
			Label: "Power", Account: "Expense:615.000:Utility",
		}}, modelInput.AccountMappings)
		content := fmt.Sprintf(`{"candidates":[{"group_id":%q,`,
			modelInput.Groups[0].ID) +
			`"date":"2021-03-02","payee":"Electric company",` +
			`"description":"Power bill","reference":"44","confidence":"high","postings":[` +
			`{"account":"Expense:615.000:Utility","amount":"25.00"},` +
			`{"account":"Bank:131.200:Checking","amount":"-25.00"}]}],` +
			`"unresolved":[],"warnings":[]}`
		require.NoError(t, json.NewEncoder(writer).Encode(map[string]any{
			"message": map[string]string{"role": "assistant", "content": content},
		}))
	}))
	defer server.Close()
	books.Config.Statement = StatementConfig{APIBase: server.URL, Model: "ollama/test"}

	input := filepath.Join(root, "register.csv")
	require.NoError(t, os.WriteFile(input, []byte(
		"Date,Type,Num,Payee,Account,Payment,Deposit,Balance\n"+
			"3/2/2021,Check,44,Electric company,Power,25.00,,100.00\n",
	), 0600))
	var progress strings.Builder
	journal, err := books.GenerateQuickBooksJournal(
		context.Background(), []string{input}, 2021, &progress,
	)
	require.NoError(t, err)
	require.Contains(t, journal, "2021-03-02 Electric company | Power bill")
	require.Contains(t, journal, "Expense:615.000:Utility  $25.00")
	require.NotContains(t, journal, "register.csv")
	require.Contains(t, progress.String(), "Generated 1 balanced QuickBooks candidates")
	require.Equal(t, priorText, read(t, books.Config.fixtureManual()),
		"candidate generation must not change the books")
}

func TestGenerateQuickBooksJournalCorrectsOmittedDisposition(t *testing.T) {
	books, root := fixture(t, "")
	require.NoError(t, books.saveQuickBooksMappings([]quickBooksAccountMapping{{
		Label: "Power", Account: "Expense:615.000:Utility",
	}}))

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(
		writer http.ResponseWriter,
		request *http.Request,
	) {
		requests++
		var payload struct {
			Messages []chatMessage `json:"messages"`
		}
		require.NoError(t, json.NewDecoder(request.Body).Decode(&payload))
		var modelInput quickBooksAIInput
		require.NoError(t, json.Unmarshal([]byte(payload.Messages[1].Content), &modelInput))
		require.Len(t, modelInput.Groups, 1)
		if requests == 1 {
			require.Len(t, payload.Messages, 2)
			require.NoError(t, json.NewEncoder(writer).Encode(map[string]any{
				"message": map[string]string{
					"role":    "assistant",
					"content": `{"candidates":[],"unresolved":[],"warnings":[]}`,
				},
			}))
			return
		}
		require.Equal(t, 2, requests)
		require.Len(t, payload.Messages, 4)
		require.Equal(t, "assistant", payload.Messages[2].Role)
		require.Contains(t, payload.Messages[3].Content, modelInput.Groups[0].ID)
		content := fmt.Sprintf(`{"candidates":[{"group_id":%q,`,
			modelInput.Groups[0].ID) +
			`"date":"2021-09-02","payee":"Electric company",` +
			`"description":"Power bill","reference":"44","confidence":"high","postings":[` +
			`{"account":"Expense:615.000:Utility","amount":"25.00"},` +
			`{"account":"Bank:131.200:Checking","amount":"-25.00"}]}],` +
			`"unresolved":[],"warnings":[]}`
		require.NoError(t, json.NewEncoder(writer).Encode(map[string]any{
			"message": map[string]string{"role": "assistant", "content": content},
		}))
	}))
	defer server.Close()
	books.Config.Statement = StatementConfig{APIBase: server.URL, Model: "ollama/test"}

	input := filepath.Join(root, "register.csv")
	require.NoError(t, os.WriteFile(input, []byte(
		"Date,Type,Num,Payee,Account,Payment,Deposit,Balance\n"+
			"9/2/2021,Check,44,Electric company,Power,25.00,,100.00\n",
	), 0600))
	var progress strings.Builder
	journal, err := books.GenerateQuickBooksJournal(
		context.Background(), []string{input}, 2021, &progress,
	)
	require.NoError(t, err)
	require.Equal(t, 2, requests)
	require.Contains(t, journal, "2021-09-02 Electric company | Power bill")
	require.Contains(t, progress.String(), "requesting one correction")
	require.Contains(t, progress.String(), "Generated 1 balanced QuickBooks candidates")
}

func TestGenerateQuickBooksJournalRejectsInvalidCorrection(t *testing.T) {
	books, root := fixture(t, "")
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(
		writer http.ResponseWriter,
		request *http.Request,
	) {
		requests++
		var payload struct {
			Messages []chatMessage `json:"messages"`
		}
		require.NoError(t, json.NewDecoder(request.Body).Decode(&payload))
		if requests == 1 {
			require.Len(t, payload.Messages, 2)
		} else {
			require.Equal(t, 2, requests)
			require.Len(t, payload.Messages, 4)
		}
		require.NoError(t, json.NewEncoder(writer).Encode(map[string]any{
			"message": map[string]string{
				"role":    "assistant",
				"content": `{"candidates":[],"unresolved":[],"warnings":[]}`,
			},
		}))
	}))
	defer server.Close()
	books.Config.Statement = StatementConfig{APIBase: server.URL, Model: "ollama/test"}

	input := filepath.Join(root, "register.csv")
	require.NoError(t, os.WriteFile(input, []byte(
		"Date,Type,Num,Payee,Account,Payment,Deposit,Balance\n"+
			"9/2/2021,Check,44,Electric company,Power,25.00,,100.00\n",
	), 0600))
	var progress strings.Builder
	_, err := books.GenerateQuickBooksJournal(
		context.Background(), []string{input}, 2021, &progress,
	)
	require.ErrorContains(t, err, "validate corrected QuickBooks month 2021-09")
	require.ErrorContains(t, err, "has no candidate or unresolved disposition")
	require.Equal(t, 2, requests)
	require.Contains(t, progress.String(), "requesting one correction")
}
