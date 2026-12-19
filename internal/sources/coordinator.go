package sources

import (
	"context"
	"sync"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/logx"
)

// ---- cache ----

type cacheEntry struct {
	result    *domain.SourceFetchResult
	fetchedAt time.Time
}

// SourceDataCache is InMemorySourceDataCache: the last successful fetch per instance.
type SourceDataCache struct {
	mu      sync.Mutex
	entries map[int]cacheEntry
}

func NewSourceDataCache() *SourceDataCache { return &SourceDataCache{entries: map[int]cacheEntry{}} }

// TryGet returns the entry when it is no older than ttl.
func (c *SourceDataCache) TryGet(instanceID int, ttl time.Duration) (*domain.SourceFetchResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.entries[instanceID]; ok && dotnet.UtcNow().Sub(e.fetchedAt) <= ttl {
		return e.result, true
	}
	return nil, false
}

// TryGetAny ignores age.
func (c *SourceDataCache) TryGetAny(instanceID int) (*domain.SourceFetchResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.entries[instanceID]; ok {
		return e.result, true
	}
	return nil, false
}

// TryGetAnyMaxAge treats an entry older than maxAge as missing.
func (c *SourceDataCache) TryGetAnyMaxAge(instanceID int, maxAge time.Duration) (*domain.SourceFetchResult, bool) {
	return c.TryGet(instanceID, maxAge)
}

func (c *SourceDataCache) Set(instanceID int, r *domain.SourceFetchResult) {
	c.mu.Lock()
	c.entries[instanceID] = cacheEntry{r, dotnet.UtcNow()}
	c.mu.Unlock()
}

func (c *SourceDataCache) Invalidate(instanceID int) {
	c.mu.Lock()
	delete(c.entries, instanceID)
	c.mu.Unlock()
}

func (c *SourceDataCache) InvalidateAll() {
	c.mu.Lock()
	c.entries = map[int]cacheEntry{}
	c.mu.Unlock()
}

// CacheTTL is SourceCacheOptions.GetTtl.
func CacheTTL(t domain.SourceType) time.Duration {
	if t == domain.Qbittorrent {
		return time.Minute
	}
	return 5 * time.Minute
}

// ---- per-host concurrency ----

// WorkerCount is ParallelismMapping.WorkerCount.
func WorkerCount(l domain.ParallelismLevel) int {
	switch l {
	case domain.ParallelismLow:
		return 2
	case domain.ParallelismMedium:
		return 4
	case domain.ParallelismHigh:
		return 8
	case domain.ParallelismVeryHigh:
		return 16
	}
	return 4
}

// HostConcurrencyLimiter holds one semaphore per host, sized from the parallelism level the
// first time the host is seen (later level changes apply after a restart).
type HostConcurrencyLimiter struct {
	mu       sync.Mutex
	sems     map[string]chan struct{}
	getLevel func(ctx context.Context) (domain.ParallelismLevel, error)
}

func NewHostConcurrencyLimiter(getLevel func(ctx context.Context) (domain.ParallelismLevel, error)) *HostConcurrencyLimiter {
	return &HostConcurrencyLimiter{sems: map[string]chan struct{}{}, getLevel: getLevel}
}

// Acquire blocks until a slot for host is free; call the returned func to release it.
func (l *HostConcurrencyLimiter) Acquire(ctx context.Context, host string) (func(), error) {
	l.mu.Lock()
	sem, ok := l.sems[host]
	l.mu.Unlock()
	if !ok {
		level, err := l.getLevel(ctx)
		if err != nil {
			return nil, err
		}
		n := WorkerCount(level)
		l.mu.Lock()
		if sem, ok = l.sems[host]; !ok {
			sem = make(chan struct{}, n)
			l.sems[host] = sem
		}
		l.mu.Unlock()
	}
	// SemaphoreSlim.WaitAsync: an already-cancelled token fails before a free slot is taken.
	if ctx.Err() != nil {
		return nil, &dotnet.Exception{Type: "TaskCanceledException", Message: dotnet.TaskCanceledMsg}
	}
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-ctx.Done():
		return nil, &dotnet.Exception{Type: "OperationCanceledException", Message: dotnet.OperationCanceledMsg}
	}
}

// ---- adapters and refresh ----

// Adapters is SourceAdapterResolver.
type Adapters struct {
	byType map[domain.SourceType]Adapter
	Qbt    *QbtAdapter
}

func NewAdapters(f *HTTPClientFactory) *Adapters {
	q := NewQbtAdapter(f)
	a := &Adapters{byType: map[domain.SourceType]Adapter{}, Qbt: q}
	for _, x := range []Adapter{q, NewPlexAdapter(f), NewJellyfinAdapter(f), NewTautulliAdapter(f), NewJellystatAdapter(f), NewJellyglanceAdapter(f)} {
		a.byType[x.SourceType()] = x
	}
	return a
}

func (a *Adapters) Resolve(t domain.SourceType) (Adapter, error) {
	if x, ok := a.byType[t]; ok {
		return x, nil
	}
	return nil, dotnet.InvalidOperation("No adapter registered for source type " + t.String() + ".")
}

// RefreshCoordinator is SourceRefreshCoordinator.
type RefreshCoordinator struct {
	adapters *Adapters
	cache    *SourceDataCache
	limiter  *HostConcurrencyLimiter
	log      *logx.Logger
}

func NewRefreshCoordinator(a *Adapters, c *SourceDataCache, l *HostConcurrencyLimiter) *RefreshCoordinator {
	return &RefreshCoordinator{adapters: a, cache: c, limiter: l, log: logx.Get("TorrentRuler.Sources.Coordination.SourceRefreshCoordinator")}
}

// Refresh refreshes every instance concurrently; instances still within their cache TTL are
// skipped unless forceRefresh. One instance failing is reported, never thrown.
func (r *RefreshCoordinator) Refresh(ctx context.Context, instances []domain.SourceConnectionInfo, forceRefresh bool) domain.SourceRefreshSummary {
	results := make([]domain.InstanceRefreshResult, len(instances))
	var wg sync.WaitGroup
	for i := range instances {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = r.refreshOne(ctx, &instances[i], forceRefresh)
		}(i)
	}
	wg.Wait()
	return domain.SourceRefreshSummary{Results: results}
}

func (r *RefreshCoordinator) refreshOne(ctx context.Context, inst *domain.SourceConnectionInfo, force bool) domain.InstanceRefreshResult {
	start := time.Now()
	res := domain.InstanceRefreshResult{InstanceID: inst.InstanceID, InstanceName: inst.InstanceName}
	if !force {
		if _, ok := r.cache.TryGet(inst.InstanceID, CacheTTL(inst.SourceType)); ok {
			res.Success, res.FromCache = true, true
			res.DurationMs = time.Since(start).Milliseconds()
			return res
		}
	}
	err := func() error {
		adapter, err := r.adapters.Resolve(inst.SourceType)
		if err != nil {
			return err
		}
		u, err := dotnet.NewURI(inst.BaseURL)
		if err != nil {
			return err
		}
		release, err := r.limiter.Acquire(ctx, u.Host)
		if err != nil {
			return err
		}
		result, err := adapter.Fetch(ctx, inst)
		release()
		if err != nil {
			return err
		}
		r.cache.Set(inst.InstanceID, result)
		return nil
	}()
	res.DurationMs = time.Since(start).Milliseconds()
	if err != nil {
		r.log.Warn(err, "Refresh failed for instance {InstanceName} ({SourceType})", inst.InstanceName, inst.SourceType.String())
		msg := err.Error()
		res.Error = &msg
		return res
	}
	res.Success = true
	return res
}
