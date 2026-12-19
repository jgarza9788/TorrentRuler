package configport

import (
	"context"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/store"
)

// Service is ConfigPortabilityService: export/import of instances, storage paths, app settings
// and rules as JSON or YAML, upserting by Name. Credential fields are never exported or touched.
type Service struct {
	Store *store.Store
}

// paramEvalError is what EF Core throws when evaluating a query parameter (here `x.Name == s.Name`
// with s null) fails: the NullReferenceException becomes the inner exception.
func paramEvalError() error {
	return &dotnet.Exception{
		Type:    "InvalidOperationException",
		Message: "An exception was thrown while attempting to evaluate a LINQ query parameter expression. See the inner exception for more information. To show additional information call 'DbContextOptionsBuilder.EnableSensitiveDataLogging'.",
		Inner:   dotnet.NullReference(),
	}
}

func strPtr(s string) *string { return &s }

// ExportConfig is ExportConfigAsync.
func (s *Service) ExportConfig(ctx context.Context, f Format) (string, error) {
	instances, err := s.Store.InstancesByName(ctx)
	if err != nil {
		return "", err
	}
	paths, err := s.Store.StoragePathsByName(ctx)
	if err != nil {
		return "", err
	}
	settings, err := s.Store.Settings(ctx)
	if err != nil {
		return "", err
	}
	d := &ConfigExportDto{Instances: []*InstanceDto{}, StoragePaths: []*StoragePathDto{}}
	for _, i := range instances {
		d.Instances = append(d.Instances, &InstanceDto{
			Name:            strPtr(i.Name),
			SourceType:      strPtr(i.SourceType.String()),
			BaseUrl:         strPtr(i.BaseURL),
			Enabled:         i.Enabled,
			TimeoutSeconds:  int32(i.TimeoutSeconds),
			VerifySsl:       i.VerifySsl,
			ExtraConfigJson: i.ExtraConfigJSON,
		})
	}
	for _, p := range paths {
		d.StoragePaths = append(d.StoragePaths, &StoragePathDto{
			Name:                          strPtr(p.Name),
			Path:                          strPtr(p.Path),
			Enabled:                       p.Enabled,
			FolderSizeScanIntervalMinutes: int32(p.FolderSizeScanIntervalMinutes),
		})
	}
	d.AppSettings = &AppSettingsDto{
		ParallelismLevel: strPtr(settings.ParallelismLevel.String()),
		GlobalDryRun:     settings.GlobalDryRun,
		GlobalKillSwitch: settings.GlobalKillSwitch,
		Theme:            strPtr(settings.Theme),
		LogLevel:         strPtr(settings.LogLevel),
		TimeZoneId:       strPtr(settings.TimeZoneID),
	}
	return SerializeConfig(d, f)
}

// ExportRules is ExportRulesAsync (ordered by Priority, then Name).
func (s *Service) ExportRules(ctx context.Context, f Format) (string, error) {
	rules, err := s.Store.RulesByPriorityName(ctx)
	if err != nil {
		return "", err
	}
	d := &RulesExportDto{Rules: []*RuleDto{}}
	for _, r := range rules {
		d.Rules = append(d.Rules, &RuleDto{
			Name:                  strPtr(r.Name),
			Description:           r.Description,
			Enabled:               r.Enabled,
			Priority:              int32(r.Priority),
			StopOnMatch:           r.StopOnMatch,
			DryRun:                r.DryRun,
			CronExpression:        strPtr(r.CronExpression),
			TimeZoneId:            strPtr(r.TimeZoneID),
			ConditionTreeJson:     strPtr(r.ConditionTreeJSON),
			AdvancedSql:           r.AdvancedSQL,
			UseAdvancedSql:        r.UseAdvancedSQL,
			ActionsJson:           strPtr(r.ActionsJSON),
			TargetInstanceIdsJson: strPtr(r.TargetInstanceIDsJSON),
		})
	}
	return SerializeRules(d, f)
}

// nulls records, per entity, the NOT NULL columns a .NET null was assigned to. The Go entities
// hold plain strings, so the store writes SQL NULL there and SQLite rejects it as it did for EF.
type nulls map[any][]string

