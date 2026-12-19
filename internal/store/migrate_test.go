package store

import (
	"context"
	"path/filepath"
	"testing"
)

// Ported from AdvancedSqlMigrationTests: upgrading a database written before advanced SQL
// became a full query keeps every rule working.
func TestMigrate_ConvertsLegacyWhereClauses_AndLeavesBasicRulesAlone(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "torrentruler-migration.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.migrateTo(ctx, "20260907190021_RemoveStreamystatsInstances"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `
INSERT INTO Rules (Name, Enabled, Priority, StopOnMatch, DryRun, CronExpression, TimeZoneId, ConditionTreeJson,
                   AdvancedSqlWhere, UseAdvancedSql, ActionsJson, TargetInstanceIdsJson, CreatedAt, UpdatedAt)
VALUES ('A', 1, 0, 0, 0, '* * * * *', 'UTC', '{}', 't.ratio > 2', 1, '[]', '[]', '2026-01-01', '2026-01-01'),
       ('B', 1, 0, 0, 0, '* * * * *', 'UTC', '{}', '   ',         0, '[]', '[]', '2026-01-01', '2026-01-01'),
       ('C', 1, 0, 0, 0, '* * * * *', 'UTC', '{}', NULL,          0, '[]', '[]', '2026-01-01', '2026-01-01');`); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	type row struct {
		sql *string
		adv bool
	}
	got := map[string]row{}
	rows, err := s.db.QueryContext(ctx, "SELECT Name, AdvancedSql, UseAdvancedSql FROM Rules")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var r row
		if err := rows.Scan(&name, &r.sql, &r.adv); err != nil {
			t.Fatal(err)
		}
		got[name] = r
	}
	if a := got["A"]; a.sql == nil || *a.sql != "SELECT DISTINCT t.instance_id AS instance_id, t.hash AS torrent_hash\nFROM qbittorrent t\nWHERE t.ratio > 2" || !a.adv {
		t.Errorf("A: %v", a)
	}
	if b := got["B"]; b.sql == nil || *b.sql != "   " || b.adv {
		t.Errorf("B: %v", b)
	}
	if c := got["C"]; c.sql != nil || c.adv {
		t.Errorf("C: %v", c)
	}
}
