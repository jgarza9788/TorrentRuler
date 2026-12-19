package tzinfo

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var (
	localOnce sync.Once
	localZone *TimeZone
)

// LocalZone is TimeZoneInfo.Local on Unix: the zone named by $TZ (a leading ':' ignored; a relative
// value is looked up under the zoneinfo directory, an empty one means UTC), else
// /etc/localtime; UTC when neither can be read. Cached for the process like .NET's.
func LocalZone() *TimeZone {
	localOnce.Do(func() { localZone = loadLocal() })
	return localZone
}

func loadLocal() (z *TimeZone) {
	defer func() {
		if recover() != nil || z == nil {
			z = UTC
		}
	}()
	tz, set := os.LookupEnv("TZ")
	path := "/etc/localtime"
	id := "Local"
	if set {
		tz = strings.TrimPrefix(tz, ":")
		if tz == "" {
			return UTC
		}
		id = tz
		if filepath.IsAbs(tz) {
			path = tz
		} else {
			path = timeZoneDirectory() + tz
		}
	} else if target, err := os.Readlink(path); err == nil {
		if i := strings.Index(target, "zoneinfo/"); i >= 0 {
			id = target[i+len("zoneinfo/"):]
		}
	}
	data, ok := readTzFile(path)
	if !ok {
		return UTC
	}
	return fromTzData(data, id)
}

// LocalOffset is TimeZoneInfo.GetLocalUtcOffset(dateTime, NoThrowOnInvalidTime) for an
// Unspecified or Local DateTime with the given ticks.
func LocalOffset(ticks int64) int64 {
	off, err := LocalZone().GetUtcOffset(DateTime{ticks, Unspecified})
	if err != nil {
		return LocalZone().BaseUtcOffset()
	}
	return off
}

// LocalOffsetFromUtc is the local zone's offset at a UTC instant (DateTime.Now's and
// TimeZoneInfo.GetUtcOffsetFromUtc's view).
func LocalOffsetFromUtc(utcTicks int64) int64 {
	off, err := LocalZone().GetUtcOffsetFromUtc(utcTicks)
	if err != nil {
		return LocalZone().BaseUtcOffset()
	}
	return off
}