func (n nulls) set(dst *string, v *string, entity any, column string) {
	l := n[entity][:0:0]
	for _, c := range n[entity] {
		if c != column {
			l = append(l, c)
		}
	}
	if v == nil {
		l = append(l, column)
		*dst = ""
	} else {
		*dst = *v
	}
	n[entity] = l
}

type tracked[T any] struct {
	orig, cur *T
}

// ImportConfig is ImportConfigAsync.
func (s *Service) ImportConfig(ctx context.Context, content string, f Format) error {
	d, err := DeserializeConfig(content, f)
	if err != nil {
		return err
	}
	now := dotnet.UtcNow()
	nl := nulls{}

	if d.Instances == nil {
		return dotnet.NullReference()
	}
	instByID := map[int]*tracked[domain.Instance]{}
	var instOrder []int
	var newInst []*domain.Instance
	for _, i := range d.Instances {
		if i == nil {
			return dotnet.NullReference()
		}
		st, err := domain.EnumParse(i.SourceType, domain.SourceTypeNames)
		if err != nil {
			return err
		}
		var existing *tracked[domain.Instance]
		if i.Name != nil {
			e, err := s.Store.InstanceByName(ctx, *i.Name)
			if err != nil {
				return err
			}
			if e != nil {
				if t, ok := instByID[e.ID]; ok {
					existing = t
				} else {
					existing = &tracked[domain.Instance]{orig: store.CloneInstance(e), cur: e}
					instByID[e.ID] = existing
					instOrder = append(instOrder, e.ID)
				}
			}
		}
		if existing == nil {
			n := &domain.Instance{
				SourceType:      domain.SourceType(st),
				Enabled:         i.Enabled,
				TimeoutSeconds:  int(i.TimeoutSeconds),
				VerifySsl:       i.VerifySsl,
				ExtraConfigJSON: i.ExtraConfigJson,
				CreatedAt:       now,
				UpdatedAt:       now,
			}
			nl.set(&n.Name, i.Name, n, "Name")
			nl.set(&n.BaseURL, i.BaseUrl, n, "BaseUrl")
			newInst = append(newInst, n)
		} else {
			e := existing.cur
			e.SourceType = domain.SourceType(st)
			nl.set(&e.BaseURL, i.BaseUrl, e, "BaseUrl")
			e.Enabled = i.Enabled
			e.TimeoutSeconds = int(i.TimeoutSeconds)
			e.VerifySsl = i.VerifySsl
			e.ExtraConfigJSON = i.ExtraConfigJson
			e.UpdatedAt = now
		}
	}

	if d.StoragePaths == nil {
		return dotnet.NullReference()
	}
	pathByID := map[int]*tracked[domain.StoragePathConfig]{}
	var pathOrder []int
	var newPaths []*domain.StoragePathConfig
	for _, p := range d.StoragePaths {
		if p == nil {
			return paramEvalError()
		}
		var existing *tracked[domain.StoragePathConfig]
		if p.Name != nil {
			e, err := s.Store.StoragePathByName(ctx, *p.Name)
			if err != nil {
				return err
			}
			if e != nil {
				if t, ok := pathByID[e.ID]; ok {
					existing = t
				} else {
					c := *e
					existing = &tracked[domain.StoragePathConfig]{orig: &c, cur: e}
					pathByID[e.ID] = existing
					pathOrder = append(pathOrder, e.ID)
				}
			}
		}
		if existing == nil {
			n := &domain.StoragePathConfig{
				Enabled:                       p.Enabled,
				FolderSizeScanIntervalMinutes: int(p.FolderSizeScanIntervalMinutes),
				CreatedAt:                     now,
				UpdatedAt:                     now,
			}
			nl.set(&n.Name, p.Name, n, "Name")
			nl.set(&n.Path, p.Path, n, "Path")
			newPaths = append(newPaths, n)
		} else {
			e := existing.cur
			nl.set(&e.Path, p.Path, e, "Path")
			e.Enabled = p.Enabled
			e.FolderSizeScanIntervalMinutes = int(p.FolderSizeScanIntervalMinutes)
			e.UpdatedAt = now
		}
	}

	settings, err := s.Store.Settings(ctx)
	if err != nil {
		return err
	}
	if d.AppSettings == nil {
		return dotnet.NullReference()
	}
	pl, err := domain.EnumParse(d.AppSettings.ParallelismLevel, domain.ParallelismLevelNames)
	if err != nil {
		return err
	}
	origSettings := settings
	cur := &settings
	cur.ParallelismLevel = domain.ParallelismLevel(pl)
	cur.GlobalDryRun = d.AppSettings.GlobalDryRun
	cur.GlobalKillSwitch = d.AppSettings.GlobalKillSwitch
	nl.set(&cur.Theme, d.AppSettings.Theme, cur, "Theme")
	nl.set(&cur.LogLevel, d.AppSettings.LogLevel, cur, "LogLevel")
	nl.set(&cur.TimeZoneID, d.AppSettings.TimeZoneId, cur, "TimeZoneId")

	// SaveChanges order: tables ordinally (AppSettings, Instances, StoragePaths); within a table
	// modified rows by key, then added rows in the order they were added.
	u := s.Store.Begin()
	u.UpdateSettings(&origSettings, cur, nl[cur]...)
	sortInts(instOrder)
	for _, id := range instOrder {
		t := instByID[id]
		u.UpdateInstance(t.orig, t.cur, nl[t.cur]...)
	}
	for _, n := range newInst {
		u.InsertInstance(n, nl[n]...)
	}
	sortInts(pathOrder)
	for _, id := range pathOrder {
		t := pathByID[id]
		u.UpdateStoragePath(t.orig, t.cur, nl[t.cur]...)
	}
	for _, n := range newPaths {
		u.InsertStoragePath(n, nl[n]...)
	}
	return u.Save(ctx)
}

