package sources

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
)

// Ported from InMemorySourceDataCacheTests, HostConcurrencyLimiterTests,
// SourceRefreshCoordinatorTests and StorageUsageServiceTests.

func TestSourceDataCache(t *testing.T) {
	c := NewSourceDataCache()
	if _, ok := c.TryGet(1, 5*time.Minute); ok {
		t.Error("empty cache hit")
	}
	data := &domain.SourceFetchResult{}
	c.Set(1, data)
	if got, ok := c.TryGet(1, 5*time.Minute); !ok || got != data {
		t.Error("within TTL should return the same instance")
	}
	c.Invalidate(1)
	if _, ok := c.TryGet(1, 5*time.Minute); ok {
		t.Error("hit after Invalidate")
	}
	c.Set(1, data)
	time.Sleep(10 * time.Millisecond)
	if _, ok := c.TryGet(1, 0); ok {
		t.Error("hit after TTL elapsed")
	}
	c.Set(1, data)
	c.Set(2, data)
	c.InvalidateAll()
	if _, ok := c.TryGet(1, 5*time.Minute); ok {
		t.Error("hit 1 after InvalidateAll")
	}
	if _, ok := c.TryGet(2, 5*time.Minute); ok {
		t.Error("hit 2 after InvalidateAll")
	}
}

// maxConcurrent runs work for each host at once and reports the most that held a slot together.
func maxConcurrent(t *testing.T, l *HostConcurrencyLimiter, hosts []string) int {
	var mu sync.Mutex
	cur, max := 0, 0
	var wg sync.WaitGroup
	for _, h := range hosts {
		wg.Add(1)
		go func(h string) {
			defer wg.Done()
			release, err := l.Acquire(context.Background(), h)
			if err != nil {
				t.Error(err)
				return
			}
			defer release()
			mu.Lock()
			cur++
			if cur > max {
				max = cur
			}
			mu.Unlock()
			time.Sleep(150 * time.Millisecond)
			mu.Lock()
			cur--
			mu.Unlock()
		}(h)
	}
	wg.Wait()
	return max
}

func lowLevel(context.Context) (domain.ParallelismLevel, error) { return domain.ParallelismLow, nil } // Low = 2 workers

func TestHostConcurrencyLimiter_LimitsConcurrencyToConfiguredWorkerCount(t *testing.T) {
	hosts := []string{"example.com", "example.com", "example.com", "example.com", "example.com", "example.com"}
	if got := maxConcurrent(t, NewHostConcurrencyLimiter(lowLevel), hosts); got != 2 {
		t.Fatal(got)
	}
}

func TestHostConcurrencyLimiter_DoesNotThrottleAcrossDifferentHosts(t *testing.T) {
	hosts := []string{"a.local", "a.local", "b.local", "b.local", "c.local", "c.local"}
	if got := maxConcurrent(t, NewHostConcurrencyLimiter(lowLevel), hosts); got <= 2 {
		t.Fatalf("expected more than 2 concurrent across hosts, observed %d", got)
	}
}

type stubAdapter struct {
	typ   domain.SourceType
	fetch func(*domain.SourceConnectionInfo) (*domain.SourceFetchResult, error)
}

func (s *stubAdapter) SourceType() domain.SourceType { return s.typ }
func (s *stubAdapter) TestConnection(context.Context, *domain.SourceConnectionInfo) domain.ConnectionTestResult {
	return domain.ConnectionTestResult{Success: true}
}
func (s *stubAdapter) Fetch(_ context.Context, c *domain.SourceConnectionInfo) (*domain.SourceFetchResult, error) {
	return s.fetch(c)
}

func coordinatorFor(cache *SourceDataCache, adapters ...Adapter) *RefreshCoordinator {
	a := &Adapters{byType: map[domain.SourceType]Adapter{}}
	for _, x := range adapters {
		a.byType[x.SourceType()] = x
	}
	high := func(context.Context) (domain.ParallelismLevel, error) { return domain.ParallelismVeryHigh, nil }
	return NewRefreshCoordinator(a, cache, NewHostConcurrencyLimiter(high))
}

