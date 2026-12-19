package engine

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jgarza9788/torrentruler/internal/cron"
	"github.com/jgarza9788/torrentruler/internal/crondesc"
	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/logx"
	"github.com/jgarza9788/torrentruler/internal/store"
	"github.com/jgarza9788/torrentruler/internal/tzinfo"
)

// MinimumScheduleInterval is CronValidator.MinimumInterval.
const MinimumScheduleInterval = 5 * time.Minute

// CronValidationResult is CronValidationResult.
type CronValidationResult struct {
	IsValid      bool
	ErrorMessage *string
}

func cronFailure(msg string) CronValidationResult { return CronValidationResult{false, &msg} }

// ValidateCron is CronValidator.Validate. A nil pointer models a null
// string. err is an exception escaping from the occurrence search, which
// .NET does not catch there either.
func ValidateCron(expr, timeZoneID *string) (CronValidationResult, error) {
	return validateCronAt(expr, timeZoneID, dotnet.Ticks(dotnet.UtcNow()))
}

func validateCronAt(expr, timeZoneID *string, nowTicks int64) (CronValidationResult, error) {
	if expr == nil {
		return cronFailure("Invalid cron expression: Value cannot be null. (Parameter 'expression')"), nil
	}
	parsed, err := cron.Parse(*expr)
	if err != nil {
		return cronFailure("Invalid cron expression: " + err.Error()), nil
	}
	tzid := ""
	if timeZoneID != nil {
		tzid = *timeZoneID
	}
	tz, err := tzinfo.FindSystemTimeZoneById(tzid, timeZoneID == nil)
	if err != nil {
		return cronFailure("Unknown timezone '" + tzid + "'."), nil
	}
	occ, err := NextOccurrences(parsed, tz, nowTicks, 3)
	if err != nil {
		return CronValidationResult{}, err
	}
	min := int64(MinimumScheduleInterval / 100)
	for i := 1; i < len(occ); i++ {
		gap := occ[i] - occ[i-1]
		if gap < min {
			return cronFailure("This schedule fires more often than the 5-minute minimum " +
				"(two consecutive runs would be " + formatZeroHash(float64(gap)/float64(tzinfo.TicksPerMinute)) + " minutes apart)."), nil
		}
	}
	return CronValidationResult{IsValid: true}, nil
}

// NextOccurrences is CronValidator.GetNextOccurrences: UTC ticks of the next
// count occurrences after fromUtcTicks.
func NextOccurrences(c *cron.Expression, tz *tzinfo.TimeZone, fromUtcTicks int64, count int) ([]int64, error) {
	var out []int64
	cur := fromUtcTicks
	for i := 0; i < count; i++ {
		next, ok, err := c.NextOccurrence(cur, tz)
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		out = append(out, next)
		cur = next
	}
	return out, nil
}

// formatZeroHash is double.ToString("0.#") under the invariant culture:
// the value is taken to 15 significant digits, then rounded half away from
// zero to one decimal place.
func formatZeroHash(v float64) string { return dotnet.FormatFixed(v, 0, 1) }

// DescribeCron is CronDescriptionService.Describe.
func DescribeCron(expr *string) string {
	s := ""
	if expr != nil {
		s = *expr
	}
	d, err := crondesc.GetDescription(s, expr == nil)
	if err != nil {
		return "(unable to describe: " + err.Error() + ")"
	}
	return d
}

// SchedulePreset is one CommonSchedulePresets entry.
type SchedulePreset struct{ Label, CronExpression string }

// CommonSchedulePresets is CommonSchedulePresets.Presets.
var CommonSchedulePresets = []SchedulePreset{
	{"Every 15 minutes", "*/15 * * * *"},
	{"Every 30 minutes", "*/30 * * * *"},
	{"Hourly", "0 * * * *"},
	{"Every 6 hours", "0 */6 * * *"},
	{"Daily at 3:00 AM", "0 3 * * *"},
	{"Weekly on Sunday at 3:00 AM", "0 3 * * 0"},
}

// RuleRunGate is RuleRunGate: overlap protection per rule.
type RuleRunGate struct {
	mu       sync.Mutex
	inFlight map[int]struct{}
}

func NewRuleRunGate() *RuleRunGate { return &RuleRunGate{inFlight: map[int]struct{}{}} }

func (g *RuleRunGate) TryEnter(ruleID int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.inFlight[ruleID]; ok {
		return false
	}
	g.inFlight[ruleID] = struct{}{}
	return true
}

func (g *RuleRunGate) Exit(ruleID int) {
	g.mu.Lock()
	delete(g.inFlight, ruleID)
	g.mu.Unlock()
}

func (g *RuleRunGate) IsInFlight(ruleID int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, ok := g.inFlight[ruleID]
	return ok
}

// nextOccurrenceForRule is RuleSchedulerService.NextOccurrence; ok=false is
// null.
func nextOccurrenceForRule(rule *domain.Rule, nowTicks int64) (int64, bool, error) {
	v, err := ValidateCron(&rule.CronExpression, &rule.TimeZoneID)
	if err != nil {
		return 0, false, err
	}
	if !v.IsValid {
		return 0, false, nil
	}
	c, err := cron.Parse(rule.CronExpression)
	if err != nil {
		return 0, false, nil
	}
	tz, err := tzinfo.FindSystemTimeZoneById(rule.TimeZoneID, false)
	if err != nil {
		return 0, false, nil
	}
	var last int64
	if rule.LastRunAt != nil {
		last = dotnet.Ticks(*rule.LastRunAt)
	} else {
		last = nowTicks - tzinfo.TicksPerMinute
	}
	next, ok, err := c.NextOccurrence(last, tz)
	if err != nil || !ok {
		return 0, false, err
	}
	return next, true, nil
}

