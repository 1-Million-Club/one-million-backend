// Package importer reads the cohort Google Sheet (exported as CSV) into members
// and 2026 backfill contributions. See docs/v1-backend-roadmap.md ("The cohort sheet").
//
// Nothing in this package logs or returns a raw name, phone, email or amount
// from the sheet. Problems are reported by row number and a reason code.
package importer

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"sort"
	"strings"

	"github.com/nyaruka/phonenumbers"
)

// Sheet header names, as shown in problem reports.
const (
	headerName  = "NAME"
	headerPhone = "PHONE NUMBER"
)

// Expected header, left to right. Column E repeats the name for scanning.
// Column C differs between versions of the sheet: EMAIL in one, the monthly
// tier in the other (see ColumnC).
var expectedHeader = []string{
	headerName, headerPhone, "", "GROUP", headerName,
	"JANUARY", "FEBRUARY", "MARCH", "APRIL", "MAY", "JUNE",
	"JULY", "AUGUST", "SEPTEMBER", "OCTOBER", "NOVEMBER", "DECEMBER",
}

const (
	colName  = 0
	colPhone = 1
	colThird = 2
	colGroup = 3
	colMonth = 5 // January; December is colMonth + 11
)

// Reason codes for refused rows and warnings. Stable: they're stored in import_row_error.
const (
	ReasonMissingName     = "missing_name"
	ReasonMissingPhone    = "missing_phone"
	ReasonInvalidPhone    = "invalid_phone"
	ReasonDuplicatePhone  = "duplicate_phone_in_file"
	ReasonInvalidAmount   = "invalid_amount"
	WarningInvalidEmail   = "invalid_email_ignored"
	WarningSharedEmail    = "email_shared_with_other_rows"
	WarningCountryAssumed = "country_code_assumed"
	defaultPhoneRegion    = "GH"
	totalsRowName         = "total"
	monthsInYear          = 12
)

// ColumnC says what the sheet's third column holds.
type ColumnC string

// The two known versions of the sheet.
const (
	ColumnCEmail ColumnC = "EMAIL"
	ColumnCTier  ColumnC = "TARGET MONTHLY RANGE"
)

// Row is one member line of the sheet, cleaned and checked.
type Row struct {
	Line   int // line number in the file; the header is line 1
	Name   string
	Phone  string // E.164
	Email  string // lowercase; empty if missing, invalid, or not in this version
	Tier   string // monthly tier label; empty if not in this version
	Group  string
	Months [monthsInYear]*int64 // amount in pesewas per month; nil when blank or zero
}

// Problem is a refused row or a warning, without any of the row's values.
type Problem struct {
	Line   int
	Column string
	Code   string
	Hint   string // masked detail only, for example "+23324•••••12"
}

// Sheet is the result of reading a file.
type Sheet struct {
	ColumnC  ColumnC   // which version of the sheet this is
	Rows     []Row     // rows that can be imported
	Refused  []Problem // rows that can't, one problem each (the first found)
	Warnings []Problem // imported, but worth a look
	Read     int       // member rows read, excluding header, blank and totals rows
}

// ErrBadHeader means the file doesn't have the columns the importer expects.
var ErrBadHeader = errors.New("sheet header does not match the expected columns")

// ReadSheet parses a CSV export of the cohort sheet.
func ReadSheet(r io.Reader) (*Sheet, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1 // exports can have trailing empty columns
	cr.TrimLeadingSpace = true

	header, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("reading header: %w", err)
	}
	third, err := checkHeader(header)
	if err != nil {
		return nil, err
	}

	sheet := &Sheet{ColumnC: third}
	seenPhone := map[string]int{}
	emailLines := map[string][]int{}

	for line := 2; ; line++ {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading line %d: %w", line, err)
		}
		if isBlank(rec) || isTotalsRow(rec) {
			continue
		}
		sheet.Read++

		row, problem, warnings := parseRow(line, rec, third)
		sheet.Warnings = append(sheet.Warnings, warnings...)
		if problem != nil {
			sheet.Refused = append(sheet.Refused, *problem)
			continue
		}
		if first, dup := seenPhone[row.Phone]; dup {
			sheet.Refused = append(sheet.Refused, Problem{
				Line: line, Column: headerPhone, Code: ReasonDuplicatePhone,
				Hint: fmt.Sprintf("same phone as line %d", first),
			})
			continue
		}
		seenPhone[row.Phone] = line
		if row.Email != "" {
			emailLines[row.Email] = append(emailLines[row.Email], line)
		}
		sheet.Rows = append(sheet.Rows, row)
	}

	for _, lines := range emailLines {
		if len(lines) < 2 {
			continue
		}
		for _, l := range lines {
			sheet.Warnings = append(sheet.Warnings, Problem{
				Line: l, Column: "EMAIL", Code: WarningSharedEmail,
				Hint: fmt.Sprintf("%d rows share this email", len(lines)),
			})
		}
	}
	sort.SliceStable(sheet.Warnings, func(i, j int) bool { return sheet.Warnings[i].Line < sheet.Warnings[j].Line })
	return sheet, nil
}

