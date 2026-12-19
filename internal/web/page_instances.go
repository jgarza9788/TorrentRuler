package web

import (
	"context"
	"math"
	"sync"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/engine"
	"github.com/jgarza9788/torrentruler/internal/logx"
)

// ---- InstanceConnectionTester ----

const (
	connTestMaxMessage  = 500
	connTestParallelism = 4
)

var connTestLog = logx.Get("TorrentRuler.Web.Pages.Instances.InstanceConnectionTester")

// testInstance is InstanceConnectionTester.TestAsync: never fails; a setup error (an
// undecryptable credential, an unknown source type) is a failed test.
func (s *Services) testInstance(ctx context.Context, i *domain.Instance) domain.ConnectionTestResult {
	connTestLog.Info("Connection test requested for instance {InstanceId} '{InstanceName}' ({SourceType})", i.ID, i.Name, i.SourceType.String())
	result := func() domain.ConnectionTestResult {
		conn, err := engine.ToConnectionInfo(i, s.Protector)
		if err != nil {
			m := err.Error()
			return domain.ConnectionTestResult{Message: &m}
		}
		a, err := s.Adapters.Resolve(i.SourceType)
		if err != nil {
			m := err.Error()
			return domain.ConnectionTestResult{Message: &m}
		}
		return a.TestConnection(ctx, conn)
	}()
	if result.Success {
		connTestLog.Info("Connection test OK for '{InstanceName}': {Message}", i.Name, result.Message)
	} else {
		connTestLog.Warn(nil, "Connection test FAILED for '{InstanceName}': {Message}", i.Name, result.Message)
	}
	return result
}

// recordTest is InstanceConnectionTester.Record.
func recordTest(i *domain.Instance, r domain.ConnectionTestResult) {
	now := dotnet.TruncateTicks(dotnet.UtcNow())
	i.LastTestedAt = &now
	ok := r.Success
	i.LastTestSucceeded = &ok
	ms := float64(r.Duration.Nanoseconds()/100) / 10000
	lat := int(math.Round(ms)) // MidpointRounding.AwayFromZero
	i.LastTestLatencyMs = &lat
	if r.Message != nil && utf16Len(*r.Message) > connTestMaxMessage {
		m := toU16(*r.Message).str(0, connTestMaxMessage)
		i.LastTestMessage = &m
	} else {
		i.LastTestMessage = r.Message
	}
}

// testAndRecord is TestAndRecordAsync: nil when there is no such instance.
func (x *Ctx) testAndRecord(id int) (*domain.ConnectionTestResult, error) {
	inst, err := x.S.Store.InstanceByID(x.Ctx, id)
	if err != nil || inst == nil {
		return nil, err
	}
	orig := *inst
	r := x.S.Svc.testInstance(x.Ctx, inst)
	recordTest(inst, r)
	w := x.S.Store.Begin()
	w.UpdateInstance(&orig, inst)
	if err := w.Save(x.Ctx); err != nil {
		return nil, err
	}
	return &r, nil
}

// testAll is TestAllAsync: every enabled instance, a few at a time.
func (x *Ctx) testAll() (ok, total int, err error) {
	instances, err := x.S.Store.EnabledInstances(x.Ctx)
	if err != nil {
		return 0, 0, err
	}
	origs := make([]domain.Instance, len(instances))
	for i, inst := range instances {
		origs[i] = *inst
	}
	results := make([]domain.ConnectionTestResult, len(instances))
	sem := make(chan struct{}, connTestParallelism)
	var wg sync.WaitGroup
	for i := range instances {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = x.S.Svc.testInstance(x.Ctx, instances[i])
		}(i)
	}
	wg.Wait()
	w := x.S.Store.Begin()
	for i, inst := range instances {
		recordTest(inst, results[i])
		w.UpdateInstance(&origs[i], inst)
	}
	if err := w.Save(x.Ctx); err != nil {
		return 0, 0, err
	}
	for _, r := range results {
		if r.Success {
			ok++
		}
	}
	return ok, len(instances), nil
}

// ---- Instances/Index ----

type instancesState struct {
	instances    []*domain.Instance
	storagePaths []*domain.StoragePathConfig
	usage        map[int]domain.StorageUsageRecord
}

