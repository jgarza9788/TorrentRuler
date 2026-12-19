package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/logx"
	"github.com/jgarza9788/torrentruler/internal/snapshot"
	"github.com/jgarza9788/torrentruler/internal/sources"
	"github.com/jgarza9788/torrentruler/internal/store"
)

// SecretProtector is ISecretProtector.
type SecretProtector interface {
	Protect(plaintext string) (string, error)
	Unprotect(protected string) (string, error)
}

// RuleDraft is the editable fields of a rule as posted from the editor form.
type RuleDraft struct {
	ConditionTreeJSON string
	UseAdvancedSQL    bool
	AdvancedSQL       *string
	ActionsJSON       string
	TargetInstanceIDs []int
}

// PreviewActionLine is one action's would-happen tally from a dry run.
type PreviewActionLine struct {
	Description     string
	WouldChange     int
	AlreadyMatching int
	Failed          int
}

// RulePreview is the result of a dry run.
type RulePreview struct {
	Ok                 bool
	MatchedCount       int
	TorrentsInSnapshot int
	Actions            []PreviewActionLine
	SampleMatches      []PreviewTorrent
	Error              *string
	Query              *AdvancedSQLPreview
}

// RuleSampleSize is RulePreview.SampleSize.
const RuleSampleSize = 50

func rulePreviewFailure(msg string) *RulePreview {
	return &RulePreview{Actions: []PreviewActionLine{}, SampleMatches: []PreviewTorrent{}, Error: &msg}
}

// maxStaleAge: a real run won't act on cached data from a failed refresh older than this.
const maxStaleAge = 24 * time.Hour

// RuleRunner is TorrentRuler.Engine.RuleRunner.
type RuleRunner struct {
	Store     *store.Store
	Protector SecretProtector
	Refresh   *sources.RefreshCoordinator
	Cache     *sources.SourceDataCache
	Storage   *sources.StorageUsageService
	Executor  *ActionExecutor
	log       *logx.Logger
}

func NewRuleRunner(st *store.Store, p SecretProtector, rc *sources.RefreshCoordinator, cache *sources.SourceDataCache,
	storage *sources.StorageUsageService, exec *ActionExecutor) *RuleRunner {
	return &RuleRunner{Store: st, Protector: p, Refresh: rc, Cache: cache, Storage: storage, Executor: exec,
		log: logx.Get("TorrentRuler.Engine.RuleRunner")}
}

// Run is RunAsync: refresh, rebuild the snapshot, evaluate, apply actions and persist a
// RunRecord. Failures inside the run are recorded on the RunRecord; an error is returned only
// where the C# method itself throws (settings missing, save failing).
func (r *RuleRunner) Run(ctx context.Context, ruleID int) error {
	startedAt := dotnet.UtcNow()
	rule, err := r.Store.RuleByID(ctx, ruleID)
	if err != nil {
		return err
	}
	if rule == nil {
		r.log.Warn(nil, "Rule {RuleId} no longer exists; skipping run", ruleID)
		return nil
	}
	orig := *rule
	settings, err := r.Store.Settings(ctx)
	if err != nil {
		return err
	}
	run := &domain.RunRecord{RuleID: ruleID, StartedAt: startedAt, WasDryRun: settings.GlobalDryRun || rule.DryRun}

	if settings.GlobalKillSwitch {
		run.Outcome = domain.RunSkipped
		msg := "Global kill switch is enabled."
		run.ErrorMessage = &msg
	} else if err := r.runCore(ctx, rule, &settings, run); err != nil {
		r.log.Error(err, "Rule {RuleId} run failed", ruleID)
		run.Outcome = domain.RunFailed
		msg := exceptionMessage(err)
		run.ErrorMessage = &msg
	}

	finished := dotnet.UtcNow()
	run.FinishedAt = &finished
	rule.LastRunAt = &finished
	w := r.Store.Begin()
	// EF orders the Rules UPDATE before the RunRecords INSERT.
	w.UpdateRule(&orig, rule)
	w.InsertRun(run)
	return w.Save(ctx)
}

// exceptionMessage is Exception.Message, mapping Go context errors to their .NET counterpart.
func exceptionMessage(err error) string {
	if err == context.Canceled || err == context.DeadlineExceeded {
		return dotnet.OperationCanceledMsg
	}
	return err.Error()
}

