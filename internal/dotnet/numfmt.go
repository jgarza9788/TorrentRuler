package dotnet

import (
	"math"
	"strconv"
	"strings"
)

// FormatFixed is double.ToString with a custom pattern "0", "0.#", "0.##", "0.0", ... under the
// invariant culture: the value is taken to 15 significant digits, rounded half away from zero to
// maxDec decimals, and printed with at least minDec decimals (a negative value keeps its "-" even
// when it rounds to zero, as .NET Core 3.0+ does).
func FormatFixed(v float64, minDec, maxDec int) string {
	if math.IsNaN(v) {
		return "NaN"
	}
	if math.IsInf(v, 0) {
		if v > 0 {
			return "∞"
		}
		return "-∞"
	}
	neg := math.Signbit(v)
	m, e, _ := strings.Cut(strconv.FormatFloat(math.Abs(v), 'e', 14, 64), "e")
	exp, _ := strconv.Atoi(e)
	digits := strings.Replace(m, ".", "", 1)
	if v == 0 {
		digits, exp = "0", 0
	}
	p := exp + 1 // digits before the decimal point
	if p <= 0 {
		digits = strings.Repeat("0", 1-p) + digits
		p = 1
	}
	for len(digits) < p+maxDec+1 {
		digits += "0"
	}
	n := []byte(digits[:p+maxDec])
	if digits[p+maxDec] >= '5' {
		i := len(n) - 1
		for ; i >= 0 && n[i] == '9'; i-- {
			n[i] = '0'
		}
		if i < 0 {
			n = append([]byte{'1'}, n...)
			p++
		} else {
			n[i]++
		}
	}
	intPart := strings.TrimLeft(string(n[:p]), "0")
	if intPart == "" {
		intPart = "0"
	}
	frac := string(n[p:])
	for len(frac) > minDec && strings.HasSuffix(frac, "0") {
		frac = frac[:len(frac)-1]
	}
	out := intPart
	if frac != "" {
		out += "." + frac
	}
	if neg {
		out = "-" + out
	}
	return out
}

// DoubleToString is double.ToString() under the invariant culture (.NET Core 3.0+): the shortest
// round-trippable digits, in fixed notation unless the decimal exponent is above 16 or below -5.
func DoubleToString(v float64) string {
	switch {
	case math.IsNaN(v):
		return "NaN"
	case math.IsInf(v, 1):
		return "Infinity"
	case math.IsInf(v, -1):
		return "-Infinity"
	}
	neg := math.Signbit(v)
	if neg {
		v = -v
	}
	sign := ""
	if neg {
		sign = "-"
	}
	if v == 0 {
		return sign + "0"
	}
	e := strconv.FormatFloat(v, 'e', -1, 64) // d.ddddde±XX
	mant, expS, _ := strings.Cut(e, "e")
	digits := strings.Replace(mant, ".", "", 1)
	exp, _ := strconv.Atoi(expS)
	scale := exp + 1 // position of the decimal point relative to the digits
	if scale > 17 || scale < -3 {
		out := digits[:1]
		if len(digits) > 1 {
			out += "." + digits[1:]
		}
		es := "+"
		if exp < 0 {
			es = "-"
			exp = -exp
		}
		ex := strconv.Itoa(exp)
		if len(ex) < 2 {
			ex = "0" + ex
		}
		return sign + out + "E" + es + ex
	}
	if scale <= 0 {
		return sign + "0." + strings.Repeat("0", -scale) + digits
	}
	if scale >= len(digits) {
		return sign + digits + strings.Repeat("0", scale-len(digits))
	}
	return sign + digits[:scale] + "." + digits[scale:]
}
