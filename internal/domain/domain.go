// Package domain holds the persisted entities, enums, the condition tree and action shapes.
package domain

import (
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// SourceType mirrors the C# enum; values are stored as their names.
type SourceType int

const (
	Qbittorrent SourceType = iota
	Plex
	Jellyfin
	Tautulli
	Jellystat
	Jellyglance
)

var SourceTypeNames = []string{"Qbittorrent", "Plex", "Jellyfin", "Tautulli", "Jellystat", "Jellyglance"}

// AllSourceTypes is Enum.GetValues<SourceType>() order.
var AllSourceTypes = []SourceType{Qbittorrent, Plex, Jellyfin, Tautulli, Jellystat, Jellyglance}

func (s SourceType) String() string { return enumName(int(s), SourceTypeNames) }

type ParallelismLevel int

const (
	ParallelismLow ParallelismLevel = iota
	ParallelismMedium
	ParallelismHigh
	ParallelismVeryHigh
)

var ParallelismLevelNames = []string{"Low", "Medium", "High", "VeryHigh"}

func (p ParallelismLevel) String() string { return enumName(int(p), ParallelismLevelNames) }

type RunOutcome int

const (
	RunSuccess RunOutcome = iota
	RunPartialFailure
	RunFailed
	RunSkipped
)

var RunOutcomeNames = []string{"Success", "PartialFailure", "Failed", "Skipped"}

func (o RunOutcome) String() string { return enumName(int(o), RunOutcomeNames) }

// enumName is Enum.ToString(): the name, or the number for an undefined value.
func enumName(v int, names []string) string {
	if v >= 0 && v < len(names) {
		return names[v]
	}
	return strconv.Itoa(v)
}

// EnumName exposes enumName for other packages.
func EnumName(v int, names []string) string { return enumName(v, names) }

// ParseEnum is Enum.TryParse(value, ignoreCase, out _) for an int enum with the given names
// (values 0..n-1).
func ParseEnum(s string, names []string, ignoreCase bool) (int, bool) {
	v, err := enumParse(s, names, ignoreCase)
	return v, err == nil
}

// EnumParse is Enum.Parse<T>(value) (case-sensitive), including its exceptions. A nil value
// throws ArgumentNullException.
func EnumParse(s *string, names []string) (int, error) {
	if s == nil {
		return 0, dotnet.NewException("ArgumentNullException", "Value cannot be null. (Parameter 'value')")
	}
	return enumParse(*s, names, false)
}

func isNumberWhite(r rune) bool { return r == 0x20 || (r >= 0x09 && r <= 0x0D) }

// enumParse is Enum.TryParseByValueOrName for an Int32-backed enum.
func enumParse(value string, names []string, ignoreCase bool) (int, error) {
	if value != "" {
		r, _ := utf8.DecodeRuneInString(value)
		if IsWhiteSpace(r) {
			value = TrimStart(value)
		}
		if value != "" {
			c := value[0]
			if !(c >= '0' && c <= '9') && c != '-' && c != '+' {
				return enumParseByName(value, names, ignoreCase)
			}
			v, status := parseInt32Enum(value)
			switch status {
			case 0:
				return v, nil
			case 2:
				return 0, dotnet.NewException("OverflowException", "Value was either too large or too small for an Int32.")
			}
			return enumParseByName(value, names, ignoreCase)
		}
	}
	return 0, dotnet.NewException("ArgumentException", "Must specify valid information for parsing in the string. (Parameter 'value')")
}

// parseInt32Enum is Number.TryParseBinaryIntegerStyle with AllowLeadingSign | AllowTrailingWhite
// and invariant signs: 0 ok, 1 failed, 2 overflow.
func parseInt32Enum(s string) (int, int) {
	i, neg := 0, false
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		neg = s[i] == '-'
		i++
	}
	if i >= len(s) || s[i] < '0' || s[i] > '9' {
		return 0, 1
	}
	var n int64
	overflow := false
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		if !overflow {
			n = n*10 + int64(s[i]-'0')
			if n > 2147483648 {
				overflow = true
			}
		}
	}
	for i < len(s) && isNumberWhite(rune(s[i])) {
		i++
	}
	for ; i < len(s); i++ { // trailing NULs are tolerated
		if s[i] != 0 {
			return 0, 1
		}
	}
	if neg {
		n = -n
	}
	if overflow || n > 2147483647 || n < -2147483648 {
		return 0, 2
	}
	return int(n), 0
}