func (r *RuleRunner) runCore(ctx context.Context, rule *domain.Rule, settings *domain.AppSettings, run *domain.RunRecord) error {
	b, err := r.buildSnapshot(ctx, true)
	if err != nil {
		return err
	}
	defer b.snap.Close()

	targets, _, err := domain.ParseIntList(rule.TargetInstanceIDsJSON)
	if err != nil {
		return err
	}
	matches, err := r.evaluate(ctx, b.snap, b.resolution, rule.ConditionTreeJSON, rule.UseAdvancedSQL, rule.AdvancedSQL, targets)
	if err != nil {
		return err
	}
	run.MatchedCount = len(matches)

	actions, _, err := domain.ParseActions(rule.ActionsJSON)
	if err != nil {
		return err
	}
	byID, err := r.connectionsByID(b.instances)
	if err != nil {
		return err
	}
	summary, err := r.Executor.Execute(ctx, actions, byID, matches, settings.GlobalDryRun || rule.DryRun)
	if err != nil {
		return err
	}
	run.ActionsExecutedCount = summary.AppliedCount()
	run.ActionsSkippedCount = summary.SkippedCount() + summary.DryRunCount()
	run.ActionsFailedCount = summary.FailedCount()
	if summary.FailedCount() > 0 {
		run.Outcome = domain.RunPartialFailure
	} else {
		run.Outcome = domain.RunSuccess
	}
	details := SerializeResults(summary.Results)
	run.DetailsJSON = &details
	return nil
}

// DryRun is DryRunAsync: never fails; errors come back on RulePreview.Error.
func (r *RuleRunner) DryRun(ctx context.Context, draft RuleDraft) *RulePreview {
	p, err := r.dryRun(ctx, draft)
	if err != nil {
		r.log.Warn(err, "Rule dry-run failed")
		return rulePreviewFailure(exceptionMessage(err))
	}
	return p
}

func (r *RuleRunner) dryRun(ctx context.Context, draft RuleDraft) (*RulePreview, error) {
	b, err := r.buildSnapshot(ctx, false)
	if err != nil {
		return nil, err
	}
	defer b.snap.Close()
	matches, err := r.evaluate(ctx, b.snap, b.resolution, draft.ConditionTreeJSON, draft.UseAdvancedSQL, draft.AdvancedSQL, draft.TargetInstanceIDs)
	if err != nil {
		return nil, err
	}
	actions, _, err := domain.ParseActions(draft.ActionsJSON)
	if err != nil {
		return nil, err
	}
	byID, err := r.connectionsByID(b.instances)
	if err != nil {
		return nil, err
	}
	// dryRun: true -> no writes; the executor still reads current state.
	summary, err := r.Executor.Execute(ctx, actions, byID, matches, true)
	if err != nil {
		return nil, err
	}

	lines := []PreviewActionLine{}
	seen := map[string]bool{}
	for _, a := range actions {
		if a == nil {
			return nil, dotnet.NullReference()
		}
		name := a.TypeName()
		if seen[name] {
			continue
		}
		seen[name] = true
		var def domain.ActionDefinition
		for _, x := range actions {
			if x == nil {
				return nil, dotnet.NullReference()
			}
			if x.TypeName() == name {
				def = x
				break
			}
		}
		line := PreviewActionLine{}
		for _, res := range summary.Results {
			if res.ActionType != name {
				continue
			}
			switch res.Outcome {
			case OutcomeDryRun:
				line.WouldChange++
			case OutcomeSkippedAlreadyMatching:
				line.AlreadyMatching++
			case OutcomeFailed:
				line.Failed++
			}
		}
		desc, err := DescribeAction(def)
		if err != nil {
			return nil, err
		}
		line.Description = desc
		lines = append(lines, line)
	}

	samples, err := DescribeMatches(b.snap, matches, RuleSampleSize)
	if err != nil {
		return nil, err
	}
	p := &RulePreview{Ok: true, MatchedCount: len(matches), TorrentsInSnapshot: b.torrentCount, Actions: lines, SampleMatches: samples}
	if draft.UseAdvancedSQL && !domain.IsNullOrWhiteSpaceP(draft.AdvancedSQL) {
		q, err := PreviewAdvancedSQL(ctx, b.snap, *draft.AdvancedSQL, b.resolution)
		if err != nil {
			return nil, err
		}
		p.Query = q
	}
	return p, nil
}

