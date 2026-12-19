package store

import (
	"context"

	"github.com/jgarza9788/torrentruler/internal/domain"
)

// Column lists are in EF's SELECT order (key first, then alphabetical).

// ---------- AppSettings ----------

const settingsCols = `"a"."Id", "a"."GlobalDryRun", "a"."GlobalKillSwitch", "a"."LogLevel", "a"."ParallelismLevel", "a"."SetupCompleted", "a"."Theme", "a"."TimeZoneId"`

func scanSettings(r []any) domain.AppSettings {
	return domain.AppSettings{ID: int(asInt(r[0])), GlobalDryRun: asInt(r[1]) != 0, GlobalKillSwitch: asInt(r[2]) != 0, LogLevel: asStr(r[3]),
		ParallelismLevel: domain.ParallelismLevel(int32(asInt(r[4]))), SetupCompleted: asInt(r[5]) != 0, Theme: asStr(r[6]), TimeZoneID: asStr(r[7])}
}

func settingsColumns(a *domain.AppSettings) []column {
	return []column{{"GlobalDryRun", b2i(a.GlobalDryRun)}, {"GlobalKillSwitch", b2i(a.GlobalKillSwitch)}, {"LogLevel", a.LogLevel},
		{"ParallelismLevel", int64(a.ParallelismLevel)}, {"SetupCompleted", b2i(a.SetupCompleted)}, {"Theme", a.Theme}, {"TimeZoneId", a.TimeZoneID}}
}

// Settings is AppSettings.Single(s => s.Id == 1).
func (s *Store) Settings(ctx context.Context) (domain.AppSettings, error) {
	rows, err := s.query(ctx, `SELECT `+settingsCols+` FROM "AppSettings" AS "a" WHERE "a"."Id" = 1 LIMIT 2`)
	if err != nil {
		return domain.AppSettings{}, err
	}
	if len(rows) == 0 {
		return domain.AppSettings{}, SequenceEmpty()
	}
	if len(rows) > 1 {
		return domain.AppSettings{}, SequenceMany()
	}
	return scanSettings(rows[0]), nil
}

// SettingsOrNil is SingleOrDefault(s => s.Id == 1).
func (s *Store) SettingsOrNil(ctx context.Context) (*domain.AppSettings, error) {
	rows, err := s.query(ctx, `SELECT `+settingsCols+` FROM "AppSettings" AS "a" WHERE "a"."Id" = 1 LIMIT 2`)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	if len(rows) > 1 {
		return nil, SequenceMany()
	}
	a := scanSettings(rows[0])
	return &a, nil
}

func (u *UnitOfWork) UpdateSettings(orig, cur *domain.AppSettings, nulls ...string) {
	u.update("AppSettings", int64(cur.ID), settingsColumns(orig), withNulls(settingsColumns(cur), nulls))
}

// ---------- Instances ----------

const instanceCols = `"i"."Id", "i"."ApiKeyProtected", "i"."BaseUrl", "i"."CreatedAt", "i"."Enabled", "i"."ExtraConfigJson", "i"."LastTestLatencyMs", "i"."LastTestMessage", "i"."LastTestSucceeded", "i"."LastTestedAt", "i"."Name", "i"."PasswordProtected", "i"."SourceType", "i"."TimeoutSeconds", "i"."UpdatedAt", "i"."Username", "i"."VerifySsl"`

func scanInstance(r []any) (*domain.Instance, error) {
	i := &domain.Instance{ID: int(asInt(r[0])), ApiKeyProtected: asStrP(r[1]), BaseURL: asStr(r[2]), Enabled: asInt(r[4]) != 0,
		ExtraConfigJSON: asStrP(r[5]), LastTestLatencyMs: asIntP(r[6]), LastTestMessage: asStrP(r[7]), LastTestSucceeded: asBoolP(r[8]),
		Name: asStr(r[10]), PasswordProtected: asStrP(r[11]), TimeoutSeconds: int(int32(asInt(r[13]))), Username: asStrP(r[15]), VerifySsl: asInt(r[16]) != 0}
	var err error
	if i.CreatedAt, err = parseDTO(r[3]); err != nil {
		return nil, err
	}
	if i.LastTestedAt, err = parseDTOP(r[9]); err != nil {
		return nil, err
	}
	st, err := parseEnumStr(r[12], domain.SourceTypeNames, "SourceType")
	if err != nil {
		return nil, err
	}
	i.SourceType = domain.SourceType(st)
	if i.UpdatedAt, err = parseDTO(r[14]); err != nil {
		return nil, err
	}
	return i, nil
}