func enumParseByName(original string, names []string, ignoreCase bool) (int, error) {
	value := original
	result := 0
	ok := true
	for len(value) > 0 {
		var span string
		idx := strings.IndexByte(value, ',')
		if idx < 0 {
			span = Trim(value)
			value = ""
		} else {
			if idx == len(value)-1 {
				ok = false
				break
			}
			span = Trim(value[:idx])
			value = value[idx+1:]
		}
		found := false
		for i, n := range names {
			if span == n || (ignoreCase && EqualsIgnoreCase(span, n)) {
				result |= i
				found = true
				break
			}
		}
		if !found {
			ok = false
			break
		}
	}
	if ok {
		return result, nil
	}
	return 0, dotnet.NewException("ArgumentException", "Requested value '"+original+"' was not found.")
}

// AppSettings is the singleton row (Id is always 1).
type AppSettings struct {
	ID               int
	ParallelismLevel ParallelismLevel
	GlobalDryRun     bool
	GlobalKillSwitch bool
	Theme            string
	LogLevel         string
	TimeZoneID       string
	SetupCompleted   bool
}

func NewAppSettings() AppSettings {
	return AppSettings{ID: 1, ParallelismLevel: ParallelismMedium, Theme: "system", LogLevel: "Information", TimeZoneID: "UTC"}
}

type Instance struct {
	ID                int
	Name              string
	SourceType        SourceType
	BaseURL           string
	ApiKeyProtected   *string
	Username          *string
	PasswordProtected *string
	Enabled           bool
	TimeoutSeconds    int
	VerifySsl         bool
	ExtraConfigJSON   *string
	CreatedAt         time.Time
	UpdatedAt         time.Time
	LastTestedAt      *time.Time
	LastTestSucceeded *bool
	LastTestLatencyMs *int
	LastTestMessage   *string
}

type PathMappingRule struct {
	ID              int
	SourcePrefix    string
	CanonicalPrefix string
	Enabled         bool
	CreatedAt       time.Time
}

type Rule struct {
	ID                    int
	Name                  string
	Description           *string
	Enabled               bool
	Priority              int
	StopOnMatch           bool
	DryRun                bool
	CronExpression        string
	TimeZoneID            string
	ConditionTreeJSON     string
	AdvancedSQL           *string
	UseAdvancedSQL        bool
	ActionsJSON           string
	TargetInstanceIDsJSON string
	CreatedAt             time.Time
	UpdatedAt             time.Time
	LastRunAt             *time.Time
}

type RunRecord struct {
	ID                   int64
	RuleID               int
	StartedAt            time.Time
	FinishedAt           *time.Time
	Outcome              RunOutcome
	MatchedCount         int
	ActionsExecutedCount int
	ActionsSkippedCount  int
	ActionsFailedCount   int
	WasDryRun            bool
	ErrorMessage         *string
	DetailsJSON          *string
}

type StoragePathConfig struct {
	ID                            int
	Name                          string
	Path                          string
	Enabled                       bool
	FolderSizeScanIntervalMinutes int
	CreatedAt                     time.Time
	UpdatedAt                     time.Time
}

type User struct {
	ID           int
	Username     string
	PasswordHash string
	CreatedAt    time.Time
	LastLoginAt  *time.Time
}

// ---- AdvancedSqlTemplate ----

const AdvancedSQLHeader = "SELECT DISTINCT t.instance_id AS instance_id, t.hash AS torrent_hash\nFROM qbittorrent t\nWHERE"
const AdvancedSQLNewRule = AdvancedSQLHeader + " 1 = 1"

