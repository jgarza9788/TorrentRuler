using TorrentRuler.Core.Domain.SourceData;

namespace TorrentRuler.Sources.Cache;

public interface ISourceDataCache
{
    bool TryGet(int instanceId, TimeSpan ttl, out SourceFetchResult? result);

    /// <summary>Ignores TTL entirely -- for a caller (RuleRunner) that just triggered a refresh and wants whatever that refresh cycle left behind, not a second freshness judgment.</summary>
    bool TryGetAny(int instanceId, out SourceFetchResult? result);

    /// <summary>Like <see cref="TryGetAny(int, out SourceFetchResult?)"/>, but an entry older than <paramref name="maxAge"/> counts as missing.</summary>
    bool TryGetAny(int instanceId, TimeSpan maxAge, out SourceFetchResult? result);

    void Set(int instanceId, SourceFetchResult result);
    void Invalidate(int instanceId);
    void InvalidateAll();
}
