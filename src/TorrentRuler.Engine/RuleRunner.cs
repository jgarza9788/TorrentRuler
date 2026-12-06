using System.Text.Json;
using Microsoft.EntityFrameworkCore;
using Microsoft.Extensions.Logging;
using TorrentRuler.Core.Domain;
using TorrentRuler.Core.Domain.Actions;
using TorrentRuler.Core.Domain.Conditions;
using TorrentRuler.Core.Domain.SourceData;
using TorrentRuler.Engine.Actions;
using TorrentRuler.Engine.Conditions;
using TorrentRuler.Engine.Conditions.AdvancedSql;
using TorrentRuler.Infrastructure.Persistence;
using TorrentRuler.Infrastructure.Security;
using TorrentRuler.Snapshot;
using TorrentRuler.Sources.Cache;
using TorrentRuler.Sources.Coordination;
using TorrentRuler.Sources.Storage;

namespace TorrentRuler.Engine;

/// <summary>
/// One rule's full run: refresh -> rebuild snapshot -> compile+run condition -> apply
/// actions -> persist a RunRecord. Every enabled instance is refreshed on every run
/// (relying on TorrentRuler.Sources' per-source TTL cache to make that cheap when another
/// rule just refreshed the same instance) -- a future phase could narrow this to only
/// the datasets a given rule's condition actually references.
/// </summary>
public class RuleRunner(
    AppDbContext db,
    ISecretProtector secretProtector,
    ISourceRefreshCoordinator refreshCoordinator,
    ISourceDataCache sourceCache,
    IStorageUsageService storageUsageService,
    ConditionSqlCompiler conditionCompiler,
    AdvancedSqlExecutor advancedSqlExecutor,
    IActionExecutor actionExecutor,
    ILogger<RuleRunner> logger) : IRuleRunner
{
    public async Task RunAsync(int ruleId, CancellationToken ct = default)
    {
        var startedAt = DateTimeOffset.UtcNow;
        var rule = await db.Rules.SingleOrDefaultAsync(r => r.Id == ruleId, ct);
        if (rule is null)
        {
            logger.LogWarning("Rule {RuleId} no longer exists; skipping run", ruleId);
            return;
        }

        var settings = await db.AppSettings.AsNoTracking().SingleAsync(s => s.Id == 1, ct);
        var run = new RunRecord
        {
            RuleId = ruleId,
            StartedAt = startedAt,
            WasDryRun = settings.GlobalDryRun || rule.DryRun
        };

        try
        {
            if (settings.GlobalKillSwitch)
            {
                run.Outcome = RunOutcome.Skipped;
                run.ErrorMessage = "Global kill switch is enabled.";
            }
            else
            {
                await RunCoreAsync(rule, settings, run, ct);
            }
        }
        catch (Exception ex)
        {
            logger.LogError(ex, "Rule {RuleId} run failed", ruleId);
            run.Outcome = RunOutcome.Failed;
            run.ErrorMessage = ex.Message;
        }

        run.FinishedAt = DateTimeOffset.UtcNow;
        db.RunRecords.Add(run);
        rule.LastRunAt = run.FinishedAt;
        await db.SaveChangesAsync(ct);
    }

    private async Task RunCoreAsync(Rule rule, AppSettings settings, RunRecord run, CancellationToken ct)
    {
        var (instances, resolution, snapshot, _) = await BuildSnapshotAsync(ct, failOnMissingSource: true);
        using (snapshot)
        {
            var targetInstanceIds = JsonSerializer.Deserialize<List<int>>(rule.TargetInstanceIdsJson) ?? [];
            var matches = await EvaluateAsync(
                snapshot, resolution, rule.ConditionTreeJson, rule.UseAdvancedSql, rule.AdvancedSql, targetInstanceIds, ct);

            run.MatchedCount = matches.Count;

            var actionDefinitions = JsonSerializer.Deserialize<List<ActionDefinition>>(rule.ActionsJson) ?? [];
            var instancesById = instances.ToDictionary(i => i.Id, ToConnectionInfo);
            var effectiveDryRun = settings.GlobalDryRun || rule.DryRun;

            var summary = await actionExecutor.ExecuteAsync(actionDefinitions, instancesById, matches, effectiveDryRun, ct);

            run.ActionsExecutedCount = summary.AppliedCount;
            run.ActionsSkippedCount = summary.SkippedCount + summary.DryRunCount;
            run.ActionsFailedCount = summary.FailedCount;
            run.Outcome = summary.FailedCount > 0 ? RunOutcome.PartialFailure : RunOutcome.Success;
            run.DetailsJson = JsonSerializer.Serialize(summary.Results);
        }
    }

    public async Task<RulePreview> DryRunAsync(RuleDraft draft, CancellationToken ct = default)
    {
        try
        {
            var (instances, resolution, snapshot, torrentCount) = await BuildSnapshotAsync(ct);
            using (snapshot)
            {
                var matches = await EvaluateAsync(
                    snapshot, resolution, draft.ConditionTreeJson, draft.UseAdvancedSql, draft.AdvancedSql, draft.TargetInstanceIds, ct);

                var actionDefinitions = JsonSerializer.Deserialize<List<ActionDefinition>>(draft.ActionsJson) ?? [];
                var instancesById = instances.ToDictionary(i => i.Id, ToConnectionInfo);

                // dryRun: true -> no writes; ActionExecutor still reads current state so the
                // "already matches" vs "would change" split is accurate.
                var summary = await actionExecutor.ExecuteAsync(actionDefinitions, instancesById, matches, dryRun: true, ct);

                var lines = actionDefinitions
                    .Select(a => a.GetType().Name)
                    .Distinct()
                    .Select(typeName =>
                    {
                        var forType = summary.Results.Where(r => r.ActionType == typeName).ToList();
                        var def = actionDefinitions.First(a => a.GetType().Name == typeName);
                        return new PreviewActionLine(
                            DescribeAction(def),
                            forType.Count(r => r.Outcome == ActionOutcome.DryRun),
                            forType.Count(r => r.Outcome == ActionOutcome.SkippedAlreadyMatching),
                            forType.Count(r => r.Outcome == ActionOutcome.Failed));
                    })
                    .ToList();

                return new RulePreview(
                    Ok: true,
                    MatchedCount: matches.Count,
                    TorrentsInSnapshot: torrentCount,
                    Actions: lines,
                    SampleMatches: PreviewTorrentLookup.Describe(snapshot, matches, RulePreview.SampleSize),
                    Error: null,
                    Query: draft.UseAdvancedSql && !string.IsNullOrWhiteSpace(draft.AdvancedSql)
                        ? await advancedSqlExecutor.PreviewAsync(snapshot, draft.AdvancedSql, resolution, ct)
                        : null);
            }
        }
        catch (Exception ex)
        {
            logger.LogWarning(ex, "Rule dry-run failed");
            return RulePreview.Failure(ex.Message);
        }
    }

    public async Task<SnapshotDatabase> BuildSandboxSnapshotAsync(CancellationToken ct = default) =>
        (await BuildSnapshotAsync(ct)).Snapshot;

    /// <summary>A real run won't act on cached data from a failed refresh once it is older than this.</summary>
    private static readonly TimeSpan MaxStaleAge = TimeSpan.FromHours(24);

    private async Task<(List<Instance> Instances, FieldResolutionContext Resolution, SnapshotDatabase Snapshot, int TorrentCount)> BuildSnapshotAsync(CancellationToken ct, bool failOnMissingSource = false)
    {
        var instances = await db.Instances.Where(i => i.Enabled).ToListAsync(ct);
        var connections = instances.Select(ToConnectionInfo).ToList();

        var refresh = await refreshCoordinator.RefreshAsync(connections, forceRefresh: false, ct);

        // A source that failed to refresh and has nothing cached would look like "no data", so a
        // rule such as play_count = 0 would match every torrent. For real runs, stop instead.
        if (failOnMissingSource)
        {
            var missing = refresh.Results
                .Where(r => !r.Success && !sourceCache.TryGetAny(r.InstanceId, MaxStaleAge, out _))
                .Select(r => $"{r.InstanceName} ({r.Error ?? "unknown error"})")
                .ToList();
            if (missing.Count > 0)
            {
                throw new InvalidOperationException("Run skipped: no data available from " + string.Join(", ", missing));
            }
        }

        var pathMappingRules = await db.PathMappingRules.AsNoTracking().Where(r => r.Enabled).ToListAsync(ct);
        var storagePaths = await db.StoragePaths.AsNoTracking().Where(s => s.Enabled).ToListAsync(ct);

        var snapshot = new SnapshotDatabase();
        var input = new SnapshotInput
        {
            PathMappingRules = pathMappingRules,
            StoragePaths = storagePaths.Select(storageUsageService.GetUsage).ToList()
        };

        foreach (var connection in connections)
        {
            if (sourceCache.TryGetAny(connection.InstanceId, out var cached) && cached is not null)
            {
                input.Torrents.AddRange(cached.Torrents);
                input.MediaItems.AddRange(cached.MediaItems);
                input.WatchHistory.AddRange(cached.WatchHistory);
            }
        }

        snapshot.Rebuild(input);

        // Field keys are validated against what is actually configured, so a rule naming an
        // instance that has since been renamed or removed fails with a message that names the
        // real ones instead of quietly matching nothing.
        var resolution = FieldContextProvider.From(instances, storagePaths);
        return (instances, resolution, snapshot, input.Torrents.Count);
    }

    private async Task<List<MatchedTorrent>> EvaluateAsync(
        SnapshotDatabase snapshot,
        FieldResolutionContext resolution,
        string conditionTreeJson,
        bool useAdvancedSql,
        string? advancedSql,
        IReadOnlyList<int> targetInstanceIds,
        CancellationToken ct)
    {
        if (useAdvancedSql && !string.IsNullOrWhiteSpace(advancedSql))
        {
            var validation = advancedSqlExecutor.Validate(snapshot, advancedSql, resolution);
            if (!validation.IsValid)
            {
                throw new InvalidOperationException($"Advanced SQL is invalid: {validation.ErrorMessage}");
            }

            var matches = await advancedSqlExecutor.ExecuteAsync(snapshot, validation.CompiledSql!, ct: ct);
            return targetInstanceIds.Count > 0
                ? matches.Where(m => targetInstanceIds.Contains(m.InstanceId)).ToList()
                : matches;
        }

        var tree = JsonSerializer.Deserialize<ConditionNode>(conditionTreeJson)
            ?? throw new InvalidOperationException("Rule has no condition tree.");
        var compiled = conditionCompiler.Compile(tree, resolution, targetInstanceIds.Count > 0 ? targetInstanceIds : null);
        return await conditionCompiler.ExecuteAsync(snapshot, compiled, ct);
    }

    private static string DescribeAction(ActionDefinition action) => action switch
    {
        AddTagsAction a => $"Add tag(s): {string.Join(", ", a.Tags)}",
        RemoveTagsAction a => $"Remove tag(s): {string.Join(", ", a.Tags)}",
        SetCategoryAction a => $"Set category: {a.Category}",
        MoveAction a => $"Move to: {a.DestinationPath}",
        SetUploadLimitAction a => $"Set upload limit: {a.LimitBytesPerSec} B/s",
        SetDownloadLimitAction a => $"Set download limit: {a.LimitBytesPerSec} B/s",
        StartTorrentAction => "Start torrent",
        StopTorrentAction => "Stop torrent",
        ExportTorrentAction a => $"Export .torrent to: {a.DestinationPath}"
            + (a.Layout == TorrentExportLayout.PerCategory ? " (per-category folders)" : ""),
        _ => action.GetType().Name
    };

    private SourceConnectionInfo ToConnectionInfo(Instance i) => new()
    {
        InstanceId = i.Id,
        InstanceName = i.Name,
        SourceType = i.SourceType,
        BaseUrl = i.BaseUrl,
        ApiKey = i.ApiKeyProtected is null ? null : secretProtector.Unprotect(i.ApiKeyProtected),
        Username = i.Username,
        Password = i.PasswordProtected is null ? null : secretProtector.Unprotect(i.PasswordProtected),
        TimeoutSeconds = i.TimeoutSeconds,
        VerifySsl = i.VerifySsl,
        ExtraConfigJson = i.ExtraConfigJson
    };
}