// BuildSandboxSnapshot builds a fresh snapshot from cached source data (refreshing stale
// sources first). The caller closes it.
func (r *RuleRunner) BuildSandboxSnapshot(ctx context.Context) (*snapshot.Database, error) {
	b, err := r.buildSnapshot(ctx, false)
	if err != nil {
		return nil, err
	}
	return b.snap, nil
}

type built struct {
	instances    []*domain.Instance
	resolution   *FieldResolutionContext
	snap         *snapshot.Database
	torrentCount int
}

func (r *RuleRunner) buildSnapshot(ctx context.Context, failOnMissingSource bool) (*built, error) {
	instances, err := r.Store.EnabledInstances(ctx)
	if err != nil {
		return nil, err
	}
	conns := make([]domain.SourceConnectionInfo, 0, len(instances))
	for _, i := range instances {
		c, err := r.toConnectionInfo(i)
		if err != nil {
			return nil, err
		}
		conns = append(conns, *c)
	}

	refresh := r.Refresh.Refresh(ctx, conns, false)

	// A source that failed to refresh and has nothing cached would look like "no data", so a
	// rule such as play_count = 0 would match every torrent. For real runs, stop instead.
	if failOnMissingSource {
		var missing []string
		for _, res := range refresh.Results {
			if res.Success {
				continue
			}
			if _, ok := r.Cache.TryGetAnyMaxAge(res.InstanceID, maxStaleAge); ok {
				continue
			}
			e := "unknown error"
			if res.Error != nil {
				e = *res.Error
			}
			missing = append(missing, res.InstanceName+" ("+e+")")
		}
		if len(missing) > 0 {
			return nil, dotnet.InvalidOperation("Run skipped: no data available from " + strings.Join(missing, ", "))
		}
	}

	mappings, err := r.Store.EnabledPathMappings(ctx)
	if err != nil {
		return nil, err
	}
	paths, err := r.Store.EnabledStoragePaths(ctx)
	if err != nil {
		return nil, err
	}

	snap, err := snapshot.New()
	if err != nil {
		return nil, err
	}
	in := snapshot.Input{}
	for _, m := range mappings {
		in.PathMappingRules = append(in.PathMappingRules, *m)
	}
	for _, p := range paths {
		in.StoragePaths = append(in.StoragePaths, r.Storage.GetUsage(p))
	}
	for _, c := range conns {
		if cached, ok := r.Cache.TryGetAny(c.InstanceID); ok && cached != nil {
			in.Torrents = append(in.Torrents, cached.Torrents...)
			in.MediaItems = append(in.MediaItems, cached.MediaItems...)
			in.WatchHistory = append(in.WatchHistory, cached.WatchHistory...)
		}
	}
	if err := snap.Rebuild(in); err != nil {
		snap.Close()
		return nil, err
	}
	return &built{instances: instances, resolution: ResolutionFromConfig(instances, paths), snap: snap, torrentCount: len(in.Torrents)}, nil
}

// ResolutionFromConfig is FieldContextProvider.From.
func ResolutionFromConfig(instances []*domain.Instance, paths []*domain.StoragePathConfig) *FieldResolutionContext {
	refs := make([]InstanceRef, 0, len(instances))
	for _, i := range instances {
		refs = append(refs, InstanceRef{ID: i.ID, Name: i.Name, Type: i.SourceType})
	}
	names := make([]string, 0, len(paths))
	for _, p := range paths {
		names = append(names, p.Name)
	}
	return ResolutionFor(refs, names)
}

// FieldContext is FieldContextProvider.GetAsync: every configured instance and storage path.
func FieldContext(ctx context.Context, st *store.Store) (*FieldResolutionContext, error) {
	instances, err := st.InstanceRefs(ctx)
	if err != nil {
		return nil, err
	}
	names, err := st.StoragePathNames(ctx, false)
	if err != nil {
		return nil, err
	}
	refs := make([]InstanceRef, 0, len(instances))
	for _, i := range instances {
		refs = append(refs, InstanceRef{ID: i.ID, Name: i.Name, Type: i.SourceType})
	}
	return ResolutionFor(refs, names), nil
}

