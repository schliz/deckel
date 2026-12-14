package money

import (
	"errors"
	"math"
	"testing"
)

func TestParseEuro(t *testing.T) {
	tests := []struct {
		in   string
		max  int64
		want int64
		err  error
	}{
		{"12", 0, 1200, nil},
		{"0", 0, 0, nil},
		{"12,5", 0, 1250, nil},
		{"12,50", 0, 1250, nil},
		{"12.50", 0, 1250, nil},
		{"12.5", 0, 1250, nil},
		{"1.234,56", 0, 123456, nil},
		{"1234,56", 0, 123456, nil},
		{"1.234.567,89", 0, 123456789, nil},
		{"1.234.567", 0, 123456700, nil},
		{"  12,50  ", 0, 1250, nil},
		{"12,50 €", 0, 1250, nil},
		{"12,50€", 0, 1250, nil},
		{"12,50 €", 0, 1250, nil},
		{"007", 0, 700, nil},
		{"0,01", 0, 1, nil},
		{"1.000", 0, 0, ErrAmbiguous},
		{"1.000,00", 0, 100000, nil},
		{"12,505", 0, 0, ErrInvalid},
		{"12.505", 0, 0, ErrAmbiguous},
		{"12.5051", 0, 0, ErrInvalid},
		{"", 0, 0, ErrInvalid},
		{" ", 0, 0, ErrInvalid},
		{"€", 0, 0, ErrInvalid},
		{",5", 0, 0, ErrInvalid},
		{".5", 0, 0, ErrInvalid},
		{"5,", 0, 0, ErrInvalid},
		{"5.", 0, 0, ErrInvalid},
		{"1,2,3", 0, 0, ErrInvalid},
		{"1,234.56", 0, 0, ErrInvalid},
		{"12.34.56", 0, 0, ErrInvalid},
		{"1234.567.890", 0, 0, ErrInvalid},
		{"inf", 0, 0, ErrInvalid},
		{"Inf", 0, 0, ErrInvalid},
		{"NaN", 0, 0, ErrInvalid},
		{"1e3", 0, 0, ErrInvalid},
		{"1E3", 0, 0, ErrInvalid},
		{"0x10", 0, 0, ErrInvalid},
		{"-5", 0, 0, ErrSign},
		{"+5", 0, 0, ErrSign},
		{"5-", 0, 0, ErrInvalid},
		{"1 000", 0, 0, ErrInvalid},
		{"12,50", 1250, 1250, nil},
		{"12,51", 1250, 0, ErrTooLarge},
		{"99999999999999999999", 0, 0, ErrTooLarge},
		{"92233720368547758,07", 0, math.MaxInt64, nil},
		{"92233720368547758,08", 0, 0, ErrTooLarge},
	}
	for _, tc := range tests {
		got, err := ParseEuro(tc.in, tc.max)
		if !errors.Is(err, tc.err) {
			t.Errorf("ParseEuro(%q, %d) err = %v, want %v", tc.in, tc.max, err, tc.err)
			continue
		}
		if err == nil && got != tc.want {
			t.Errorf("ParseEuro(%q, %d) = %d, want %d", tc.in, tc.max, got, tc.want)
		}
	}
}

func TestParseEuroSigned(t *testing.T) {
	tests := []struct {
		in   string
		max  int64
		want int64
		err  error
	}{
		{"-12,50", 0, -1250, nil},
		{"+12,50", 0, 1250, nil},
		{"- 5", 0, -500, nil},
		{"-1.234,56 €", 0, -123456, nil},
		{"0", 0, 0, nil},
		{"-0", 0, 0, nil},
		{"-", 0, 0, ErrInvalid},
		{"--5", 0, 0, ErrInvalid},
		{"-1.000", 0, 0, ErrAmbiguous},
		{"-100,01", 10000, 0, ErrTooLarge},
		{"-100,00", 10000, -10000, nil},
		{"-inf", 0, 0, ErrInvalid},
	}
	for _, tc := range tests {
		got, err := ParseEuroSigned(tc.in, tc.max)
		if !errors.Is(err, tc.err) {
			t.Errorf("ParseEuroSigned(%q) err = %v, want %v", tc.in, err, tc.err)
			continue
		}
		if err == nil && got != tc.want {
			t.Errorf("ParseEuroSigned(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestFormat(t *testing.T) {
	tests := []struct {
		in         int64
		plain, cur string
	}{
		{0, "0,00", "0,00 €"},
		{150, "1,50", "1,50 €"},
		{5, "0,05", "0,05 €"},
		{-250, "-2,50", "-2,50 €"},
		{123456, "1234,56", "1234,56 €"},
		{math.MinInt64, "-92233720368547758,08", "-92233720368547758,08 €"},
	}
	for _, tc := range tests {
		if got := FormatPlain(tc.in); got != tc.plain {
			t.Errorf("FormatPlain(%d) = %q, want %q", tc.in, got, tc.plain)
		}
		if got := Format(tc.in); got != tc.cur {
			t.Errorf("Format(%d) = %q, want %q", tc.in, got, tc.cur)
		}
	}
}

func FuzzParseEuro(f *testing.F) {
	for _, s := range []string{"12", "12,5", "1.234,56", "1.000", "inf", "NaN", "1e300", "0x1p3", "-5", "", "€", "9999999999999999999999", ",", "."} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got, err := ParseEuro(s, 0)
		if err == nil && got < 0 {
			t.Fatalf("ParseEuro(%q) = %d, negative without error", s, got)
		}
		gs, errS := ParseEuroSigned(s, 0)
		if err == nil {
			if errS != nil || gs != got {
				t.Fatalf("signed/unsigned disagree on %q: %d,%v vs %d,%v", s, got, err, gs, errS)
			}
			// Round trip: formatting and reparsing must be stable.
			back, err := ParseEuro(FormatPlain(got), 0)
			if err != nil || back != got {
				t.Fatalf("round trip %q -> %d -> %q -> %d, %v", s, got, FormatPlain(got), back, err)
			}
		}
		if _, err := ParseEuro(s, 100); err == nil && got > 100 {
			t.Fatalf("max not enforced for %q", s)
		}
	})
}