// IsRuleDue is RuleSchedulerService.IsDue.
func IsRuleDue(rule *domain.Rule, now time.Time) (bool, error) {
	nowTicks := dotnet.Ticks(now)
	next, ok, err := nextOccurrenceForRule(rule, nowTicks)
	if err != nil {
		return false, err
	}
	return ok && next <= nowTicks, nil
}

// NextRunAt is RuleSchedulerService.NextRunAt; nil when the schedule is
// invalid.
func NextRunAt(rule *domain.Rule, now time.Time) (*time.Time, error) {
	nowTicks := dotnet.Ticks(now)
	next, ok, err := nextOccurrenceForRule(rule, nowTicks)
	if err != nil || !ok {
		return nil, err
	}
	if next < nowTicks {
		next = nowTicks
	}
	t := TicksToTime(next)
	return &t, nil
}

// TicksToTime converts UTC ticks to a UTC time.Time.
func TicksToTime(ticks int64) time.Time {
	const unixEpochTicks = 621355968000000000
	d := ticks - unixEpochTicks
	return time.Unix(d/tzinfo.TicksPerSecond, (d%tzinfo.TicksPerSecond)*100).UTC()
}

// RunnerFactory makes the scoped IRuleRunner for one background run.
type RunnerFactory func() interface {
	Run(ctx context.Context, ruleID int) error
}

// RuleScheduler is RuleSchedulerService.
type RuleScheduler struct {
	Store     *store.Store
	Gate      *RuleRunGate
	NewRunner RunnerFactory
	log       *logx.Logger

	PollInterval time.Duration
	StartupDelay time.Duration
	wg           sync.WaitGroup
}

func NewRuleScheduler(st *store.Store, gate *RuleRunGate, newRunner RunnerFactory) *RuleScheduler {
	return &RuleScheduler{
		Store: st, Gate: gate, NewRunner: newRunner,
		log:          logx.Get("TorrentRuler.Engine.Scheduling.RuleSchedulerService"),
		PollInterval: 30 * time.Second,
		StartupDelay: 45 * time.Second,
	}
}

// Run is ExecuteAsync; it returns when ctx is cancelled.
func (s *RuleScheduler) Run(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(s.StartupDelay):
	}
	ticker := time.NewTicker(s.PollInterval)
	defer ticker.Stop()
	for {
		if err := s.tick(ctx); err != nil {
			s.log.Error(err, "Scheduler tick failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Wait blocks until background rule runs started by the scheduler finish.
func (s *RuleScheduler) Wait() { s.wg.Wait() }

func (s *RuleScheduler) tick(ctx context.Context) error {
	settings, err := s.Store.Settings(ctx)
	if err != nil {
		return err
	}
	if settings.GlobalKillSwitch {
		return nil
	}
	rules, err := s.Store.EnabledRules(ctx)
	if err != nil {
		return err
	}
	now := dotnet.UtcNow()
	for _, rule := range rules {
		due, err := IsRuleDue(rule, now)
		if err != nil {
			return err
		}
		if !due {
			continue
		}
		if !s.Gate.TryEnter(rule.ID) {
			s.log.Debug("Rule {RuleId} is still running from a previous tick; skipping", rule.ID)
			continue
		}
		s.wg.Add(1)
		go s.runInBackground(ctx, rule.ID)
	}
	return nil
}

func (s *RuleScheduler) runInBackground(ctx context.Context, ruleID int) {
	defer s.wg.Done()
	defer s.Gate.Exit(ruleID)
	if err := s.NewRunner().Run(ctx, ruleID); err != nil {
		s.log.Error(err, "Rule {RuleId} run threw unexpectedly", ruleID)
	}
}

// ScheduleNextRuns is the Rules editor's preview list: the next count occurrences of a valid
// expression after fromUtcTicks, each as "ddd yyyy-MM-dd HH:mm" in the schedule's timezone.
func ScheduleNextRuns(expr, timeZoneID string, fromUtcTicks int64, count int) ([]string, error) {
	c, err := cron.Parse(expr)
	if err != nil {
		return nil, err
	}
	tz, err := tzinfo.FindSystemTimeZoneById(timeZoneID, false)
	if err != nil {
		return nil, err
	}
	occ, err := NextOccurrences(c, tz, fromUtcTicks, count)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, u := range occ {
		local, err := tzinfo.ConvertTime(tzinfo.DateTimeOffset{Ticks: u}, tz)
		if err != nil {
			return nil, err
		}
		out = append(out, formatClockTicks(local.Ticks))
	}
	return out, nil
}

var shortDayNames = []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}

// formatClockTicks formats clock ticks as "ddd yyyy-MM-dd HH:mm" (invariant culture).
func formatClockTicks(t int64) string {
	days := t / tzinfo.TicksPerDay
	rem := t % tzinfo.TicksPerDay
	d := time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, int(days))
	h := rem / tzinfo.TicksPerHour
	m := rem % tzinfo.TicksPerHour / tzinfo.TicksPerMinute
	return fmt.Sprintf("%s %04d-%02d-%02d %02d:%02d", shortDayNames[(days+1)%7], d.Year(), int(d.Month()), d.Day(), h, m)
}
