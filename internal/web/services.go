package web

import (
	"context"

	"github.com/jgarza9788/torrentruler/internal/auth"
	"github.com/jgarza9788/torrentruler/internal/configport"
	"github.com/jgarza9788/torrentruler/internal/dataprotect"
	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/engine"
	"github.com/jgarza9788/torrentruler/internal/sources"
	"github.com/jgarza9788/torrentruler/internal/store"
)

// Services are the application services the pages use (the DI container's registrations).
type Services struct {
	Store     *store.Store
	Protector *dataprotect.Protector // ISecretProtector
	Adapters  *sources.Adapters
	Cache     *sources.SourceDataCache
	Limiter   *sources.HostConcurrencyLimiter
	Refresh   *sources.RefreshCoordinator
	Storage   *sources.StorageUsageService
	Executor  *engine.ActionExecutor
	Gate      *engine.RuleRunGate
	Config    *configport.Service
}

func NewServices(st *store.Store, dp *dataprotect.Provider) *Services {
	s := &Services{Store: st, Protector: dp.CreateProtector("TorrentRuler.InstanceCredentials.v1")}
	f := sources.NewHTTPClientFactory()
	s.Adapters = sources.NewAdapters(f)
	s.Cache = sources.NewSourceDataCache()
	s.Limiter = sources.NewHostConcurrencyLimiter(func(ctx context.Context) (domain.ParallelismLevel, error) {
		return auth.ParallelismLevel(ctx, st)
	})
	s.Refresh = sources.NewRefreshCoordinator(s.Adapters, s.Cache, s.Limiter)
	s.Storage = sources.NewStorageUsageService()
	s.Executor = engine.NewActionExecutor(s.Adapters.Qbt)
	s.Gate = engine.NewRuleRunGate()
	s.Config = &configport.Service{Store: st}
	return s
}

// NewRunner is a scoped IRuleRunner.
func (s *Services) NewRunner() *engine.RuleRunner {
	return engine.NewRuleRunner(s.Store, s.Protector, s.Refresh, s.Cache, s.Storage, s.Executor)
}
