package yamlx

// ParseDateTimeTicks exposes the !!timestamp parser to the devtools: the DateTime's ticks, or
// ok=false where DateTime.Parse throws.
func ParseDateTimeTicks(s string) (ticks int64, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			ok = false
		}
	}()
	return parseDateTime(s).Ticks, true
}
