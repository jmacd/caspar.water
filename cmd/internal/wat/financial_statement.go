package wat

import "fmt"

type financialStatement struct {
	From     string           `json:"from"`
	Through  string           `json:"through"`
	Billable map[string]int64 `json:"billable_cents"`
	Results  periodResults    `json:"profit_loss_cents"`
	Balance  balanceSheet     `json:"balance_cents"`
}

type periodResults struct {
	Water        int64 `json:"water_revenue"`
	OtherIncome  int64 `json:"other_income"`
	Depreciation int64 `json:"depreciation"`
	NonUtility   int64 `json:"non_utility"`
	OtherExpense int64 `json:"other_expense"`
}

type balanceSheet struct {
	Plant        int64 `json:"plant"`
	Construction int64 `json:"construction"`
	OtherPlant   int64 `json:"other_plant"`
	Accumulated  int64 `json:"accumulated_depreciation"`
	Cash         int64 `json:"cash"`
	Receivables  int64 `json:"receivables"`
	OtherAssets  int64 `json:"other_assets"`
	Liabilities  int64 `json:"liabilities"`
	Equity       int64 `json:"equity"`
}

func (b *balanceSheet) asset(family string) *int64 {
	switch family {
	case "101", "301", "303", "304", "307", "311", "317", "320", "330", "331", "333", "334", "335", "339", "340", "341":
		return &b.Plant
	case "105":
		return &b.Construction
	case "103", "104", "114":
		return &b.OtherPlant
	case "108":
		return &b.Accumulated
	case "131", "132":
		return &b.Cash
	case "141", "142", "143":
		return &b.Receivables
	default:
		return &b.OtherAssets
	}
}

func (s billingSpan) statement(txs []journalTransaction, codes map[string]string) (financialStatement, error) {
	f := financialStatement{From: s.first, Through: s.last, Billable: make(map[string]int64)}
	for _, code := range codes {
		f.Billable[code] = 0
	}
	b, r := &f.Balance, &f.Results
	var trial int64
	for _, tx := range txs {
		for _, p := range tx.Postings {
			date := tx.Date
			if p.Date != nil {
				date = *p.Date
			}
			if date > s.last {
				continue
			}
			account, ok := parsePostingAccount(p.Account)
			if !ok {
				return f, fmt.Errorf("%s: unclassified financial statement account", date)
			}
			n, err := billingPostingCents(p.Type, p.Amounts)
			if err != nil {
				return f, fmt.Errorf("%s: financial statement: %w", date, err)
			}
			trial, err = addBillingCents(trial, n)
			if err != nil {
				return f, err
			}
			// Equity includes all earnings through the cutoff, not just
			// this cycle. Keep ledger signs until the credit totals are final.
			family := account.Number[:3]
			var balance *int64
			switch account.Category {
			case "Asset", "Bank":
				balance = b.asset(family)
			case "Liability":
				balance = &b.Liabilities
			case "Equity", "Income", "Expense":
				balance = &b.Equity
			default:
				return f, fmt.Errorf("%s: unsupported account category", date)
			}
			*balance, err = addBillingCents(*balance, n)
			if err != nil {
				return f, err
			}
			if date < s.first {
				continue
			}
			switch account.Category {
			case "Income":
				if family == "460" || family == "470" {
					r.Water, err = addBillingCents(r.Water, n)
				} else {
					r.OtherIncome, err = addBillingCents(r.OtherIncome, n)
				}
			case "Expense":
				switch code := codes[p.Account]; {
				case code != "":
					f.Billable[code], err = addBillingCents(f.Billable[code], n)
				case family == "403":
					r.Depreciation, err = addBillingCents(r.Depreciation, n)
				case family == "426":
					r.NonUtility, err = addBillingCents(r.NonUtility, n)
				default:
					r.OtherExpense, err = addBillingCents(r.OtherExpense, n)
				}
			}
			if err != nil {
				return f, err
			}
		}
	}
	if trial != 0 {
		return f, fmt.Errorf("postings do not balance at %s; review effective dates", s.last)
	}
	b.Liabilities, b.Equity = -b.Liabilities, -b.Equity
	r.Water, r.OtherIncome = -r.Water, -r.OtherIncome
	return f, nil
}
