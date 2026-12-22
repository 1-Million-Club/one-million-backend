package importer_test

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/1-Million-Club/one-million-backend/internal/importer"
)

func readFixture(t *testing.T) *importer.Sheet {
	t.Helper()
	f, err := os.Open("testdata/sheet.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sheet, err := importer.ReadSheet(f)
	if err != nil {
		t.Fatalf("ReadSheet: %v", err)
	}
	return sheet
}

func TestReadSheet_SortsRowsIntoImportedAndRefused(t *testing.T) {
	sheet := readFixture(t)

	if sheet.Read != 9 {
		t.Errorf("Read = %d, want 9 (blank and totals rows skipped)", sheet.Read)
	}
	if len(sheet.Rows) != 4 {
		t.Fatalf("imported rows = %d, want 4", len(sheet.Rows))
	}

	wantRefused := map[int]string{
		6:  importer.ReasonMissingName,
		7:  importer.ReasonMissingPhone,
		8:  importer.ReasonInvalidPhone,
		9:  importer.ReasonDuplicatePhone,
		10: importer.ReasonInvalidAmount,
	}
	if len(sheet.Refused) != len(wantRefused) {
		t.Fatalf("refused = %+v, want %d rows", sheet.Refused, len(wantRefused))
	}
	for _, p := range sheet.Refused {
		if wantRefused[p.Line] != p.Code {
			t.Errorf("line %d refused as %q, want %q", p.Line, p.Code, wantRefused[p.Line])
		}
	}
}

func TestReadSheet_CleansValues(t *testing.T) {
	sheet := readFixture(t)
	byLine := map[int]importer.Row{}
	for _, r := range sheet.Rows {
		byLine[r.Line] = r
	}

	one := byLine[2]
	if one.Phone != "+233240000001" || one.Email != "one@example.com" || one.Group != "AUREUS" {
		t.Errorf("line 2 = %+v", one)
	}
	if one.Months[0] == nil || *one.Months[0] != 150000 || *one.Months[1] != 150000 || one.Months[2] != nil {
		t.Errorf("line 2 months wrong: Jan=%v Feb=%v Mar=%v", one.Months[0], one.Months[1], one.Months[2])
	}

	two := byLine[3]
	if two.Months[2] != nil {
		t.Error("a 0 amount must count as nothing logged")
	}
	if two.Months[11] == nil || *two.Months[11] != 200000 {
		t.Errorf("December = %v, want 200000", two.Months[11])
	}

	if three := byLine[4]; three.Phone != "+447911123456" {
		t.Errorf("UK phone = %q", three.Phone)
	}

	four := byLine[5]
	if four.Name != "Test Member Four" {
		t.Errorf("name spaces not collapsed: %q", four.Name)
	}
	if four.Email != "" {
		t.Errorf("invalid email kept: %q", four.Email)
	}
	if four.Months[0] == nil || *four.Months[0] != 10050 {
		t.Errorf("GHS 100.5 = %v, want 10050", four.Months[0])
	}
}

func TestReadSheet_Warnings(t *testing.T) {
	sheet := readFixture(t)
	got := map[int]string{}
	for _, w := range sheet.Warnings {
		got[w.Line] = w.Code
	}
	want := map[int]string{
		3: importer.WarningSharedEmail,
		4: importer.WarningSharedEmail,
		5: importer.WarningInvalidEmail,
	}
	for line, code := range want {
		if got[line] != code {
			t.Errorf("line %d warning = %q, want %q", line, got[line], code)
		}
	}
}

func TestReadSheet_ProblemsNeverHoldRawValues(t *testing.T) {
	sheet := readFixture(t)
	for _, p := range append(sheet.Refused, sheet.Warnings...) {
		for _, raw := range []string{"12345", "abc", "not-an-email", "shared@example.com", "Test Member"} {
			if strings.Contains(p.Hint, raw) {
				t.Errorf("line %d hint %q leaks %q", p.Line, p.Hint, raw)
			}
		}
	}
}

func TestReadSheet_BadHeader(t *testing.T) {
	_, err := importer.ReadSheet(strings.NewReader("NAME,PHONE,EMAIL\nA,B,C\n"))
	if !errors.Is(err, importer.ErrBadHeader) {
		t.Fatalf("err = %v, want ErrBadHeader", err)
	}
}

func TestReadSheet_HeaderWithByteOrderMark(t *testing.T) {
	data, err := os.ReadFile("testdata/sheet.csv")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := importer.ReadSheet(strings.NewReader("\xef\xbb\xbf" + string(data))); err != nil {
		t.Fatalf("BOM header refused: %v", err)
	}
}

func TestParseAmount(t *testing.T) {
	tests := []struct {
		in      string
		want    int64
		wantErr bool
	}{
		{"", 0, false},
		{"-", 0, false},
		{"1500", 150000, false},
		{"1,500.00", 150000, false},
		{"1,500.5", 150050, false},
		{"GHS 2,000", 200000, false},
		{"₵250", 25000, false},
		{"0.05", 5, false},
		{".5", 50, false},
		{"-100", 0, true},
		{"1.234", 0, true},
		{"abc", 0, true},
		{"12a", 0, true},
		{"1.", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := importer.ParseAmount(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("ParseAmount(%q) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}

func TestNormalizePhone(t *testing.T) {
	tests := []struct {
		in, want, region string
		ok               bool
	}{
		{"024 000 0001", "+233240000001", "", true},
		{"0240000001", "+233240000001", "", true},
		{"240000001", "+233240000001", "", true}, // Excel dropped the leading 0
		{"+233 24 000 0001", "+233240000001", "", true},
		{"00233240000001", "+233240000001", "", true},
		{"+44 7911 123456", "+447911123456", "", true},
		{"447400123456", "+447400123456", "GB", true}, // Excel dropped the +
		{"12124567890", "+12124567890", "US", true},
		{"054890159", "", "", false}, // local number with a digit missing: never retried abroad
		{"12345", "", "", false},
		{"", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, region, ok := importer.NormalizePhone(tt.in)
			if ok != tt.ok || got != tt.want || region != tt.region {
				t.Errorf("NormalizePhone(%q) = %q, %q, %v; want %q, %q, %v",
					tt.in, got, region, ok, tt.want, tt.region, tt.ok)
			}
		})
	}
}

func TestReadSheet_WarnsWhenCountryAssumed(t *testing.T) {
	header := "NAME,PHONE NUMBER,EMAIL,GROUP,NAME,JANUARY,FEBRUARY,MARCH,APRIL,MAY,JUNE,JULY,AUGUST,SEPTEMBER,OCTOBER,NOVEMBER,DECEMBER\n"
	sheet, err := importer.ReadSheet(strings.NewReader(header + "Abroad Member,447400123456,,AUREUS,Abroad Member,,,,,,,,,,,,\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(sheet.Rows) != 1 || sheet.Rows[0].Phone != "+447400123456" {
		t.Fatalf("rows = %+v", sheet.Rows)
	}
	if len(sheet.Warnings) != 1 || sheet.Warnings[0].Code != importer.WarningCountryAssumed ||
		!strings.Contains(sheet.Warnings[0].Hint, "GB") || strings.Contains(sheet.Warnings[0].Hint, "7400") {
		t.Errorf("warnings = %+v", sheet.Warnings)
	}
}

func TestMaskPhone(t *testing.T) {
	if got := importer.MaskPhone("+233240000012"); got != "+23324•••••12" {
		t.Errorf("MaskPhone = %q", got)
	}
	if got := importer.MaskPhone("12345"); got != "•••••" {
		t.Errorf("short MaskPhone = %q", got)
	}
}

func TestReadSheet_TierVersion(t *testing.T) {
	f, err := os.Open("testdata/sheet_tier.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sheet, err := importer.ReadSheet(f)
	if err != nil {
		t.Fatalf("ReadSheet: %v", err)
	}
	if sheet.ColumnC != importer.ColumnCTier {
		t.Errorf("ColumnC = %q, want tier", sheet.ColumnC)
	}
	if len(sheet.Rows) != 2 || len(sheet.Refused) != 0 {
		t.Fatalf("rows %d refused %d, want 2 and 0", len(sheet.Rows), len(sheet.Refused))
	}
	if r := sheet.Rows[0]; r.Tier != "GHS 1,000 – 2,499" || r.Email != "" {
		t.Errorf("row = tier %q email %q", r.Tier, r.Email)
	}
}

func TestReadSheet_UnknownThirdColumn(t *testing.T) {
	header := "NAME,PHONE NUMBER,NOTES,GROUP,NAME,JANUARY,FEBRUARY,MARCH,APRIL,MAY,JUNE,JULY,AUGUST,SEPTEMBER,OCTOBER,NOVEMBER,DECEMBER\n"
	_, err := importer.ReadSheet(strings.NewReader(header))
	if !errors.Is(err, importer.ErrBadHeader) {
		t.Fatalf("err = %v, want ErrBadHeader", err)
	}
}