func init() {
	registerPage(&pageDef{
		route: "/Instances/Index", segs: []string{"Instances", "Index"},
		newState: func(x *Ctx) any { return &instancesState{usage: map[int]domain.StorageUsageRecord{}} },
		handlers: []handlerDef{
			{method: "GET", fn: instancesGet},
			{method: "POST", name: "TestConnection", fn: instancesTestConnection},
			{method: "POST", name: "TestAll", fn: instancesTestAll},
			{method: "POST", name: "ToggleEnabled", fn: instancesToggleEnabled},
			{method: "POST", name: "DeleteInstance", fn: instancesDelete},
			{method: "POST", name: "ToggleStoragePath", fn: instancesToggleStoragePath},
			{method: "POST", name: "ScanStorage", fn: instancesScanStorage},
			{method: "POST", name: "DeleteStoragePath", fn: instancesDeleteStoragePath},
		},
	})
	pageRenderers["/Instances/Index"] = renderInstances
}

func instancesGet(x *Ctx, sti any) error {
	st := sti.(*instancesState)
	var err error
	if st.instances, err = x.S.Store.InstancesByName(x.Ctx); err != nil {
		return err
	}
	if st.storagePaths, err = x.S.Store.StoragePathsByName(x.Ctx); err != nil {
		return err
	}
	for _, p := range st.storagePaths {
		st.usage[p.ID] = x.S.Svc.Storage.GetUsage(p)
	}
	return x.renderPage(pageByRoute("/Instances/Index"), st)
}

func (x *Ctx) redirectToSelf() error { return x.redirect(x.pageURL(x.page, "")) }

func instancesTestConnection(x *Ctx, _ any) error {
	id := x.newBinder().bindParamInt("id")
	r, err := x.testAndRecord(id)
	if err != nil {
		return err
	}
	if r == nil {
		return x.notFound()
	}
	inst, err := x.S.Store.InstanceByID(x.Ctx, id)
	if err != nil {
		return err
	}
	if inst == nil {
		return dotnet.InvalidOperation("Sequence contains no elements.")
	}
	if r.Success {
		x.triggerToast("success", inst.Name+": connected.")
	} else {
		x.triggerToast("error", inst.Name+": connection failed.")
	}
	return x.partial(func(w *hw) { w.instanceStatus(inst) })
}

func instancesTestAll(x *Ctx, _ any) error {
	ok, total, err := x.testAll()
	if err != nil {
		return err
	}
	kind := "error"
	if ok == total {
		kind = "success"
	}
	msg := itoa(ok) + " of " + itoa(total) + " enabled instance(s) connected."
	if total == 0 {
		msg = "No enabled instances to test."
	}
	x.addToast(kind, msg, nil)
	return x.redirectToSelf()
}

func instancesToggleEnabled(x *Ctx, _ any) error {
	id := x.newBinder().bindParamInt("id")
	inst, err := x.S.Store.InstanceByID(x.Ctx, id)
	if err != nil {
		return err
	}
	if inst != nil {
		orig := *inst
		inst.Enabled = !inst.Enabled
		inst.UpdatedAt = dotnet.TruncateTicks(dotnet.UtcNow())
		w := x.S.Store.Begin()
		w.UpdateInstance(&orig, inst)
		if err := w.Save(x.Ctx); err != nil {
			return err
		}
	}
	return x.redirectToSelf()
}

func instancesDelete(x *Ctx, _ any) error {
	id := x.newBinder().bindParamInt("id")
	inst, err := x.S.Store.InstanceByID(x.Ctx, id)
	if err != nil {
		return err
	}
	if inst != nil {
		w := x.S.Store.Begin()
		w.DeleteInstance(inst)
		if err := w.Save(x.Ctx); err != nil {
			return err
		}
		x.addToast("success", "Deleted instance \""+inst.Name+"\".", nil)
	}
	return x.redirectToSelf()
}

func instancesToggleStoragePath(x *Ctx, _ any) error {
	id := x.newBinder().bindParamInt("id")
	p, err := x.S.Store.StoragePathByID(x.Ctx, id)
	if err != nil {
		return err
	}
	if p != nil {
		orig := *p
		p.Enabled = !p.Enabled
		p.UpdatedAt = dotnet.TruncateTicks(dotnet.UtcNow())
		w := x.S.Store.Begin()
		w.UpdateStoragePath(&orig, p)
		if err := w.Save(x.Ctx); err != nil {
			return err
		}
	}
	return x.redirectToSelf()
}