func instanceColumns(i *domain.Instance) []column {
	return []column{{"ApiKeyProtected", strP(i.ApiKeyProtected)}, {"BaseUrl", i.BaseURL}, {"CreatedAt", dto(i.CreatedAt)}, {"Enabled", b2i(i.Enabled)},
		{"ExtraConfigJson", strP(i.ExtraConfigJSON)}, {"LastTestLatencyMs", intP(i.LastTestLatencyMs)}, {"LastTestMessage", strP(i.LastTestMessage)},
		{"LastTestSucceeded", boolP(i.LastTestSucceeded)}, {"LastTestedAt", dtoP(i.LastTestedAt)}, {"Name", i.Name},
		{"PasswordProtected", strP(i.PasswordProtected)}, {"SourceType", i.SourceType.String()}, {"TimeoutSeconds", int64(i.TimeoutSeconds)},
		{"UpdatedAt", dto(i.UpdatedAt)}, {"Username", strP(i.Username)}, {"VerifySsl", b2i(i.VerifySsl)}}
}

func (s *Store) instances(ctx context.Context, tail string, args ...any) ([]*domain.Instance, error) {
	rows, err := s.query(ctx, `SELECT `+instanceCols+` FROM "Instances" AS "i"`+tail, args...)
	if err != nil {
		return nil, err
	}
	out := []*domain.Instance{}
	for _, r := range rows {
		i, err := scanInstance(r)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, nil
}

// InstancesByName is Instances.OrderBy(i => i.Name).
func (s *Store) InstancesByName(ctx context.Context) ([]*domain.Instance, error) {
	return s.instances(ctx, ` ORDER BY "i"."Name"`)
}

// EnabledInstances is Instances.Where(i => i.Enabled).
func (s *Store) EnabledInstances(ctx context.Context) ([]*domain.Instance, error) {
	return s.instances(ctx, ` WHERE "i"."Enabled"`)
}

// AllInstances is Instances (table order).
func (s *Store) AllInstances(ctx context.Context) ([]*domain.Instance, error) {
	return s.instances(ctx, ``)
}

// InstanceByID is SingleOrDefault(i => i.Id == id) (nil when missing).
func (s *Store) InstanceByID(ctx context.Context, id int) (*domain.Instance, error) {
	l, err := s.instances(ctx, ` WHERE "i"."Id" = ? LIMIT 2`, int64(id))
	if err != nil || len(l) == 0 {
		return nil, err
	}
	if len(l) > 1 {
		return nil, SequenceMany()
	}
	return l[0], nil
}

// InstanceByName is SingleOrDefault(x => x.Name == name).
func (s *Store) InstanceByName(ctx context.Context, name string) (*domain.Instance, error) {
	l, err := s.instances(ctx, ` WHERE "i"."Name" = ? LIMIT 2`, name)
	if err != nil || len(l) == 0 {
		return nil, err
	}
	if len(l) > 1 {
		return nil, SequenceMany()
	}
	return l[0], nil
}

// CountInstances is Instances.Count(), or Count(i => i.Enabled).
func (s *Store) CountInstances(ctx context.Context, enabledOnly bool) (int, error) {
	return s.count(ctx, "Instances", enabledOnly)
}

func (s *Store) count(ctx context.Context, table string, enabledOnly bool) (int, error) {
	q := `SELECT COUNT(*) FROM "` + table + `" AS "t"`
	if enabledOnly {
		q += ` WHERE "t"."Enabled"`
	}
	rows, err := s.query(ctx, q)
	if err != nil {
		return 0, err
	}
	return int(asInt(rows[0][0])), nil
}

func (u *UnitOfWork) InsertInstance(i *domain.Instance, nulls ...string) {
	u.insert("Instances", int64(i.ID), withNulls(instanceColumns(i), nulls), func(id int64) { i.ID = int(id) })
}

func (u *UnitOfWork) UpdateInstance(orig, cur *domain.Instance, nulls ...string) {
	u.update("Instances", int64(cur.ID), instanceColumns(orig), withNulls(instanceColumns(cur), nulls))
}

func (u *UnitOfWork) DeleteInstance(i *domain.Instance) { u.delete("Instances", int64(i.ID)) }

// CloneInstance copies an entity so later edits can be diffed against the loaded values.
func CloneInstance(i *domain.Instance) *domain.Instance { c := *i; return &c }

// ---------- StoragePaths ----------

const storageCols = `"s"."Id", "s"."CreatedAt", "s"."Enabled", "s"."FolderSizeScanIntervalMinutes", "s"."Name", "s"."Path", "s"."UpdatedAt"`

func scanStorage(r []any) (*domain.StoragePathConfig, error) {
	p := &domain.StoragePathConfig{ID: int(asInt(r[0])), Enabled: asInt(r[2]) != 0, FolderSizeScanIntervalMinutes: int(int32(asInt(r[3]))),
		Name: asStr(r[4]), Path: asStr(r[5])}
	var err error
	if p.CreatedAt, err = parseDTO(r[1]); err != nil {
		return nil, err
	}
	if p.UpdatedAt, err = parseDTO(r[6]); err != nil {
		return nil, err
	}
	return p, nil
}

func storageColumns(p *domain.StoragePathConfig) []column {
	return []column{{"CreatedAt", dto(p.CreatedAt)}, {"Enabled", b2i(p.Enabled)}, {"FolderSizeScanIntervalMinutes", int64(p.FolderSizeScanIntervalMinutes)},
		{"Name", p.Name}, {"Path", p.Path}, {"UpdatedAt", dto(p.UpdatedAt)}}
}

func (s *Store) storagePaths(ctx context.Context, tail string, args ...any) ([]*domain.StoragePathConfig, error) {
	rows, err := s.query(ctx, `SELECT `+storageCols+` FROM "StoragePaths" AS "s"`+tail, args...)
	if err != nil {
		return nil, err
	}
	out := []*domain.StoragePathConfig{}
	for _, r := range rows {
		p, err := scanStorage(r)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func (s *Store) StoragePathsByName(ctx context.Context) ([]*domain.StoragePathConfig, error) {
	return s.storagePaths(ctx, ` ORDER BY "s"."Name"`)
}

func (s *Store) EnabledStoragePaths(ctx context.Context) ([]*domain.StoragePathConfig, error) {
	return s.storagePaths(ctx, ` WHERE "s"."Enabled"`)
}

// StoragePathNames is StoragePaths.Select(s => s.Name) (table order).
func (s *Store) StoragePathNames(ctx context.Context, ordered bool) ([]string, error) {
	q := `SELECT "s"."Name" FROM "StoragePaths" AS "s"`
	if ordered {
		q += ` ORDER BY "s"."Name"`
	}
	rows, err := s.query(ctx, q)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, r := range rows {
		out = append(out, asStr(r[0]))
	}
	return out, nil
}

func (s *Store) StoragePathByID(ctx context.Context, id int) (*domain.StoragePathConfig, error) {
	l, err := s.storagePaths(ctx, ` WHERE "s"."Id" = ? LIMIT 2`, int64(id))
	if err != nil || len(l) == 0 {
		return nil, err
	}
	return l[0], nil
}

func (s *Store) StoragePathByName(ctx context.Context, name string) (*domain.StoragePathConfig, error) {
	l, err := s.storagePaths(ctx, ` WHERE "s"."Name" = ? LIMIT 2`, name)
	if err != nil || len(l) == 0 {
		return nil, err
	}
	if len(l) > 1 {
		return nil, SequenceMany()
	}
	return l[0], nil
}

func (s *Store) CountStoragePaths(ctx context.Context) (int, error) {
	return s.count(ctx, "StoragePaths", false)
}

func (u *UnitOfWork) InsertStoragePath(p *domain.StoragePathConfig, nulls ...string) {
	u.insert("StoragePaths", int64(p.ID), withNulls(storageColumns(p), nulls), func(id int64) { p.ID = int(id) })
}

func (u *UnitOfWork) UpdateStoragePath(orig, cur *domain.StoragePathConfig, nulls ...string) {
	u.update("StoragePaths", int64(cur.ID), storageColumns(orig), withNulls(storageColumns(cur), nulls))
}

func (u *UnitOfWork) DeleteStoragePath(p *domain.StoragePathConfig) {
	u.delete("StoragePaths", int64(p.ID))
}

// ---------- Rules ----------

const ruleCols = `"r"."Id", "r"."ActionsJson", "r"."AdvancedSql", "r"."ConditionTreeJson", "r"."CreatedAt", "r"."CronExpression", "r"."Description", "r"."DryRun", "r"."Enabled", "r"."LastRunAt", "r"."Name", "r"."Priority", "r"."StopOnMatch", "r"."TargetInstanceIdsJson", "r"."TimeZoneId", "r"."UpdatedAt", "r"."UseAdvancedSql"`

func scanRule(r []any) (*domain.Rule, error) {
	x := &domain.Rule{ID: int(asInt(r[0])), ActionsJSON: asStr(r[1]), AdvancedSQL: asStrP(r[2]), ConditionTreeJSON: asStr(r[3]),
		CronExpression: asStr(r[5]), Description: asStrP(r[6]), DryRun: asInt(r[7]) != 0, Enabled: asInt(r[8]) != 0, Name: asStr(r[10]),
		Priority: int(int32(asInt(r[11]))), StopOnMatch: asInt(r[12]) != 0, TargetInstanceIDsJSON: asStr(r[13]), TimeZoneID: asStr(r[14]),
		UseAdvancedSQL: asInt(r[16]) != 0}
	var err error
	if x.CreatedAt, err = parseDTO(r[4]); err != nil {
		return nil, err
	}
	if x.LastRunAt, err = parseDTOP(r[9]); err != nil {
		return nil, err
	}
	if x.UpdatedAt, err = parseDTO(r[15]); err != nil {
		return nil, err
	}
	return x, nil
}

func ruleColumns(x *domain.Rule) []column {
	return []column{{"ActionsJson", x.ActionsJSON}, {"AdvancedSql", strP(x.AdvancedSQL)}, {"ConditionTreeJson", x.ConditionTreeJSON},
		{"CreatedAt", dto(x.CreatedAt)}, {"CronExpression", x.CronExpression}, {"Description", strP(x.Description)}, {"DryRun", b2i(x.DryRun)},
		{"Enabled", b2i(x.Enabled)}, {"LastRunAt", dtoP(x.LastRunAt)}, {"Name", x.Name}, {"Priority", int64(x.Priority)},
		{"StopOnMatch", b2i(x.StopOnMatch)}, {"TargetInstanceIdsJson", x.TargetInstanceIDsJSON}, {"TimeZoneId", x.TimeZoneID},
		{"UpdatedAt", dto(x.UpdatedAt)}, {"UseAdvancedSql", b2i(x.UseAdvancedSQL)}}
}

func (s *Store) rules(ctx context.Context, tail string, args ...any) ([]*domain.Rule, error) {
	rows, err := s.query(ctx, `SELECT `+ruleCols+` FROM "Rules" AS "r"`+tail, args...)
	if err != nil {
		return nil, err
	}
	out := []*domain.Rule{}
	for _, r := range rows {
		x, err := scanRule(r)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

func (s *Store) AllRules(ctx context.Context) ([]*domain.Rule, error) { return s.rules(ctx, ``) }

func (s *Store) EnabledRules(ctx context.Context) ([]*domain.Rule, error) {
	return s.rules(ctx, ` WHERE "r"."Enabled"`)
}

func (s *Store) RulesByName(ctx context.Context) ([]*domain.Rule, error) {
	return s.rules(ctx, ` ORDER BY "r"."Name"`)
}

func (s *Store) RulesByPriorityName(ctx context.Context) ([]*domain.Rule, error) {
	return s.rules(ctx, ` ORDER BY "r"."Priority", "r"."Name"`)
}

// RulesByIDs is Rules.Where(r => ids.Contains(r.Id)).OrderBy(Priority).ThenBy(Id).
func (s *Store) RulesByIDs(ctx context.Context, ids []int) ([]*domain.Rule, error) {
	return s.rules(ctx, ` WHERE "r"."Id" IN (SELECT "i"."value" FROM json_each(?) AS "i") ORDER BY "r"."Priority", "r"."Id"`, jsonIntList(ids))
}

func (s *Store) RuleByID(ctx context.Context, id int) (*domain.Rule, error) {
	l, err := s.rules(ctx, ` WHERE "r"."Id" = ? LIMIT 2`, int64(id))
	if err != nil || len(l) == 0 {
		return nil, err
	}
	return l[0], nil
}

func (s *Store) RuleByName(ctx context.Context, name string) (*domain.Rule, error) {
	l, err := s.rules(ctx, ` WHERE "r"."Name" = ? LIMIT 2`, name)
	if err != nil || len(l) == 0 {
		return nil, err
	}
	if len(l) > 1 {
		return nil, SequenceMany()
	}
	return l[0], nil
}

// RuleNameByID is Rules.Where(r => r.Id == id).Select(r => r.Name).SingleOrDefault().
func (s *Store) RuleNameByID(ctx context.Context, id int) (*string, error) {
	rows, err := s.query(ctx, `SELECT "r"."Name" FROM "Rules" AS "r" WHERE "r"."Id" = ? LIMIT 2`, int64(id))
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	n := asStr(rows[0][0])
	return &n, nil
}

// RuleExistsWithName / RuleExistsWithID are Rules.Any(...).
func (s *Store) RuleExistsWithName(ctx context.Context, name string) (bool, error) {
	rows, err := s.query(ctx, `SELECT EXISTS (SELECT 1 FROM "Rules" AS "r" WHERE "r"."Name" = ?)`, name)
	if err != nil {
		return false, err
	}
	return asInt(rows[0][0]) != 0, nil
}

func (s *Store) RuleExistsWithID(ctx context.Context, id int) (bool, error) {
	rows, err := s.query(ctx, `SELECT EXISTS (SELECT 1 FROM "Rules" AS "r" WHERE "r"."Id" = ?)`, int64(id))
	if err != nil {
		return false, err
	}
	return asInt(rows[0][0]) != 0, nil
}

// RuleNamesStartingWith is Rules.Where(r => r.Name.StartsWith(prefix)).Select(r => r.Name):
// SQLite LIKE, so ASCII letters match case-insensitively.
func (s *Store) RuleNamesStartingWith(ctx context.Context, prefix string) ([]string, error) {
	rows, err := s.query(ctx, `SELECT "r"."Name" FROM "Rules" AS "r" WHERE "r"."Name" LIKE ? ESCAPE '\'`, LikeStartsWith(prefix))
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, r := range rows {
		out = append(out, asStr(r[0]))
	}
	return out, nil
}

func (s *Store) CountRules(ctx context.Context, enabledOnly bool) (int, error) {
	return s.count(ctx, "Rules", enabledOnly)
}

func (u *UnitOfWork) InsertRule(x *domain.Rule, nulls ...string) {
	u.insert("Rules", int64(x.ID), withNulls(ruleColumns(x), nulls), func(id int64) { x.ID = int(id) })
}

func (u *UnitOfWork) UpdateRule(orig, cur *domain.Rule, nulls ...string) {
	u.update("Rules", int64(cur.ID), ruleColumns(orig), withNulls(ruleColumns(cur), nulls))
}

func (u *UnitOfWork) DeleteRule(x *domain.Rule) { u.delete("Rules", int64(x.ID)) }

func CloneRule(x *domain.Rule) *domain.Rule { c := *x; return &c }

// ---------- RunRecords ----------

const runCols = `"r"."Id", "r"."ActionsExecutedCount", "r"."ActionsFailedCount", "r"."ActionsSkippedCount", "r"."DetailsJson", "r"."ErrorMessage", "r"."FinishedAt", "r"."MatchedCount", "r"."Outcome", "r"."RuleId", "r"."StartedAt", "r"."WasDryRun"`

func scanRun(r []any) (*domain.RunRecord, error) {
	x := &domain.RunRecord{ID: asInt(r[0]), ActionsExecutedCount: int(int32(asInt(r[1]))), ActionsFailedCount: int(int32(asInt(r[2]))),
		ActionsSkippedCount: int(int32(asInt(r[3]))), DetailsJSON: asStrP(r[4]), ErrorMessage: asStrP(r[5]), MatchedCount: int(int32(asInt(r[7]))),
		RuleID: int(int32(asInt(r[9]))), WasDryRun: asInt(r[11]) != 0}
	var err error
	if x.FinishedAt, err = parseDTOP(r[6]); err != nil {
		return nil, err
	}
	o, err := parseEnumStr(r[8], domain.RunOutcomeNames, "RunOutcome")
	if err != nil {
		return nil, err
	}
	x.Outcome = domain.RunOutcome(o)
	if x.StartedAt, err = parseDTO(r[10]); err != nil {
		return nil, err
	}
	return x, nil
}

func runColumns(x *domain.RunRecord) []column {
	return []column{{"ActionsExecutedCount", int64(x.ActionsExecutedCount)}, {"ActionsFailedCount", int64(x.ActionsFailedCount)},
		{"ActionsSkippedCount", int64(x.ActionsSkippedCount)}, {"DetailsJson", strP(x.DetailsJSON)}, {"ErrorMessage", strP(x.ErrorMessage)},
		{"FinishedAt", dtoP(x.FinishedAt)}, {"MatchedCount", int64(x.MatchedCount)}, {"Outcome", x.Outcome.String()}, {"RuleId", int64(x.RuleID)},
		{"StartedAt", dto(x.StartedAt)}, {"WasDryRun", b2i(x.WasDryRun)}}
}

func (s *Store) runs(ctx context.Context, tail string, args ...any) ([]*domain.RunRecord, error) {
	rows, err := s.query(ctx, `SELECT `+runCols+` FROM "RunRecords" AS "r"`+tail, args...)
	if err != nil {
		return nil, err
	}
	out := []*domain.RunRecord{}
	for _, r := range rows {
		x, err := scanRun(r)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

// LatestRuns is RunRecords.OrderByDescending(r => r.Id).Take(n).
func (s *Store) LatestRuns(ctx context.Context, n int) ([]*domain.RunRecord, error) {
	return s.runs(ctx, ` ORDER BY "r"."Id" DESC LIMIT ?`, int64(n))
}

// LatestRunForRule is RunRecords.Where(RuleId == id).OrderByDescending(Id).FirstOrDefault().
func (s *Store) LatestRunForRule(ctx context.Context, ruleID int) (*domain.RunRecord, error) {
	l, err := s.runs(ctx, ` WHERE "r"."RuleId" = ? ORDER BY "r"."Id" DESC LIMIT 1`, int64(ruleID))
	if err != nil || len(l) == 0 {
		return nil, err
	}
	return l[0], nil
}

// LastRunPerRule is the GroupBy(RuleId).Max(Id) ids, then those runs keyed by RuleId.
func (s *Store) LastRunPerRule(ctx context.Context) (map[int]*domain.RunRecord, error) {
	rows, err := s.query(ctx, `SELECT MAX("r"."Id") FROM "RunRecords" AS "r" GROUP BY "r"."RuleId"`)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, r := range rows {
		ids = append(ids, asInt(r[0]))
	}
	l, err := s.runs(ctx, ` WHERE "r"."Id" IN (SELECT "i"."value" FROM json_each(?) AS "i")`, jsonInt64List(ids))
	if err != nil {
		return nil, err
	}
	out := map[int]*domain.RunRecord{}
	for _, x := range l {
		if _, dup := out[x.RuleID]; dup {
			return nil, dupKey(x.RuleID)
		}
		out[x.RuleID] = x
	}
	return out, nil
}

func (u *UnitOfWork) InsertRun(x *domain.RunRecord) {
	u.insert("RunRecords", x.ID, runColumns(x), func(id int64) { x.ID = id })
}

// ---------- PathMappingRules ----------

const mappingCols = `"p"."Id", "p"."CanonicalPrefix", "p"."CreatedAt", "p"."Enabled", "p"."SourcePrefix"`

func scanMapping(r []any) (*domain.PathMappingRule, error) {
	m := &domain.PathMappingRule{ID: int(asInt(r[0])), CanonicalPrefix: asStr(r[1]), Enabled: asInt(r[3]) != 0, SourcePrefix: asStr(r[4])}
	var err error
	m.CreatedAt, err = parseDTO(r[2])
	return m, err
}

func mappingColumns(m *domain.PathMappingRule) []column {
	return []column{{"CanonicalPrefix", m.CanonicalPrefix}, {"CreatedAt", dto(m.CreatedAt)}, {"Enabled", b2i(m.Enabled)}, {"SourcePrefix", m.SourcePrefix}}
}

func (s *Store) mappings(ctx context.Context, tail string, args ...any) ([]*domain.PathMappingRule, error) {
	rows, err := s.query(ctx, `SELECT `+mappingCols+` FROM "PathMappingRules" AS "p"`+tail, args...)
	if err != nil {
		return nil, err
	}
	out := []*domain.PathMappingRule{}
	for _, r := range rows {
		m, err := scanMapping(r)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

func (s *Store) EnabledPathMappings(ctx context.Context) ([]*domain.PathMappingRule, error) {
	return s.mappings(ctx, ` WHERE "p"."Enabled"`)
}

func (s *Store) PathMappingsByID(ctx context.Context) ([]*domain.PathMappingRule, error) {
	return s.mappings(ctx, ` ORDER BY "p"."Id"`)
}

func (s *Store) PathMappingByID(ctx context.Context, id int) (*domain.PathMappingRule, error) {
	l, err := s.mappings(ctx, ` WHERE "p"."Id" = ? LIMIT 1`, int64(id))
	if err != nil || len(l) == 0 {
		return nil, err
	}
	return l[0], nil
}

func (u *UnitOfWork) InsertPathMapping(m *domain.PathMappingRule) {
	u.insert("PathMappingRules", int64(m.ID), mappingColumns(m), func(id int64) { m.ID = int(id) })
}

func (u *UnitOfWork) UpdatePathMapping(orig, cur *domain.PathMappingRule) {
	u.update("PathMappingRules", int64(cur.ID), mappingColumns(orig), mappingColumns(cur))
}

func (u *UnitOfWork) DeletePathMapping(m *domain.PathMappingRule) {
	u.delete("PathMappingRules", int64(m.ID))
}

// ---------- Users ----------

const userCols = `"u"."Id", "u"."CreatedAt", "u"."LastLoginAt", "u"."PasswordHash", "u"."Username"`

func scanUser(r []any) (*domain.User, error) {
	x := &domain.User{ID: int(asInt(r[0])), PasswordHash: asStr(r[3]), Username: asStr(r[4])}
	var err error
	if x.CreatedAt, err = parseDTO(r[1]); err != nil {
		return nil, err
	}
	x.LastLoginAt, err = parseDTOP(r[2])
	return x, err
}

func userColumns(x *domain.User) []column {
	return []column{{"CreatedAt", dto(x.CreatedAt)}, {"LastLoginAt", dtoP(x.LastLoginAt)}, {"PasswordHash", x.PasswordHash}, {"Username", x.Username}}
}

func (s *Store) users(ctx context.Context, tail string, args ...any) ([]*domain.User, error) {
	rows, err := s.query(ctx, `SELECT `+userCols+` FROM "Users" AS "u"`+tail, args...)
	if err != nil {
		return nil, err
	}
	out := []*domain.User{}
	for _, r := range rows {
		x, err := scanUser(r)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

// AnyUser is Users.Any().
func (s *Store) AnyUser(ctx context.Context) (bool, error) {
	rows, err := s.query(ctx, `SELECT EXISTS (SELECT 1 FROM "Users" AS "u")`)
	if err != nil {
		return false, err
	}
	return asInt(rows[0][0]) != 0, nil
}

// UserExists is Users.Any(u => u.Username == name).
func (s *Store) UserExists(ctx context.Context, name string) (bool, error) {
	rows, err := s.query(ctx, `SELECT EXISTS (SELECT 1 FROM "Users" AS "u" WHERE "u"."Username" = ?)`, name)
	if err != nil {
		return false, err
	}
	return asInt(rows[0][0]) != 0, nil
}

// UserByName is SingleOrDefault(u => u.Username == name).
func (s *Store) UserByName(ctx context.Context, name string) (*domain.User, error) {
	l, err := s.users(ctx, ` WHERE "u"."Username" = ? LIMIT 2`, name)
	if err != nil || len(l) == 0 {
		return nil, err
	}
	if len(l) > 1 {
		return nil, SequenceMany()
	}
	return l[0], nil
}

// UserByID is Single(u => u.Id == id).
func (s *Store) UserByID(ctx context.Context, id int) (*domain.User, error) {
	l, err := s.users(ctx, ` WHERE "u"."Id" = ? LIMIT 2`, int64(id))
	if err != nil {
		return nil, err
	}
	if len(l) == 0 {
		return nil, SequenceEmpty()
	}
	return l[0], nil
}

func (u *UnitOfWork) InsertUser(x *domain.User) {
	u.insert("Users", int64(x.ID), userColumns(x), func(id int64) { x.ID = int(id) })
}

func (u *UnitOfWork) UpdateUser(orig, cur *domain.User) {
	u.update("Users", int64(cur.ID), userColumns(orig), userColumns(cur))
}

// InstanceRefs is db.Instances.Select(i => new { i.Id, i.Name, i.SourceType }): only those
// three fields are set.
func (s *Store) InstanceRefs(ctx context.Context) ([]*domain.Instance, error) {
	rows, err := s.query(ctx, `SELECT "i"."Id", "i"."Name", "i"."SourceType" FROM "Instances" AS "i"`)
	if err != nil {
		return nil, err
	}
	out := []*domain.Instance{}
	for _, r := range rows {
		st, err := parseEnumStr(r[2], domain.SourceTypeNames, "SourceType")
		if err != nil {
			return nil, err
		}
		out = append(out, &domain.Instance{ID: int(asInt(r[0])), Name: asStr(r[1]), SourceType: domain.SourceType(st)})
	}
	return out, nil
}

// withNulls writes SQL NULL to the named columns: a .NET null assigned to a non-nullable
// string property, which SQLite then rejects (NOT NULL constraint) on SaveChanges.
func withNulls(cols []column, nulls []string) []column {
	for _, n := range nulls {
		for i := range cols {
			if cols[i].name == n {
				cols[i].val = nil
			}
		}
	}
	return cols
}

// AllStoragePaths is StoragePaths (table order).
func (s *Store) AllStoragePaths(ctx context.Context) ([]*domain.StoragePathConfig, error) {
	return s.storagePaths(ctx, ``)
}