// ImportRules is ImportRulesAsync.
func (s *Service) ImportRules(ctx context.Context, content string, f Format) error {
	d, err := DeserializeRules(content, f)
	if err != nil {
		return err
	}
	now := dotnet.UtcNow()
	nl := nulls{}

	if d.Rules == nil {
		return dotnet.NullReference()
	}
	byID := map[int]*tracked[domain.Rule]{}
	var order []int
	var added []*domain.Rule
	for _, r := range d.Rules {
		if r == nil {
			return paramEvalError()
		}
		var existing *tracked[domain.Rule]
		if r.Name != nil {
			e, err := s.Store.RuleByName(ctx, *r.Name)
			if err != nil {
				return err
			}
			if e != nil {
				if t, ok := byID[e.ID]; ok {
					existing = t
				} else {
					existing = &tracked[domain.Rule]{orig: store.CloneRule(e), cur: e}
					byID[e.ID] = existing
					order = append(order, e.ID)
				}
			}
		}
		var x *domain.Rule
		if existing == nil {
			x = &domain.Rule{CreatedAt: now}
			nl.set(&x.Name, r.Name, x, "Name")
			added = append(added, x)
		} else {
			x = existing.cur
		}
		x.Description = r.Description
		x.Enabled = r.Enabled
		x.Priority = int(r.Priority)
		x.StopOnMatch = r.StopOnMatch
		x.DryRun = r.DryRun
		nl.set(&x.CronExpression, r.CronExpression, x, "CronExpression")
		nl.set(&x.TimeZoneID, r.TimeZoneId, x, "TimeZoneId")
		nl.set(&x.ConditionTreeJSON, r.ConditionTreeJson, x, "ConditionTreeJson")
		x.AdvancedSQL = r.EffectiveAdvancedSql()
		x.UseAdvancedSQL = r.UseAdvancedSql
		nl.set(&x.ActionsJSON, r.ActionsJson, x, "ActionsJson")
		nl.set(&x.TargetInstanceIDsJSON, r.TargetInstanceIdsJson, x, "TargetInstanceIdsJson")
		x.UpdatedAt = now
	}
	u := s.Store.Begin()
	sortInts(order)
	for _, id := range order {
		t := byID[id]
		u.UpdateRule(t.orig, t.cur, nl[t.cur]...)
	}
	for _, x := range added {
		u.InsertRule(x, nl[x]...)
	}
	return u.Save(ctx)
}

func sortInts(a []int) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// ---- preview ----