func instancesScanStorage(x *Ctx, _ any) error {
	id := x.newBinder().bindParamInt("id")
	p, err := x.S.Store.StoragePathByID(x.Ctx, id)
	if err != nil {
		return err
	}
	if p != nil {
		size, err := x.S.Svc.Storage.GetOrComputeFolderSize(x.Ctx, p, true)
		if err != nil {
			return err
		}
		if size == nil {
			x.addToast("error", p.Name+": folder not found.", nil)
		} else {
			x.addToast("success", p.Name+": "+formatBytes(*size)+" in folder.", nil)
		}
	}
	return x.redirectToSelf()
}

func instancesDeleteStoragePath(x *Ctx, _ any) error {
	id := x.newBinder().bindParamInt("id")
	p, err := x.S.Store.StoragePathByID(x.Ctx, id)
	if err != nil {
		return err
	}
	if p != nil {
		w := x.S.Store.Begin()
		w.DeleteStoragePath(p)
		if err := w.Save(x.Ctx); err != nil {
			return err
		}
		x.addToast("success", "Deleted storage path \""+p.Name+"\".", nil)
	}
	return x.redirectToSelf()
}

// ---- partials ----

// storageUsage is Pages/Instances/_StorageUsage.cshtml.
func (w *hw) storageUsage(u domain.StorageUsageRecord) {
	if !u.Available {
		w.raw(`    <span class="text-danger small"`)
		if u.Error != nil {
			w.raw(` title="` + HtmlEncode(*u.Error) + `"`)
		}
		w.raw(`><i class="ti ti-alert-triangle" aria-hidden="true"></i> Unavailable</span>` + "\n")
		return
	}
	tone := "bg-primary"
	if u.UsedPercent >= 90 {
		tone = "bg-danger"
	} else if u.UsedPercent >= 75 {
		tone = "bg-warning"
	}
	pct0 := dotnet.FormatFixed(u.UsedPercent, 0, 0)
	w.raw("    <div class=\"progress qf-usage-bar\" role=\"progressbar\" aria-label=\"Disk used\"\n         aria-valuenow=\"" + pct0 + "\" aria-valuemin=\"0\" aria-valuemax=\"100\">\n")
	w.raw("        <div class=\"progress-bar " + tone + "\" style=\"width: " + dotnet.FormatFixed(u.UsedPercent, 0, 1) + "%\"></div>\n    </div>\n")
	w.raw("    <div class=\"small text-secondary mt-1\">" + HtmlEncode(formatBytes(u.FreeBytes)) + " free of " + HtmlEncode(formatBytes(u.TotalBytes)) + " (" + pct0 + "% used)</div>\n")
}

// folderSize is Pages/Instances/_FolderSize.cshtml.
func (w *hw) folderSize(u domain.StorageUsageRecord, intervalMinutes int) {
	if u.FolderSizeBytes != nil && u.FolderSizeComputedAt != nil {
		w.raw("    <span>" + HtmlEncode(formatBytes(*u.FolderSizeBytes)) + "</span>\n")
		w.raw(`    <span class="small text-secondary d-block">scanned `)
		w.relativeTime(*u.FolderSizeComputedAt)
		w.raw(", every " + itoa(intervalMinutes) + " min</span>\n")
		return
	}
	w.raw(`    <span class="small text-secondary">Not scanned yet · every ` + itoa(intervalMinutes) + " min</span>\n")
}

// connectionTestResult is Pages/Instances/_ConnectionTestResult.cshtml.
func (w *hw) connectionTestResult(r domain.ConnectionTestResult) {
	if r.Success {
		w.raw(`    <span class="qf-badge qf-badge-success"><span class="qf-badge-dot"></span>Connected</span>` + "\n")
	} else {
		w.raw(`    <span class="qf-badge qf-badge-danger"><span class="qf-badge-dot"></span>Failed</span>` + "\n")
	}
	ms := float64(r.Duration.Nanoseconds()/100) / 10000
	w.raw(`<span class="small text-secondary ms-1">` + dotnet.FormatFixed(ms, 0, 0) + "ms</span>\n")
	if r.Message != nil && *r.Message != "" {
		w.raw(`    <div class="small text-secondary mt-1" style="white-space: pre-wrap; word-break: break-word;">` + HtmlEncode(*r.Message) + "</div>\n")
	}
}
