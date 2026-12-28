// Package recon holds everything MatchMaterial knows: quantities, materials,
// the append-only site book, and the theoretical-versus-actual comparison.
// It has no I/O of its own beyond CSV readers and writers on io streams.
package recon

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// Qty is a quantity in thousandths of the material's own unit: grams for a
// material counted in kilograms, litres for one counted in cubic metres. It is
// an integer so that sums and comparisons are exact; binary floats are never
// used for a quantity anywhere in this tool.
type Qty int64

// maxWholeDigits caps one typed figure at under a billion units, so a tonnes
// conversion and the sum of thousands of entries stay far inside int64.
const maxWholeDigits = 9

// ParseQty reads a quantity as typed. It accepts digits, at most one decimal
// point with up to three decimals, and commas only as a well-formed thousands
// separator in Indian (1,00,000) or international (100,000) grouping. Anything
// else is refused with a message that repeats what was typed, because quietly
// stripping a comma turns "1,5" into 15.
func ParseQty(raw string) (Qty, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, errors.New("no quantity was typed")
	}
	if s[0] == '-' {
		return 0, fmt.Errorf("%q: a quantity cannot be negative; record a return or a correction instead", raw)
	}
	s = strings.TrimPrefix(s, "+")
	whole, frac, hasPoint := strings.Cut(s, ".")
	if hasPoint && strings.Contains(frac, ".") {
		return 0, fmt.Errorf("%q has more than one decimal point", raw)
	}
	if hasPoint && frac == "" {
		return 0, fmt.Errorf("%q ends in a decimal point", raw)
	}
	if strings.Contains(frac, ",") {
		return 0, fmt.Errorf("%q has a comma after the decimal point", raw)
	}
	if strings.Contains(whole, ",") {
		if !groupedOK(whole) {
			return 0, fmt.Errorf("%q: a comma is read only as a thousands separator (1,000 or 1,00,000); for a decimal, type a point, as in 1.5", raw)
		}
		whole = strings.ReplaceAll(whole, ",", "")
	}
	if whole == "" {
		whole = "0"
	}
	if !allDigits(whole) || !allDigits(frac) {
		return 0, fmt.Errorf("%q is not a number: use digits and at most one decimal point", raw)
	}
	if len(frac) > 3 {
		return 0, fmt.Errorf("%q has more than three decimals; this tool keeps quantities to 0.001 of a unit", raw)
	}
	whole = strings.TrimLeft(whole, "0")
	if len(whole) > maxWholeDigits {
		return 0, fmt.Errorf("%q is too large for this tool", raw)
	}
	frac += strings.Repeat("0", 3-len(frac))
	var q int64
	for _, c := range whole + frac {
		q = q*10 + int64(c-'0')
	}
	return Qty(q), nil
}

func allDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// groupedOK reports whether an integer part with commas is grouped the
// international way (1-3 digits, then threes) or the Indian way (1-2 digits,
// then twos, then a final three).
func groupedOK(whole string) bool {
	groups := strings.Split(whole, ",")
	for _, g := range groups {
		if g == "" || !allDigits(g) {
			return false
		}
	}
	first, rest := groups[0], groups[1:]
	international := len(first) <= 3
	for _, g := range rest {
		international = international && len(g) == 3
	}
	indian := len(first) <= 2 && len(rest[len(rest)-1]) == 3
	for _, g := range rest[:len(rest)-1] {
		indian = indian && len(g) == 2
	}
	return international || indian
}

// String writes a quantity with three decimals and international grouping,
// e.g. 12,345.600. The unit is the caller's to add.
func (q Qty) String() string {
	sign := ""
	v := int64(q)
	if v < 0 {
		sign, v = "-", -v
	}
	whole := fmt.Sprintf("%d", v/1000)
	var b strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return fmt.Sprintf("%s%s.%03d", sign, b.String(), v%1000)
}

// ParsePercent reads a percentage such as "3" or "2.5" into basis points
// (hundredths of a percent). No commas, no sign, at most two decimals, and no
// more than 100 per cent.
func ParsePercent(raw string) (int64, error) {
	s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(raw), "%"))
	if s == "" {
		return 0, errors.New("no percentage was typed")
	}
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" {
		whole = "0"
	}
	if !allDigits(whole) || !allDigits(frac) || strings.Count(s, ".") > 1 || strings.HasSuffix(s, ".") {
		return 0, fmt.Errorf("%q is not a percentage: type digits and at most one decimal point, as in 2.5", raw)
	}
	if len(frac) > 2 {
		return 0, fmt.Errorf("%q has more than two decimals", raw)
	}
	if len(whole) > 3 {
		return 0, fmt.Errorf("%q is more than 100 per cent", raw)
	}
	frac += strings.Repeat("0", 2-len(frac))
	var bp int64
	for _, c := range whole + frac {
		bp = bp*10 + int64(c-'0')
	}
	if bp > 10000 {
		return 0, fmt.Errorf("%q is more than 100 per cent", raw)
	}
	return bp, nil
}

// PercentString writes basis points back as a percentage, e.g. 250 -> "2.50".
func PercentString(bp int64) string { return fmt.Sprintf("%d.%02d", bp/100, bp%100) }

// scale returns q*(10000+a)*(10000+b)/1e8, rounded down when up is false
// and up when up is true. b may be negative (an under-tolerance).
func scale(q Qty, a, b int64, roundUp bool) Qty {
	n := new(big.Int).SetInt64(int64(q))
	n.Mul(n, big.NewInt(10000+a))
	n.Mul(n, big.NewInt(10000+b))
	d := big.NewInt(100000000)
	quo, rem := new(big.Int).QuoRem(n, d, new(big.Int))
	if roundUp && rem.Sign() > 0 {
		quo.Add(quo, big.NewInt(1))
	}
	return Qty(quo.Int64())
}

// mulRoundHalfUp returns a*b/1000 rounded half up: the product of two
// milli-quantities, back in milli units. Used for bags x kg per bag and for
// m3 x kg per m3.
func mulRoundHalfUp(a, b Qty) Qty {
	n := new(big.Int).Mul(big.NewInt(int64(a)), big.NewInt(int64(b)))
	n.Add(n, big.NewInt(500))
	return Qty(new(big.Int).Quo(n, big.NewInt(1000)).Int64())
}