// ImportChangeKind is Add, Update or Unchanged.
type ImportChangeKind int

const (
	ChangeAdd ImportChangeKind = iota
	ChangeUpdate
	ChangeUnchanged
)

func (k ImportChangeKind) String() string {
	return domain.EnumName(int(k), []string{"Add", "Update", "Unchanged"})
}

// ImportChange is what importing one item would do. Section is Rule | Instance | StoragePath | Settings.
type ImportChange struct {
	Section       string
	Name          string
	Kind          ImportChangeKind
	ChangedFields []string
}

// ImportPreview is a dry run of an import, or why the file can't be read.
type ImportPreview struct {
	Changes []ImportChange
	Error   *string
}

// HasChanges reports whether any item would be added or updated.
func (p *ImportPreview) HasChanges() bool {
	for _, c := range p.Changes {
		if c.Kind != ChangeUnchanged {
			return true
		}
	}
	return false
}

type field struct {
	name  string
	equal bool
}

func eqS(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func compare(section, name string, fields ...field) ImportChange {
	changed := []string{}
	for _, f := range fields {
		if !f.equal {
			changed = append(changed, f.name)
		}
	}
	kind := ChangeUpdate
	if len(changed) == 0 {
		kind = ChangeUnchanged
	}
	return ImportChange{Section: section, Name: name, Kind: kind, ChangedFields: changed}
}

func duplicateKey(k string) error {
	return dotnet.NewException("ArgumentException", "An item with the same key has already been added. Key: "+k)
}

func keyNull() error {
	return dotnet.NewException("ArgumentNullException", "Value cannot be null. (Parameter 'key')")
}

// PreviewImport is PreviewImportAsync: kind "rules" previews rules, anything else config.
// Failures other than cancellation come back in Error.
func (s *Service) PreviewImport(ctx context.Context, content string, f Format, kind string) (*ImportPreview, error) {
	var p *ImportPreview
	var err error
	if kind == "rules" {
		var d *RulesExportDto
		if d, err = DeserializeRules(content, f); err == nil {
			p, err = s.previewRules(ctx, d)
		}
	} else {
		var d *ConfigExportDto
		if d, err = DeserializeConfig(content, f); err == nil {
			p, err = s.previewConfig(ctx, d)
		}
	}
	if err != nil {
		if dotnet.IsA(err, "OperationCanceledException") {
			return nil, err
		}
		msg := "Can't read this file as " + f.String() + " " + kind + ": " + err.Error()
		return &ImportPreview{Changes: []ImportChange{}, Error: &msg}, nil
	}
	return p, nil
}

func (s *Service) previewRules(ctx context.Context, d *RulesExportDto) (*ImportPreview, error) {
	all, err := s.Store.AllRules(ctx)
	if err != nil {
		return nil, err
	}
	existing := map[string]*domain.Rule{}
	for _, r := range all {
		if _, dup := existing[r.Name]; dup {
			return nil, duplicateKey(r.Name)
		}
		existing[r.Name] = r
	}
	if d.Rules == nil {
		return nil, dotnet.NewException("ArgumentNullException", "Value cannot be null. (Parameter 'source')")
	}
	changes := []ImportChange{}
	for _, r := range d.Rules {
		if r == nil {
			return nil, dotnet.NullReference()
		}
		if r.Name == nil {
			return nil, keyNull()
		}
		e, ok := existing[*r.Name]
		if !ok {
			changes = append(changes, ImportChange{Section: "Rule", Name: *r.Name, Kind: ChangeAdd, ChangedFields: []string{}})
			continue
		}
		changes = append(changes, compare("Rule", *r.Name,
			field{"Description", eqS(e.Description, r.Description)},
			field{"Enabled", e.Enabled == r.Enabled},
			field{"Priority", int32(e.Priority) == r.Priority},
			field{"StopOnMatch", e.StopOnMatch == r.StopOnMatch},
			field{"DryRun", e.DryRun == r.DryRun},
			field{"CronExpression", eqS(&e.CronExpression, r.CronExpression)},
			field{"TimeZoneId", eqS(&e.TimeZoneID, r.TimeZoneId)},
			field{"ConditionTreeJson", eqS(&e.ConditionTreeJSON, r.ConditionTreeJson)},
			field{"AdvancedSql", eqS(e.AdvancedSQL, r.EffectiveAdvancedSql())},
			field{"UseAdvancedSql", e.UseAdvancedSQL == r.UseAdvancedSql},
			field{"ActionsJson", eqS(&e.ActionsJSON, r.ActionsJson)},
			field{"TargetInstanceIdsJson", eqS(&e.TargetInstanceIDsJSON, r.TargetInstanceIdsJson)}))
	}
	return &ImportPreview{Changes: changes}, nil
}

func (s *Service) previewConfig(ctx context.Context, d *ConfigExportDto) (*ImportPreview, error) {
	changes := []ImportChange{}

	all, err := s.Store.AllInstances(ctx)
	if err != nil {
		return nil, err
	}
	instances := map[string]*domain.Instance{}
	for _, i := range all {
		if _, dup := instances[i.Name]; dup {
			return nil, duplicateKey(i.Name)
		}
		instances[i.Name] = i
	}
	if d.Instances == nil {
		return nil, dotnet.NullReference()
	}
	for _, i := range d.Instances {
		if i == nil {
			return nil, dotnet.NullReference()
		}
		if i.Name == nil {
			return nil, keyNull()
		}
		e, ok := instances[*i.Name]
		if !ok {
			changes = append(changes, ImportChange{Section: "Instance", Name: *i.Name, Kind: ChangeAdd, ChangedFields: []string{}})
			continue
		}
		st := e.SourceType.String()
		changes = append(changes, compare("Instance", *i.Name,
			field{"SourceType", eqS(&st, i.SourceType)},
			field{"BaseUrl", eqS(&e.BaseURL, i.BaseUrl)},
			field{"Enabled", e.Enabled == i.Enabled},
			field{"TimeoutSeconds", int32(e.TimeoutSeconds) == i.TimeoutSeconds},
			field{"VerifySsl", e.VerifySsl == i.VerifySsl},
			field{"ExtraConfigJson", eqS(e.ExtraConfigJSON, i.ExtraConfigJson)}))
	}

	allPaths, err := s.Store.AllStoragePaths(ctx)
	if err != nil {
		return nil, err
	}
	paths := map[string]*domain.StoragePathConfig{}
	for _, p := range allPaths {
		if _, dup := paths[p.Name]; dup {
			return nil, duplicateKey(p.Name)
		}
		paths[p.Name] = p
	}
	if d.StoragePaths == nil {
		return nil, dotnet.NullReference()
	}
	for _, sp := range d.StoragePaths {
		if sp == nil {
			return nil, dotnet.NullReference()
		}
		if sp.Name == nil {
			return nil, keyNull()
		}
		e, ok := paths[*sp.Name]
		if !ok {
			changes = append(changes, ImportChange{Section: "StoragePath", Name: *sp.Name, Kind: ChangeAdd, ChangedFields: []string{}})
			continue
		}
		changes = append(changes, compare("StoragePath", *sp.Name,
			field{"Path", eqS(&e.Path, sp.Path)},
			field{"Enabled", e.Enabled == sp.Enabled},
			field{"FolderSizeScanIntervalMinutes", int32(e.FolderSizeScanIntervalMinutes) == sp.FolderSizeScanIntervalMinutes}))
	}

	settings, err := s.Store.Settings(ctx)
	if err != nil {
		return nil, err
	}
	a := d.AppSettings
	if a == nil {
		return nil, dotnet.NullReference()
	}
	pl := settings.ParallelismLevel.String()
	changes = append(changes, compare("Settings", "App settings",
		field{"ParallelismLevel", eqS(&pl, a.ParallelismLevel)},
		field{"GlobalDryRun", settings.GlobalDryRun == a.GlobalDryRun},
		field{"GlobalKillSwitch", settings.GlobalKillSwitch == a.GlobalKillSwitch},
		field{"Theme", eqS(&settings.Theme, a.Theme)},
		field{"LogLevel", eqS(&settings.LogLevel, a.LogLevel)},
		field{"TimeZoneId", eqS(&settings.TimeZoneID, a.TimeZoneId)}))
	return &ImportPreview{Changes: changes}, nil
}