// FromLegacyWhere converts a pre-full-query WHERE expression into a full query. Blank input comes back unchanged.
func FromLegacyWhere(where *string) *string {
	if where == nil || IsNullOrWhiteSpace(*where) {
		return where
	}
	s := AdvancedSQLHeader + " " + Trim(*where)
	return &s
}

// ---- SourceNaming ----

const Wildcard = "*"
const NamePattern = `^[A-Za-z0-9][A-Za-z0-9_-]*$`
const NameValidationMessage = "Name must start with a letter or digit and contain only letters, digits, hyphens and underscores -- it becomes a segment of field keys like jellyfin.<name>.title."
const StorageTypeKey = "storage"
const AnchorType = Qbittorrent

func TypeKey(t SourceType) string { return LowerInvariant(t.String()) }

// MediaHistoryTypes is every source type but the anchor, in enum order.
func MediaHistoryTypes() []SourceType {
	var out []SourceType
	for _, t := range AllSourceTypes {
		if t != AnchorType {
			out = append(out, t)
		}
	}
	return out
}

func ProvidesMedia(t SourceType) bool { return t == Plex || t == Jellyfin }

func ProvidesWatchHistory(t SourceType) bool {
	return t == Tautulli || t == Jellystat || t == Jellyglance || t == Jellyfin
}

// IsValidName mirrors Regex.IsMatch(name, NamePattern). Note .NET's '$' also matches before a
// final "\n".
func IsValidName(name string) bool {
	s := strings.TrimSuffix(name, "\n")
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		alnum := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if i == 0 && !alnum {
			return false
		}
		if !alnum && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// ---- .NET string helpers ----

// IsWhiteSpace is char.IsWhiteSpace.
func IsWhiteSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\v', '\f', '\r', 0x85, 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

// IsNullOrWhiteSpace for a non-null string.
func IsNullOrWhiteSpace(s string) bool {
	for _, r := range s {
		if !IsWhiteSpace(r) {
			return false
		}
	}
	return true
}

// Trim is string.Trim() (char.IsWhiteSpace).
func Trim(s string) string { return strings.TrimFunc(s, IsWhiteSpace) }

func TrimEnd(s string) string { return strings.TrimRightFunc(s, IsWhiteSpace) }

func TrimStart(s string) string { return strings.TrimLeftFunc(s, IsWhiteSpace) }

// Str returns *p or "" (C# string interpolation of a null string).
func Str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// Ptr returns a pointer to v.
func Ptr[T any](v T) *T { return &v }

// IsNullOrEmptyP is string.IsNullOrEmpty for a nullable string.
func IsNullOrEmptyP(p *string) bool { return p == nil || *p == "" }

// IsNullOrWhiteSpaceP is string.IsNullOrWhiteSpace for a nullable string.
func IsNullOrWhiteSpaceP(p *string) bool { return p == nil || IsNullOrWhiteSpace(*p) }

// EqualsIgnoreCase is string.Equals(a, b, StringComparison.OrdinalIgnoreCase).
func EqualsIgnoreCase(a, b string) bool { return dotnet.EqualsIgnoreCase(a, b) }

// HasPrefixIgnoreCase is StartsWith(prefix, StringComparison.OrdinalIgnoreCase).
func HasPrefixIgnoreCase(s, prefix string) bool {
	rs, rp := []rune(s), []rune(prefix)
	if len(rp) > len(rs) {
		return false
	}
	return EqualsIgnoreCase(string(rs[:len(rp)]), prefix)
}

// ContainsIgnoreCase is Contains(sub, StringComparison.OrdinalIgnoreCase).
func ContainsIgnoreCase(s, sub string) bool {
	return strings.Contains(UpperInvariant(s), UpperInvariant(sub))
}

// UpperInvariant / LowerInvariant are ToUpperInvariant / ToLowerInvariant (simple mappings).
func UpperInvariant(s string) string { return strings.Map(dotnet.UpperRune, s) }
func LowerInvariant(s string) string { return strings.Map(dotnet.LowerRune, s) }
