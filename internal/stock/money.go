package stock

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// Money is always an integer count of minor units — paise for rupees,
// centavos for pesos. There is no float anywhere in a value calculation.

// Prorate is total × part ÷ whole, rounded half up, worked in big integers so a
// large cost times a large quantity cannot overflow. It is how the value of
// part of a batch is found from what the whole batch cost.
func Prorate(total, part, whole int64) int64 {
	if whole <= 0 || part <= 0 || total == 0 {
		return 0
	}
	n := new(big.Int).Mul(big.NewInt(total), big.NewInt(part))
	n.Mul(n, big.NewInt(2))
	n.Add(n, big.NewInt(whole))
	n.Quo(n, new(big.Int).Mul(big.NewInt(whole), big.NewInt(2)))
	return n.Int64()
}

// PercentOf is amount × pct ÷ 100, rounded half up.
func PercentOf(amount int64, pct int) int64 { return Prorate(amount, int64(pct), 100) }

// FormatMinor renders minor units as a plain decimal with two places, the form
// a spreadsheet reads as a number: 123456 → "1234.56", -5 → "-0.05".
func FormatMinor(minor int64) string {
	sign := ""
	if minor < 0 {
		sign = "-"
		minor = -minor
	}
	return fmt.Sprintf("%s%d.%02d", sign, minor/100, minor%100)
}

// ParseMinor reads a decimal amount typed by a person — "1,250.5", "1250",
// "₹1250.50" — into minor units, exactly. More than two decimal places is an
// error rather than a silent rounding.
func ParseMinor(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	s = strings.NewReplacer(",", "", "₹", "", "₱", "", "Rs.", "", "Rs", "", "PHP", "", "INR", "", " ", "").Replace(s)
	if s == "" {
		return 0, fmt.Errorf("an amount is required")
	}
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	whole, frac, _ := strings.Cut(s, ".")
	if len(frac) > 2 {
		return 0, fmt.Errorf("%q has more than two decimal places", raw)
	}
	frac += strings.Repeat("0", 2-len(frac))
	if whole == "" {
		whole = "0"
	}
	if len(whole) > 15 {
		return 0, fmt.Errorf("%q is too large", raw)
	}
	for _, c := range whole + frac {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("%q is not an amount", raw)
		}
	}
	w, _ := strconv.ParseInt(whole, 10, 64)
	f, _ := strconv.ParseInt(frac, 10, 64)
	v := w*100 + f
	if neg {
		v = -v
	}
	return v, nil
}