func TestRefresh_IsolatesFailures_OneDeadInstanceDoesNotAffectOthers(t *testing.T) {
	healthy := &stubAdapter{domain.Qbittorrent, func(*domain.SourceConnectionInfo) (*domain.SourceFetchResult, error) {
		return &domain.SourceFetchResult{Torrents: []domain.TorrentRecord{{InstanceID: 1, InstanceName: "Healthy", Hash: domain.Ptr("h1"), Name: domain.Ptr("T1")}}}, nil
	}}
	dead := &stubAdapter{domain.Plex, func(*domain.SourceConnectionInfo) (*domain.SourceFetchResult, error) {
		return nil, errors.New("connection refused")
	}}
	cache := NewSourceDataCache()
	sum := coordinatorFor(cache, healthy, dead).Refresh(bg, []domain.SourceConnectionInfo{
		*conn(1, "Healthy", domain.Qbittorrent, "http://qbt.local"), *conn(2, "Dead", domain.Plex, "http://plex.local")}, true)
	if len(sum.Results) != 2 {
		t.Fatal(sum.Results)
	}
	for _, r := range sum.Results {
		switch r.InstanceID {
		case 1:
			if !r.Success {
				t.Error("healthy failed:", str(r.Error))
			}
		case 2:
			if r.Success || !strings.Contains(str(r.Error), "connection refused") {
				t.Error("dead:", r.Success, str(r.Error))
			}
		}
	}
	if got, ok := cache.TryGet(1, 5*time.Minute); !ok || len(got.Torrents) != 1 {
		t.Error("healthy result not cached")
	}
	if _, ok := cache.TryGet(2, 5*time.Minute); ok {
		t.Error("failed result cached")
	}
}

func TestRefresh_SkipsFreshCache_UnlessForced(t *testing.T) {
	calls := 0
	a := &stubAdapter{domain.Qbittorrent, func(*domain.SourceConnectionInfo) (*domain.SourceFetchResult, error) {
		calls++
		return &domain.SourceFetchResult{}, nil
	}}
	c := coordinatorFor(NewSourceDataCache(), a)
	inst := []domain.SourceConnectionInfo{*conn(1, "A", domain.Qbittorrent, "http://qbt.local")}
	c.Refresh(bg, inst, false)
	c.Refresh(bg, inst, false)
	if calls != 1 {
		t.Fatal(calls)
	}
	c.Refresh(bg, inst, true)
	if calls != 2 {
		t.Fatal(calls)
	}
}

func TestStorageUsage(t *testing.T) {
	s := NewStorageUsageService()
	r := s.GetUsage(&domain.StoragePathConfig{ID: 1, Name: "ghost", Path: `Z:\this\path\does\not\exist\torrentruler-test`})
	if r.Available || r.Error == nil {
		t.Errorf("missing path: %+v", r)
	}
	r = s.GetUsage(&domain.StoragePathConfig{ID: 2, Name: "temp", Path: os.TempDir()})
	if !r.Available || r.TotalBytes <= 0 || r.FreeBytes < 0 {
		t.Errorf("temp: %+v %s", r, str(r.Error))
	}
	size, err := s.GetOrComputeFolderSize(bg, &domain.StoragePathConfig{ID: 3, Name: "ghost", Path: `Z:\nope\nope\torrentruler-test`, FolderSizeScanIntervalMinutes: 60}, false)
	if err != nil || size != nil {
		t.Errorf("missing folder: %v %v", size, err)
	}
}

func TestStorageUsage_FolderSize_ComputesCachesAndForceRescans(t *testing.T) {
	s := NewStorageUsageService()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.bin"), make([]byte, 1000), 0o644)
	cfg := &domain.StoragePathConfig{ID: 5, Name: "scratch", Path: dir, FolderSizeScanIntervalMinutes: 60}
	sizeIs := func(force bool, want int64) {
		t.Helper()
		size, err := s.GetOrComputeFolderSize(bg, cfg, force)
		if err != nil || size == nil || *size != want {
			t.Fatalf("force=%v: %v %v, want %d", force, size, err, want)
		}
	}
	sizeIs(false, 1000)
	os.WriteFile(filepath.Join(dir, "b.bin"), make([]byte, 500), 0o644)
	sizeIs(false, 1000) // cached within the interval
	sizeIs(true, 1500)
	if u := s.GetUsage(cfg); u.FolderSizeBytes == nil || *u.FolderSizeBytes != 1500 {
		t.Fatal(u.FolderSizeBytes)
	}
}
