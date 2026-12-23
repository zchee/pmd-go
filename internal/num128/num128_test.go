package num128

import (
	"errors"
	"strings"
	"testing"
)

func parseRat(t *testing.T, s string) Rat128 {
	t.Helper()
	digits, neg := strings.CutPrefix(s, "-")
	r, ok := ParseLiteral(digits)
	if !ok {
		t.Fatalf("ParseLiteral(%q) failed", s)
	}
	if neg {
		return r.Neg()
	}
	return r
}

func TestMulDivRoundEuclideanHalfUp(t *testing.T) {
	cases := []struct {
		a, b, den, want int64
	}{
		{0, 100, 1, 0},
		{1, 1, 2, 1},
		{3, 1, 2, 2},
		{-1, 1, 2, 0},
		{-3, 1, 2, -1},
		{-5, 1, 2, -2},
		{-125, 1, 100, -1},
		{125, 1, 100, 1},
		{25 * 10000, 360000, 10000 * 127, 70866}, // 25mm in units
		{210 * 10000, 360000, 10000 * 127, 595276},
		{297 * 10000, 360000, 10000 * 127, 841890},
		{-1, 1, 1000, 0},
		{-500, 1, 1000, 0},
		{-501, 1, 1000, -1},
		{1_000_000_000_000, 1_000_000, 1_000_000, 1_000_000_000_000},
		{-1_000_000_000_000, 1_000_000, 1_000_000, -1_000_000_000_000},
	}
	for _, tc := range cases {
		if got := MulDivRound(tc.a, tc.b, tc.den); got != tc.want {
			t.Errorf("MulDivRound(%d, %d, %d) = %d, want %d", tc.a, tc.b, tc.den, got, tc.want)
		}
	}
}

func TestParseCell(t *testing.T) {
	if got, ok := ParseCell("1238.00", 2); !ok || got != parseRat(t, "1238") {
		t.Fatalf("got %v, %v", got, ok)
	}
	if got, ok := ParseCell("-0.05", 2); !ok || got != parseRat(t, "-0.05") {
		t.Fatalf("got %v, %v", got, ok)
	}
	if got, ok := ParseCell("0", 0); !ok || got != Zero {
		t.Fatalf("got %v, %v", got, ok)
	}
	if got, ok := ParseCell("12", 0); !ok || got != parseRat(t, "12") {
		t.Fatalf("got %v, %v", got, ok)
	}
	invalid := []struct {
		text     string
		decimals uint32
	}{
		{"1238", 2},
		{"1238.0", 2},
		{"1238.000", 2},
		{"12.", 0},
		{"12.0", 0},
		{"012", 0},
		{"00.50", 2},
		{".50", 2},
		{"+1.50", 2},
		{"-0.00", 2},
		{"-0", 0},
		{"1,5", 1},
		{"1e3", 0},
		{"", 0},
		{"-", 0},
		{"1 000", 0},
		{"١٢", 0},
		{"1000000000000000000", 0},
		{"9999999999.999999999", 9},
	}
	for _, tc := range invalid {
		if _, ok := ParseCell(tc.text, tc.decimals); ok {
			t.Errorf("ParseCell(%q, %d) succeeded, want false", tc.text, tc.decimals)
		}
	}
	if _, ok := ParseCell("999999999999999999", 0); !ok {
		t.Errorf("max 18-digit integer rejected")
	}
	if _, ok := ParseCell("999999999.999999999", 9); !ok {
		t.Errorf("max 18-digit decimal rejected")
	}
}

func TestRat128ArithmeticAndRounding(t *testing.T) {
	third, err := Whole(1).Div(Whole(3))
	if err != nil {
		t.Fatal(err)
	}
	one, err := third.Mul(Whole(3))
	if err != nil || one != Whole(1) {
		t.Fatalf("1/3 * 3 = %v, %v", one, err)
	}
	sum, err := parseRat(t, "0.1").Add(parseRat(t, "0.2"))
	if err != nil || sum != parseRat(t, "0.3") {
		t.Fatalf("0.1 + 0.2 = %v, %v", sum, err)
	}
	if diff, err := sum.Sub(parseRat(t, "0.3")); err != nil || diff != Zero {
		t.Fatalf("diff = %v, %v", diff, err)
	}
	roundCases := []struct {
		text     string
		decimals uint32
		want     string
	}{
		{"2.5", 0, "3"},
		{"-2.5", 0, "-3"},
		{"2.15", 1, "2.2"},
		{"-1.475", 2, "-1.48"},
		{"1.004", 2, "1.00"},
		{"-0.004", 2, "0.00"},
		{"0.5", 3, "0.500"},
		{"12", 2, "12.00"},
		{"0.125", 2, "0.13"},
	}
	for _, tc := range roundCases {
		got, err := parseRat(t, tc.text).Format(tc.decimals)
		if err != nil || got != tc.want {
			t.Errorf("Format(%q, %d) = %q, %v; want %q", tc.text, tc.decimals, got, err, tc.want)
		}
	}
	if got, err := third.Format(4); err != nil || got != "0.3333" {
		t.Fatalf("1/3 format = %q, %v", got, err)
	}
	if got, err := third.Round(2); err != nil || got != parseRat(t, "0.33") {
		t.Fatalf("1/3 round = %v, %v", got, err)
	}
}

func TestRat128Overflow(t *testing.T) {
	large := parseRat(t, "999999999999999999")
	if _, err := large.Add(Whole(1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("expected ErrTooLarge on add, got %v", err)
	}
	if _, err := large.Mul(Whole(2)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("expected ErrTooLarge on mul, got %v", err)
	}
	if got, err := large.Sub(Whole(1)); err != nil || got != parseRat(t, "999999999999999998") {
		t.Errorf("sub = %v, %v", got, err)
	}
	small := parseRat(t, "0.000001")
	s2, err := small.Mul(small)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Mul(small); !errors.Is(err, ErrTooLarge) {
		t.Errorf("expected ErrTooLarge on denominator overflow, got %v", err)
	}
	half, err := large.Mul(parseRat(t, "0.5"))
	if err != nil {
		t.Fatal(err)
	}
	if back, err := half.Mul(Whole(2)); err != nil || back != large {
		t.Errorf("lowest terms failed: %v, %v", back, err)
	}
	if _, err := large.Format(1); !errors.Is(err, ErrTooLarge) {
		t.Errorf("expected ErrTooLarge on format, got %v", err)
	}
	if got, err := parseRat(t, "999999999.5").Format(9); err != nil || got != "999999999.500000000" {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := parseRat(t, "9999999999.5").Format(9); !errors.Is(err, ErrTooLarge) {
		t.Errorf("expected ErrTooLarge, got %v", err)
	}
}
