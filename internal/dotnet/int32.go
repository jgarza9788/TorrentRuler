package dotnet

// ParseInt32 mirrors int.TryParse(string) with NumberStyles.Integer under the
// invariant culture: optional leading/trailing white space (U+0009..U+000D,
// U+0020), an optional leading '+' or '-', ASCII digits, and trailing NUL
// characters, which .NET's number parser ignores. Overflow fails.
func ParseInt32(s string) (int32, bool) {
	i, n := 0, len(s)
	for i < n && isNumWS(s[i]) {
		i++
	}
	neg := false
	if i < n && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	start := i
	var v int64
	for i < n && s[i] >= '0' && s[i] <= '9' {
		v = v*10 + int64(s[i]-'0')
		if v > 1<<31 {
			// Keep consuming digits so the overall shape is still checked,
			// but the value has already overflowed.
			v = 1<<31 + 1
		}
		i++
	}
	if i == start {
		return 0, false
	}
	for i < n && isNumWS(s[i]) {
		i++
	}
	for i < n && s[i] == 0 {
		i++
	}
	if i != n {
		return 0, false
	}
	if neg {
		v = -v
	}
	if v > 1<<31-1 || v < -(1<<31) {
		return 0, false
	}
	return int32(v), true
}

func isNumWS(c byte) bool { return c == ' ' || (c >= '\t' && c <= '\r') }
