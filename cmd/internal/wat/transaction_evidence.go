package wat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"

	"gopkg.in/yaml.v3"
)

// Only the parsed journal facts are evidence, never the file or line number.
type transactionSnapshot struct {
	Date        string            `json:"date" yaml:"date"`
	Description string            `json:"description" yaml:"description"`
	Code        string            `json:"code,omitempty" yaml:"code,omitempty"`
	Status      string            `json:"status" yaml:"status"`
	Date2       *string           `json:"date2,omitempty" yaml:"date2,omitempty"`
	Comment     snapshotComment   `json:"comment,omitempty" yaml:"comment,omitempty"`
	Tags        [][2]string       `json:"tags,omitempty" yaml:"tags,omitempty"`
	Postings    []snapshotPosting `json:"postings" yaml:"postings"`
}

type snapshotPosting struct {
	Account   string           `json:"account" yaml:"account"`
	Amounts   []snapshotAmount `json:"amounts" yaml:"amounts"`
	Type      string           `json:"type" yaml:"type"`
	Status    string           `json:"status" yaml:"status"`
	Date      *string          `json:"date,omitempty" yaml:"date,omitempty"`
	Date2     *string          `json:"date2,omitempty" yaml:"date2,omitempty"`
	Comment   snapshotComment  `json:"comment,omitempty" yaml:"comment,omitempty"`
	Tags      [][2]string      `json:"tags,omitempty" yaml:"tags,omitempty"`
	Assertion string           `json:"assertion,omitempty" yaml:"assertion,omitempty"`
	Original  string           `json:"original,omitempty" yaml:"original,omitempty"`
}

type snapshotAmount struct {
	Commodity string `json:"commodity" yaml:"commodity"`
	Quantity  string `json:"quantity" yaml:"quantity"`
	Cost      string `json:"cost,omitempty" yaml:"cost,omitempty"`
	CostBasis string `json:"cost_basis,omitempty" yaml:"cost_basis,omitempty"`
}

type snapshotComment string

func (c snapshotComment) MarshalYAML() (any, error) {
	// hledger comments can start with a blank line. Preserve it on YAML round trips.
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: string(c)}, nil
}

// hledger owns the schemas of these optional annotations. Keep their exact
// JSON values in text, not YAML's default byte-array representation.
func annotationText(raw json.RawMessage) (string, error) {
	if !presentJSON(raw) {
		return "", nil
	}
	var out bytes.Buffer
	if err := json.Compact(&out, raw); err != nil {
		return "", err
	}
	return out.String(), nil
}

func captureTransaction(tx journalTransaction) (*transactionSnapshot, error) {
	s := &transactionSnapshot{Date: tx.Date, Description: tx.Description, Code: tx.Code, Status: tx.Status, Date2: tx.Date2, Comment: snapshotComment(tx.Comment), Tags: append([][2]string(nil), tx.Tags...), Postings: []snapshotPosting{}}
	for _, p := range tx.Postings {
		v := snapshotPosting{Account: p.Account, Type: p.Type, Status: p.Status, Date: p.Date, Date2: p.Date2, Comment: snapshotComment(p.Comment), Tags: append([][2]string(nil), p.Tags...), Amounts: []snapshotAmount{}}
		var err error
		if v.Assertion, err = annotationText(p.Assertion); err != nil {
			return nil, err
		}
		if v.Original, err = annotationText(p.Original); err != nil {
			return nil, err
		}
		for _, a := range p.Amounts {
			n, ok := new(big.Int).SetString(a.Quantity.Mantissa.String(), 10)
			k := a.Quantity.Places
			if !ok || k < 0 || k > 1000 {
				return nil, fmt.Errorf("%s %s: invalid amount in transaction evidence", tx.Date, p.Account)
			}
			sign := ""
			if n.Sign() < 0 {
				sign = "-"
			}
			digits := n.Abs(n).String()
			if k > 0 {
				if len(digits) <= k {
					digits = strings.Repeat("0", k-len(digits)+1) + digits
				}
				digits = digits[:len(digits)-k] + "." + digits[len(digits)-k:]
			}
			amount := snapshotAmount{Commodity: a.Commodity, Quantity: sign + digits}
			if amount.Cost, err = annotationText(a.Cost); err != nil {
				return nil, err
			}
			if amount.CostBasis, err = annotationText(a.CostBasis); err != nil {
				return nil, err
			}
			v.Amounts = append(v.Amounts, amount)
		}
		s.Postings = append(s.Postings, v)
	}
	return s, nil
}

func (s *transactionSnapshot) validID(id string) bool {
	if s == nil || !validServiceDate(s.Date) || len(s.Postings) == 0 {
		return false
	}
	found := 0
	for _, tag := range s.Tags {
		if tag[0] == "id" {
			if tag[1] != id {
				return false
			}
			found++
		}
	}
	return found == 1
}

func (s *transactionSnapshot) tag(name string) string {
	v := ""
	found := false
	for _, t := range s.Tags {
		if t[0] == name {
			if found {
				return ""
			}
			found = true
			v = t[1]
		}
	}
	return v
}

func (s *transactionSnapshot) matchesBank(account string, cents int64) bool {
	found := false
	total := new(big.Rat)
	for _, p := range s.Postings {
		if p.Account != account {
			continue
		}
		if p.Type != "RegularPosting" {
			return false
		}
		found = true
		for _, a := range p.Amounts {
			// Only accept the literal base-ten quantities captureTransaction writes.
			// Do not interpret a manually edited fraction, exponent or other notation.
			q := strings.TrimPrefix(a.Quantity, "-")
			whole, fraction, point := strings.Cut(q, ".")
			if a.Commodity != "$" || whole == "" || (point && fraction == "") || len(fraction) > 1000 ||
				strings.Trim(whole+fraction, "0123456789") != "" {
				return false
			}
			n, ok := new(big.Rat).SetString(a.Quantity)
			if !ok {
				return false
			}
			total.Add(total, n)
		}
	}
	return found && total.Cmp(big.NewRat(cents, 100)) == 0
}

func reconciliationProof(tx journalTransaction, version int) (*transactionSnapshot, string, error) {
	if version == readableEvidenceVersion {
		snapshot, err := captureTransaction(tx)
		return snapshot, "", err
	}
	digest, err := transactionDigest(tx)
	return nil, digest, err
}
