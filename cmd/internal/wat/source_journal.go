package wat

import (
	"fmt"
	"strings"
)

// SourceTransaction keeps the original hledger text even for entries that
// the transaction editor cannot rewrite without losing annotations.
type SourceTransaction struct {
	Line                                         int
	Text, ID, Date, Description, Source, BankRow string
	Postings                                     []SourcePosting
}

type SourcePosting struct {
	Account, Date, ServiceMonth string
	Cents                       int64
}

// Only the historical importer reads service-month from older source files.
// A transaction-wide month is unambiguous only for a single expense.
func historicalServiceMonth(posting, transaction [][2]string, expenseCount int) string {
	months := tagValues(posting, "service-month")
	if expenseCount == 1 {
		header := tagValues(transaction, "service-month")
		if len(header) > 1 || len(header) == 1 && len(months) == 1 && header[0] != months[0] {
			return ""
		}
		if len(months) == 0 {
			months = header
		}
	}
	if len(months) != 1 {
		return ""
	}
	if _, err := parseBillingMonth(months[0]); err != nil {
		return ""
	}
	return months[0]
}

// DecodeSourceJournal pairs hledger print -O json with the bytes it parsed.
// Transaction IDs are optional in hand-written journals.
func DecodeSourceJournal(data []byte, output string) ([]SourceTransaction, error) {
	txs, err := decodeTransactions(output)
	if err != nil {
		return nil, err
	}
	entries := make([]SourceTransaction, 0, len(txs))
	offsets := sourceLineOffsets(data)
	for _, tx := range txs {
		start, end, err := entryOffsetsFromLines(tx, offsets, len(data))
		if err != nil {
			return nil, err
		}
		entry := SourceTransaction{
			Line: tx.Source[0].Line, Text: string(data[start:end]), Date: tx.Date,
			Description: tx.Description, Source: transactionTag(tx, "source"), BankRow: transactionTag(tx, "bank-row"),
		}
		if len(tx.receipts) > 0 {
			entry.Source = tx.receipts[0].path
			entry.BankRow = bankReceipt(tx.receipts).key()
		}
		for _, tag := range tx.Tags {
			if tag[0] == "id" {
				entry.ID, err = transactionID(tx)
				if err != nil {
					return nil, fmt.Errorf("line %d: %w", entry.Line, err)
				}
				break
			}
		}
		expenses := 0
		for _, p := range tx.Postings {
			if strings.HasPrefix(p.Account, "Expense:") {
				expenses++
			}
		}
		for i, p := range tx.Postings {
			cents, err := billingPostingCents(p.Type, p.Amounts)
			if err != nil {
				return nil, fmt.Errorf("line %d %s: %w", entry.Line, p.Account, err)
			}
			row := SourcePosting{Account: p.Account, Cents: cents, Date: postingDate(tx, i)}
			if strings.HasPrefix(p.Account, "Expense:") {
				row.ServiceMonth = historicalServiceMonth(p.Tags, tx.Tags, expenses)
			}
			entry.Postings = append(entry.Postings, row)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}