func (r *RuleRunner) evaluate(ctx context.Context, snap *snapshot.Database, res *FieldResolutionContext, conditionJSON string,
	useAdvanced bool, advanced *string, targets []int) ([]MatchedTorrent, error) {
	if useAdvanced && !domain.IsNullOrWhiteSpaceP(advanced) {
		v, err := ValidateAdvancedSQL(snap, *advanced, res)
		if err != nil {
			return nil, err
		}
		if !v.IsValid {
			return nil, dotnet.InvalidOperation("Advanced SQL is invalid: " + v.ErrorMessage)
		}
		matches, err := ExecuteAdvancedSQL(ctx, snap, v.CompiledSQL, DefaultSQLTimeout)
		if err != nil {
			return nil, err
		}
		if len(targets) == 0 {
			return matches, nil
		}
		out := []MatchedTorrent{}
		for _, m := range matches {
			for _, t := range targets {
				if t == m.InstanceID {
					out = append(out, m)
					break
				}
			}
		}
		return out, nil
	}
	tree, err := domain.ParseConditionNode(conditionJSON)
	if err != nil {
		return nil, err
	}
	if tree == nil {
		return nil, dotnet.InvalidOperation("Rule has no condition tree.")
	}
	var t []int
	if len(targets) > 0 {
		t = targets
	}
	q, err := Compile(tree, res, t)
	if err != nil {
		return nil, err
	}
	return ExecuteCompiled(ctx, snap, q)
}

// DescribeAction is RuleRunner.DescribeAction (string.Join of null Tags throws
// ArgumentNullException("values")).
func DescribeAction(a domain.ActionDefinition) (string, error) {
	join := func(tags []*string, isNil bool) (string, error) {
		if isNil {
			return "", dotnet.ArgumentNull("values")
		}
		parts := make([]string, len(tags))
		for i, t := range tags {
			parts[i] = domain.Str(t)
		}
		return strings.Join(parts, ", "), nil
	}
	switch a := a.(type) {
	case *domain.AddTagsAction:
		s, err := join(a.Tags, a.Tags == nil)
		return "Add tag(s): " + s, err
	case *domain.RemoveTagsAction:
		s, err := join(a.Tags, a.Tags == nil)
		return "Remove tag(s): " + s, err
	case *domain.SetCategoryAction:
		return "Set category: " + domain.Str(a.Category), nil
	case *domain.MoveAction:
		return "Move to: " + domain.Str(a.DestinationPath), nil
	case *domain.SetUploadLimitAction:
		return fmt.Sprintf("Set upload limit: %d B/s", a.LimitBytesPerSec), nil
	case *domain.SetDownloadLimitAction:
		return fmt.Sprintf("Set download limit: %d B/s", a.LimitBytesPerSec), nil
	case *domain.StartTorrentAction:
		return "Start torrent", nil
	case *domain.StopTorrentAction:
		return "Stop torrent", nil
	case *domain.ExportTorrentAction:
		s := "Export .torrent to: " + domain.Str(a.DestinationPath)
		if a.Layout == domain.LayoutPerCategory {
			s += " (per-category folders)"
		}
		return s, nil
	}
	return a.TypeName(), nil
}

func (r *RuleRunner) connectionsByID(instances []*domain.Instance) (map[int]*domain.SourceConnectionInfo, error) {
	m := make(map[int]*domain.SourceConnectionInfo, len(instances))
	for _, i := range instances {
		c, err := r.toConnectionInfo(i)
		if err != nil {
			return nil, err
		}
		m[i.ID] = c
	}
	return m, nil
}

func (r *RuleRunner) toConnectionInfo(i *domain.Instance) (*domain.SourceConnectionInfo, error) {
	return ToConnectionInfo(i, r.Protector)
}

// ToConnectionInfo decrypts an instance's stored secrets into connection details.
func ToConnectionInfo(i *domain.Instance, p SecretProtector) (*domain.SourceConnectionInfo, error) {
	c := &domain.SourceConnectionInfo{InstanceID: i.ID, InstanceName: i.Name, SourceType: i.SourceType, BaseURL: i.BaseURL,
		Username: i.Username, TimeoutSeconds: i.TimeoutSeconds, VerifySSL: i.VerifySsl, ExtraConfigJSON: i.ExtraConfigJSON}
	if i.ApiKeyProtected != nil {
		v, err := p.Unprotect(*i.ApiKeyProtected)
		if err != nil {
			return nil, err
		}
		c.APIKey = &v
	}
	if i.PasswordProtected != nil {
		v, err := p.Unprotect(*i.PasswordProtected)
		if err != nil {
			return nil, err
		}
		c.Password = &v
	}
	return c, nil
}
