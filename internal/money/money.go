// Package money parses and formats euro amounts using integer arithmetic
// only. All amounts are cents (int64); floats never touch money.
package money

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Errors returned by the parsers. The messages are user-facing (German).
var (
	ErrInvalid   = errors.New("Ungültiger Betrag")
	ErrTooLarge  = errors.New("Betrag ist zu groß")
	ErrSign      = errors.New("Vorzeichen ist hier nicht erlaubt")
	ErrAmbiguous = errors.New("Betrag ist mehrdeutig: bitte ohne Tausenderpunkt eingeben, z. B. 1000 oder 1000,00")
)

// ParseEuro parses a non-negative euro amount into cents. Zero is accepted;
// callers that need a strictly positive amount check the result themselves.
// A value above max (max > 0) is rejected with ErrTooLarge; max <= 0 means
// "no limit other than int64 range".
//
// Accepted forms: "12", "12,5", "12,50", "12.50", "1.234,56", "1234,56",
// optionally surrounded by spaces and followed by "€". At most two decimals.
// If both '.' and ',' occur, '.' is the thousands separator and ',' the
// decimal mark. A lone '.' followed by exactly three digits ("1.000") is
// ambiguous and rejected with ErrAmbiguous. Signs, exponents, hex, "inf" and
// "NaN" are rejected.
func ParseEuro(s string, max int64) (int64, error) {
	return parse(s, false, max)
}

// ParseEuroSigned is like ParseEuro but also accepts one leading '-' or '+'.
// The absolute value is limited by max.
func ParseEuroSigned(s string, max int64) (int64, error) {
	return parse(s, true, max)
}

func parse(s string, allowSign bool, max int64) (int64, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, " ", " "))
	s = strings.TrimSpace(strings.TrimSuffix(s, "€"))
	if s == "" {
		return 0, ErrInvalid
	}

	negative := false
	if s[0] == '-' || s[0] == '+' {
		if !allowSign {
			return 0, ErrSign
		}
		negative = s[0] == '-'
		s = strings.TrimSpace(s[1:])
	}
	if s == "" {
		return 0, ErrInvalid
	}

	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && c != '.' && c != ',' {
			return 0, ErrInvalid
		}
	}

	intPart, fracPart, err := split(s)
	if err != nil {
		return 0, err
	}

	if len(fracPart) > 2 {
		return 0, ErrInvalid
	}
	for len(fracPart) < 2 {
		fracPart += "0"
	}

	euros, err := strconv.ParseInt(intPart, 10, 64)
	if err != nil {
		return 0, ErrTooLarge
	}
	frac, _ := strconv.ParseInt(fracPart, 10, 64)

	if euros > (math.MaxInt64-frac)/100 {
		return 0, ErrTooLarge
	}
	cents := euros*100 + frac
	if max > 0 && cents > max {
		return 0, ErrTooLarge
	}
	if negative {
		cents = -cents
	}
	return cents, nil
}

// split separates the integer digits (thousands separators removed) from the
// fractional digits of a string consisting only of digits, '.' and ','.
func split(s string) (intPart, fracPart string, err error) {
	dots := strings.Count(s, ".")
	commas := strings.Count(s, ",")

	switch {
	case commas > 1:
		return "", "", ErrInvalid

	case commas == 1:
		i := strings.IndexByte(s, ',')
		left, right := s[:i], s[i+1:]
		if right == "" || !digits(right) {
			return "", "", ErrInvalid
		}
		if dots > 0 {
			if !grouped(left) {
				return "", "", ErrInvalid
			}
			left = strings.ReplaceAll(left, ".", "")
		}
		if left == "" || !digits(left) {
			return "", "", ErrInvalid
		}
		return left, right, nil

	case dots == 1:
		i := strings.IndexByte(s, '.')
		left, right := s[:i], s[i+1:]
		if left == "" || right == "" || !digits(left) || !digits(right) {
			return "", "", ErrInvalid
		}
		if len(right) == 3 {
			return "", "", ErrAmbiguous
		}
		return left, right, nil

	case dots > 1:
		if !grouped(s) {
			return "", "", ErrInvalid
		}
		return strings.ReplaceAll(s, ".", ""), "", nil

	default:
		return s, "", nil
	}
}

// grouped reports whether s is digits grouped by '.' as thousands separators:
// first group 1-3 digits, every further group exactly 3 digits.
func grouped(s string) bool {
	parts := strings.Split(s, ".")
	for i, p := range parts {
		if !digits(p) {
			return false
		}
		if i == 0 && (len(p) < 1 || len(p) > 3) {
			return false
		}
		if i > 0 && len(p) != 3 {
			return false
		}
	}
	return len(parts) > 1
}

func digits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// FormatPlain renders cents as "1,50" (no currency symbol), "-1,50" if negative.
func FormatPlain(cents int64) string {
	abs := uint64(cents)
	sign := ""
	if cents < 0 {
		abs = -uint64(cents)
		sign = "-"
	}
	return fmt.Sprintf("%s%d,%02d", sign, abs/100, abs%100)
}

// Format renders cents as "1,50 €" with a no-break space before the symbol.
func Format(cents int64) string {
	return FormatPlain(cents) + " €"
}
