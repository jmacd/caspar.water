package wat

import (
	"fmt"
	"strconv"
	"strings"
)

// Generated entries have a deterministic identity. Expand their compact
// annotations at the hledger boundary, never by rewriting the journal.
func (tx *journalTransaction) expandAnnotations() error {
	var kind, value string
	var keep [][2]string
	for _, tag := range tx.Tags {
		switch tag[0] {
		case recognitionLock:
			return fmt.Errorf("place amortization below the prepaid posting")
		case "amortizes", "assessment", "cutoff":
			if kind != "" {
				return fmt.Errorf("multiple generated entry annotations")
			}
			kind, value = tag[0], tag[1]
		default:
			keep = append(keep, tag)
		}
	}
	if kind != "cutoff" && len(tagValues(keep, "cost")) != 0 {
		return fmt.Errorf("cost belongs on a billing cutoff")
	}
	for _, p := range tx.Postings {
		for _, tag := range p.Tags {
			switch tag[0] {
			case "amortizes", "assessment", "cutoff", "cost":
				return fmt.Errorf("%s belongs above the first posting, on the transaction", tag[0])
			}
		}
	}
	if kind == "" {
		return nil
	}
	for _, tag := range keep {
		if tag[0] == "id" || strings.HasPrefix(tag[0], "billing-") || strings.HasPrefix(tag[0], "recognition-") ||
			tag[0] == "service-from" || tag[0] == "service-through" || tag[0] == "final-assessment" {
			return fmt.Errorf("unexpected %s alongside %s", tag[0], kind)
		}
	}
	fields := strings.Fields(value)
	if len(fields) < 2 {
		return fmt.Errorf("incomplete %s: %s", kind, value)
	}
	tx.Tags = keep
	add := func(name, v string) { tx.Tags = append(tx.Tags, [2]string{name, v}) }
	switch kind {
	case "amortizes":
		if len(fields) != 3 {
			return fmt.Errorf("expected amortizes: ID SCHEDULE MONTH/COUNT or clear")
		}
		schedule, err := strconv.Atoi(fields[1])
		if err != nil || schedule < 1 || fields[1] != strconv.Itoa(schedule) {
			return fmt.Errorf("invalid amortization schedule %q", value)
		}
		var number int
		if fields[2] != "clear" {
			var count int
			if _, err := fmt.Sscanf(fields[2], "%d/%d", &number, &count); err != nil ||
				number < 1 || number > count || (count != 6 && count != 12) || fields[2] != fmt.Sprintf("%d/%d", number, count) {
				return fmt.Errorf("invalid amortization installment %q", value)
			}
		}
		add("id", fmt.Sprintf("%s-%02d", spreadKey(fields[0], schedule), number))
		add("amortizes", value)
		add("recognition-source", fields[0])
		add("recognition-schedule", fields[1])
		tx.installment = fields[2]
	case "assessment":
		service, period := fields[0], fields[1]
		first, last, ok := strings.Cut(period, "..")
		if !ok || !(billingSpan{first, last}).valid() || tx.Date != last {
			return fmt.Errorf("invalid assessment interval %q", period)
		}
		add("service-through", last)
		if len(fields) == 3 && fields[2] == "final" {
			add("id", "final-assessment-"+service)
			add("final-assessment", service)
			add("service-from", first)
			break
		}
		if len(fields) == 3 {
			start, ok := strings.CutPrefix(fields[2], "from=")
			if !ok || !validServiceDate(start) || start < first || start > last {
				return fmt.Errorf("invalid assessment service start %q", fields[2])
			}
			add("service-from", start)
		} else if len(fields) != 2 {
			return fmt.Errorf("expected assessment: SERVICE FIRST..LAST [from=DATE|final]")
		}
		add("id", "billing-"+period+"-"+service)
		add("billing-period", period)
	case "cutoff":
		if len(fields) != 2 {
			return fmt.Errorf("expected cutoff: FIRST..LAST COUNT")
		}
		count, err := strconv.Atoi(fields[1])
		if err != nil || count < 0 || fields[1] != strconv.Itoa(count) {
			return fmt.Errorf("invalid cutoff assessment count %q", fields[1])
		}
		add("id", "billing-close-"+fields[0])
		add("billing-close", fields[0])
		add("billing-count", fields[1])
		tx.cutoff = true
		for i, row := range tagValues(keep, "cost") {
			add(fmt.Sprintf("billing-expense-%04d", i+1), row)
		}
	}
	return nil
}

func hasCompactRecords(txs []journalTransaction) bool {
	for _, tx := range txs {
		if tx.cutoff || tx.installment != "" || transactionTag(tx, "billing-period") != "" {
			return true
		}
		for _, posting := range tx.Postings {
			if len(tagValues(posting.Tags, recognitionLock)) != 0 {
				return true
			}
		}
	}
	return false
}
