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
		for _, p := range tx.Postings {
			cents, err := billingPostingCents(p.Type, p.Amounts)
			if err != nil {
				return nil, fmt.Errorf("line %d %s: %w", entry.Line, p.Account, err)
			}
			row := SourcePosting{Account: p.Account, Cents: cents, Date: tx.Date}
			if p.Date != nil {
				row.Date = *p.Date
			}
			if strings.HasPrefix(p.Account, "Expense:") {
				row.ServiceMonth = expenseServiceMonth(p.Tags, tx.Tags, expenses)
			}
			entry.Postings = append(entry.Postings, row)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}
