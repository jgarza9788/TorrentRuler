package store

import (
	"context"
	"os"
	"time"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// migration is one EF migration: its id and the statements EF runs for it (inside one
// transaction, followed by the history insert).
type migration struct {
	id    string
	stmts []string
}

const productVersion = "9.0.0"

var migrations = []migration{
	{"20260905034554_InitialCreate", []string{
		`CREATE TABLE "AppSettings" (
    "Id" INTEGER NOT NULL CONSTRAINT "PK_AppSettings" PRIMARY KEY AUTOINCREMENT,
    "ParallelismLevel" INTEGER NOT NULL,
    "GlobalDryRun" INTEGER NOT NULL,
    "GlobalKillSwitch" INTEGER NOT NULL,
    "Theme" TEXT NOT NULL,
    "LogLevel" TEXT NOT NULL,
    "TimeZoneId" TEXT NOT NULL,
    "SetupCompleted" INTEGER NOT NULL
);`,
		`CREATE TABLE "Instances" (
    "Id" INTEGER NOT NULL CONSTRAINT "PK_Instances" PRIMARY KEY AUTOINCREMENT,
    "Name" TEXT NOT NULL,
    "SourceType" TEXT NOT NULL,
    "BaseUrl" TEXT NOT NULL,
    "ApiKeyProtected" TEXT NULL,
    "Username" TEXT NULL,
    "PasswordProtected" TEXT NULL,
    "Enabled" INTEGER NOT NULL,
    "TimeoutSeconds" INTEGER NOT NULL,
    "VerifySsl" INTEGER NOT NULL,
    "ExtraConfigJson" TEXT NULL,
    "CreatedAt" TEXT NOT NULL,
    "UpdatedAt" TEXT NOT NULL
);`,
		`CREATE TABLE "Rules" (
    "Id" INTEGER NOT NULL CONSTRAINT "PK_Rules" PRIMARY KEY AUTOINCREMENT,
    "Name" TEXT NOT NULL,
    "Description" TEXT NULL,
    "Enabled" INTEGER NOT NULL,
    "Priority" INTEGER NOT NULL,
    "StopOnMatch" INTEGER NOT NULL,
    "DryRun" INTEGER NOT NULL,
    "CronExpression" TEXT NOT NULL,
    "TimeZoneId" TEXT NOT NULL,
    "ConditionTreeJson" TEXT NOT NULL,
    "AdvancedSqlWhere" TEXT NULL,
    "UseAdvancedSql" INTEGER NOT NULL,
    "ActionsJson" TEXT NOT NULL,
    "TargetInstanceIdsJson" TEXT NOT NULL,
    "CreatedAt" TEXT NOT NULL,
    "UpdatedAt" TEXT NOT NULL
);`,
		`CREATE TABLE "RunRecords" (
    "Id" INTEGER NOT NULL CONSTRAINT "PK_RunRecords" PRIMARY KEY AUTOINCREMENT,
    "RuleId" INTEGER NOT NULL,
    "StartedAt" TEXT NOT NULL,
    "FinishedAt" TEXT NULL,
    "Outcome" TEXT NOT NULL,
    "MatchedCount" INTEGER NOT NULL,
    "ActionsExecutedCount" INTEGER NOT NULL,
    "ActionsSkippedCount" INTEGER NOT NULL,
    "ActionsFailedCount" INTEGER NOT NULL,
    "WasDryRun" INTEGER NOT NULL,
    "ErrorMessage" TEXT NULL,
    "DetailsJson" TEXT NULL
);`,
		`CREATE TABLE "StoragePaths" (
    "Id" INTEGER NOT NULL CONSTRAINT "PK_StoragePaths" PRIMARY KEY AUTOINCREMENT,
    "Name" TEXT NOT NULL,
    "Path" TEXT NOT NULL,
    "Enabled" INTEGER NOT NULL,
    "FolderSizeScanIntervalMinutes" INTEGER NOT NULL,
    "CreatedAt" TEXT NOT NULL,
    "UpdatedAt" TEXT NOT NULL
);`,
		`INSERT INTO "AppSettings" ("Id", "GlobalDryRun", "GlobalKillSwitch", "LogLevel", "ParallelismLevel", "SetupCompleted", "Theme", "TimeZoneId")
VALUES (1, 0, 0, 'Information', 1, 0, 'system', 'UTC');`,
		`CREATE UNIQUE INDEX "IX_Instances_Name" ON "Instances" ("Name");`,
		`CREATE INDEX "IX_Rules_Priority" ON "Rules" ("Priority");`,
		`CREATE INDEX "IX_RunRecords_RuleId" ON "RunRecords" ("RuleId");`,
		`CREATE INDEX "IX_RunRecords_StartedAt" ON "RunRecords" ("StartedAt");`,
		`CREATE UNIQUE INDEX "IX_StoragePaths_Name" ON "StoragePaths" ("Name");`,
	}},
	{"20260905035714_AddUsers", []string{
		`CREATE TABLE "Users" (
    "Id" INTEGER NOT NULL CONSTRAINT "PK_Users" PRIMARY KEY AUTOINCREMENT,
    "Username" TEXT NOT NULL,
    "PasswordHash" TEXT NOT NULL,
    "CreatedAt" TEXT NOT NULL,
    "LastLoginAt" TEXT NULL
);`,
		`CREATE UNIQUE INDEX "IX_Users_Username" ON "Users" ("Username");`,
	}},
	{"20260905042118_AddPathMappingRules", []string{
		`CREATE TABLE "PathMappingRules" (
    "Id" INTEGER NOT NULL CONSTRAINT "PK_PathMappingRules" PRIMARY KEY AUTOINCREMENT,
    "SourcePrefix" TEXT NOT NULL,
    "CanonicalPrefix" TEXT NOT NULL,
    "Enabled" INTEGER NOT NULL,
    "CreatedAt" TEXT NOT NULL
);`,
	}},
	{"20260905044444_AddRuleLastRunAt", []string{
		`ALTER TABLE "Rules" ADD "LastRunAt" TEXT NULL;`,
	}},
	{"20260907190021_RemoveStreamystatsInstances", []string{
		`DELETE FROM Instances WHERE SourceType = 'Streamystats';`,
	}},
	{"20261008173112_RenameAdvancedSqlWhereToAdvancedSql", []string{
		`ALTER TABLE "Rules" RENAME COLUMN "AdvancedSqlWhere" TO "AdvancedSql";`,
		`UPDATE Rules SET AdvancedSql = 'SELECT DISTINCT t.instance_id AS instance_id, t.hash AS torrent_hash' || char(10) || 'FROM qbittorrent t' || char(10) || 'WHERE ' || trim(AdvancedSql) WHERE AdvancedSql IS NOT NULL AND trim(AdvancedSql) <> '';`,
	}},
	{"20261008175709_AddInstanceLastTest", []string{
		`ALTER TABLE "Instances" ADD "LastTestLatencyMs" INTEGER NULL;`,
		`ALTER TABLE "Instances" ADD "LastTestMessage" TEXT NULL;`,
		`ALTER TABLE "Instances" ADD "LastTestSucceeded" INTEGER NULL;`,
		`ALTER TABLE "Instances" ADD "LastTestedAt" TEXT NULL;`,
	}},
}

// MigrationIDs lists every migration this build knows, oldest first.
func MigrationIDs() []string {
	ids := make([]string, len(migrations))
	for i, m := range migrations {
		ids[i] = m.id
	}
	return ids
}

// Migrate is Database.Migrate() with EF Core 9's SQLite provider: create the file (in WAL
// mode) if missing, take the __EFMigrationsLock lock, create the history table, apply each
// pending migration in its own transaction, release the lock.
func (s *Store) Migrate(ctx context.Context) error { return s.migrateTo(ctx, "") }

// migrateTo is IMigrator.Migrate(target) for an upgrade: apply pending migrations up to and
// including target ("" = all of them).
func (s *Store) migrateTo(ctx context.Context, target string) error {
	if _, err := os.Stat(s.path); err != nil {
		if _, err := s.db.ExecContext(ctx, "PRAGMA journal_mode = 'wal';"); err != nil {
			return wrapQuery(err)
		}
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return wrapQuery(err)
	}
	defer conn.Close()

	exists := func(table string) (bool, error) {
		var n int64
		err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM "sqlite_master" WHERE "name" = '`+table+`' AND "type" = 'table';`).Scan(&n)
		return n != 0, err
	}
	ok, err := exists("__EFMigrationsLock")
	if err != nil {
		return wrapQuery(err)
	}
	if !ok {
		if _, err := conn.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS \"__EFMigrationsLock\" (\r\n    \"Id\" INTEGER NOT NULL CONSTRAINT \"PK___EFMigrationsLock\" PRIMARY KEY,\r\n    \"Timestamp\" TEXT NOT NULL\r\n);"); err != nil {
			return wrapQuery(err)
		}
	}
	retry := time.Second
	for {
		var changes int64
		ts := FormatDTO(dotnet.UtcNow())
		if _, err := conn.ExecContext(ctx, `INSERT OR IGNORE INTO "__EFMigrationsLock"("Id", "Timestamp") VALUES(1, '`+ts+`');`); err != nil {
			return wrapQuery(err)
		}
		if err := conn.QueryRowContext(ctx, "SELECT changes();").Scan(&changes); err != nil {
			return wrapQuery(err)
		}
		if changes == 1 {
			break
		}
		select {
		case <-time.After(retry):
		case <-ctx.Done():
			return dotnet.NewException("OperationCanceledException", dotnet.OperationCanceledMsg)
		}
		if retry < time.Minute {
			retry += retry
		}
	}
	defer conn.ExecContext(context.Background(), `DELETE FROM "__EFMigrationsLock"`)

	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS "__EFMigrationsHistory" (
    "MigrationId" TEXT NOT NULL CONSTRAINT "PK___EFMigrationsHistory" PRIMARY KEY,
    "ProductVersion" TEXT NOT NULL
);`); err != nil {
		return wrapQuery(err)
	}
	applied := map[string]bool{}
	rows, err := conn.QueryContext(ctx, `SELECT "MigrationId", "ProductVersion"
FROM "__EFMigrationsHistory"
ORDER BY "MigrationId";`)
	if err != nil {
		return wrapQuery(err)
	}
	for rows.Next() {
		var id, ver string
		rows.Scan(&id, &ver)
		applied[id] = true
	}
	rows.Close()

	for _, m := range migrations {
		if applied[m.id] {
			continue
		}
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return wrapQuery(err)
		}
		for _, st := range m.stmts {
			if _, err := tx.ExecContext(ctx, st); err != nil {
				tx.Rollback()
				return wrapQuery(err)
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO "__EFMigrationsHistory" ("MigrationId", "ProductVersion")
VALUES ('`+m.id+`', '`+productVersion+`');`); err != nil {
			tx.Rollback()
			return wrapQuery(err)
		}
		if err := tx.Commit(); err != nil {
			return wrapQuery(err)
		}
		if m.id == target {
			break
		}
	}
	return nil
}