func checkHeader(header []string) (ColumnC, error) {
	if len(header) < len(expectedHeader) {
		return "", fmt.Errorf("%w: found %d columns, want %d", ErrBadHeader, len(header), len(expectedHeader))
	}
	clean := func(i int) string {
		return strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(header[i], "\xef\xbb\xbf")))
	}
	for i, want := range expectedHeader {
		if want == "" {
			continue
		}
		if got := clean(i); got != want {
			return "", fmt.Errorf("%w: column %d is %q, want %q", ErrBadHeader, i+1, got, want)
		}
	}
	switch third := ColumnC(clean(colThird)); third {
	case ColumnCEmail, ColumnCTier:
		return third, nil
	default:
		return "", fmt.Errorf("%w: column 3 is %q, want %q or %q", ErrBadHeader, third, ColumnCEmail, ColumnCTier)
	}
}

func parseRow(line int, rec []string, third ColumnC) (Row, *Problem, []Problem) {
	cell := func(i int) string {
		if i < len(rec) {
			return strings.TrimSpace(rec[i])
		}
		return ""
	}
	row := Row{Line: line, Name: collapseSpaces(cell(colName)), Group: strings.ToUpper(cell(colGroup))}

	if row.Name == "" {
		return row, &Problem{Line: line, Column: headerName, Code: ReasonMissingName}, nil
	}

	rawPhone := cell(colPhone)
	if rawPhone == "" {
		return row, &Problem{Line: line, Column: headerPhone, Code: ReasonMissingPhone}, nil
	}
	phone, region, ok := NormalizePhone(rawPhone)
	if !ok {
		return row, &Problem{Line: line, Column: headerPhone, Code: ReasonInvalidPhone, Hint: MaskPhone(rawPhone)}, nil
	}
	row.Phone = phone

	var warnings []Problem
	if region != "" {
		warnings = append(warnings, Problem{
			Line: line, Column: headerPhone, Code: WarningCountryAssumed,
			Hint: "read as a " + region + " number; the sheet is missing the +",
		})
	}

	for m := 0; m < monthsInYear; m++ {
		amount, err := ParseAmount(cell(colMonth + m))
		if err != nil {
			return row, &Problem{Line: line, Column: expectedHeader[colMonth+m], Code: ReasonInvalidAmount}, nil
		}
		if amount > 0 {
			a := amount
			row.Months[m] = &a
		}
	}

	raw := cell(colThird)
	switch {
	case raw == "":
	case third == ColumnCTier:
		row.Tier = collapseSpaces(raw)
	default:
		if email, ok := normalizeEmail(raw); ok {
			row.Email = email
		} else {
			warnings = append(warnings, Problem{Line: line, Column: "EMAIL", Code: WarningInvalidEmail})
		}
	}
	return row, nil, warnings
}

// NormalizePhone turns a local (024…) or international (+233…, +44…) number
// into E.164. Numbers without a country code are read as Ghanaian first.
//
// Spreadsheets often drop the leading + (447911… instead of +447911…). If a
// number isn't valid as Ghanaian and doesn't start with 0, it is tried once
// more as international. region is then the country it was read as (for
// example "US"), so the caller can warn; it is empty when nothing was assumed.
func NormalizePhone(raw string) (e164, region string, ok bool) {
	cleaned := strings.Map(func(r rune) rune {
		if r == '+' || (r >= '0' && r <= '9') {
			return r
		}
		return -1
	}, raw)
	if strings.HasPrefix(cleaned, "00") {
		cleaned = "+" + cleaned[2:]
	}
	if cleaned == "" {
		return "", "", false
	}
	if num, err := phonenumbers.Parse(cleaned, defaultPhoneRegion); err == nil && phonenumbers.IsValidNumber(num) {
		return phonenumbers.Format(num, phonenumbers.E164), "", true
	}
	if strings.HasPrefix(cleaned, "+") || strings.HasPrefix(cleaned, "0") {
		return "", "", false
	}
	num, err := phonenumbers.Parse("+"+cleaned, "")
	if err != nil || !phonenumbers.IsValidNumber(num) {
		return "", "", false
	}
	return phonenumbers.Format(num, phonenumbers.E164), phonenumbers.GetRegionCodeForNumber(num), true
}

// MaskPhone keeps the first six and last two digits: +23324•••••12.
func MaskPhone(raw string) string {
	r := []rune(strings.TrimSpace(raw))
	if len(r) <= 8 {
		return strings.Repeat("•", len(r))
	}
	return string(r[:6]) + strings.Repeat("•", len(r)-8) + string(r[len(r)-2:])
}

func normalizeEmail(raw string) (string, bool) {
	addr, err := mail.ParseAddress(raw)
	if err != nil || addr.Name != "" {
		return "", false
	}
	email := strings.ToLower(addr.Address)
	at := strings.LastIndex(email, "@")
	if at < 1 || !strings.Contains(email[at:], ".") {
		return "", false
	}
	return email, true
}

func isBlank(rec []string) bool {
	for _, c := range rec {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

func isTotalsRow(rec []string) bool {
	return len(rec) > 0 && strings.EqualFold(strings.TrimSpace(rec[colName]), totalsRowName)
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
