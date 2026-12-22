package importer

import (
	"errors"
	"strconv"
	"strings"
)

var errBadAmount = errors.New("not a valid GHS amount")

// ParseAmount reads a sheet cell like "1500", "1,500.00", "GHS 1,500.5" or "₵250"
// into pesewas, exactly, without floating point. Blank means zero.
// Negative numbers, more than two decimals and stray text are refused.
func ParseAmount(cell string) (int64, error) {
	s := strings.TrimSpace(cell)
	for _, prefix := range []string{"GHS", "GH₵", "GH¢", "₵", "¢"} {
		s = strings.TrimSpace(strings.TrimPrefix(strings.ToUpper(s), prefix))
	}
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, " ", "")
	if s == "" || s == "-" {
		return 0, nil
	}

	whole, frac, hasFrac := strings.Cut(s, ".")
	if whole == "" {
		whole = "0"
	}
	if !allDigits(whole) || (hasFrac && (frac == "" || len(frac) > 2 || !allDigits(frac))) {
		return 0, errBadAmount
	}
	for len(frac) < 2 {
		frac += "0"
	}

	cedis, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || cedis > 1_000_000_000 {
		return 0, errBadAmount
	}
	pesewas, err := strconv.ParseInt(frac, 10, 64)
	if err != nil {
		return 0, errBadAmount
	}
	return cedis*100 + pesewas, nil
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}
