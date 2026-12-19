package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/jgarza9788/torrentruler/internal/configport"
	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/snapshot"
)

// Ported from BenchmarkTests and ExampleRulesTests.

var benchCategories = []string{"linux", "tv", "movies", "music", "archived", "priority", "downloads"}
var benchStates = []string{"downloading", "uploading", "pausedUP", "stalledUP", "error"}

// The snapshot + compiler stay well under a second at ~10,000 torrents and ~50 rules.
func TestBenchmark_TenThousandTorrents_FiftyRules_EvaluateWellUnderOneSecond(t *testing.T) {
	if testing.Short() {
		t.Skip("benchmark")
	}
	base := time.Now().UTC()
	torrents := make([]domain.TorrentRecord, 0, 10_000)
	for i := 0; i < 10_000; i++ {
		r := torrent(1, "bench", fmt.Sprintf("hash-%06d", i), "Torrent "+strconv.Itoa(i))
		r.Category = p(benchCategories[i%len(benchCategories)])
		if i%5 == 0 {
			r.Tags = []string{"verified"}
		}
		r.ContentPath = p(fmt.Sprintf("/downloads/torrent-%d/file.mkv", i))
		r.SavePath = p("/downloads")
		r.SizeBytes = int64(i%50+1) * 1_000_000_000
		r.Progress = 1.0
		if i%10 == 0 {
			r.Progress = 0.5
		}
		r.State = p(benchStates[i%len(benchStates)])
		r.DownloadedBytes = int64(i%50+1) * 1_000_000_000
		r.UploadedBytes = int64(i) * 1_000_000
		r.Ratio = float64(i%10) / 2.0
		added, completed := base.AddDate(0, 0, -(i%400)), base.AddDate(0, 0, -(i%300))
		r.AddedOn, r.CompletionOn = &added, &completed
		torrents = append(torrents, r)
	}
	history := make([]domain.WatchHistoryRecord, 0, 2_000)
	for i := 0; i < 2_000; i++ {
		tor := torrents[i*(len(torrents)/2_000)]
		user := "bob"
		if i%2 == 0 {
			user = "alice"
		}
		watched, pct := base.AddDate(0, 0, -(i%200)), 100.0
		history = append(history, domain.WatchHistoryRecord{InstanceID: 2, InstanceName: "bench-tautulli", SourceType: domain.Tautulli,
			MediaTitle: tor.Name, FilePath: tor.ContentPath, UserName: &user, WatchedAt: &watched, PercentComplete: &pct})
	}
	db := newSnapshot(t, snapshot.Input{Torrents: torrents, WatchHistory: history})

	var rules []domain.ConditionNode
	for i := 0; i < 50; i++ {
		switch i % 5 {
		case 0:
			rules = append(rules, cmp("qbittorrent.*.category", domain.OpEq, el(t, strconv.Quote(benchCategories[i%len(benchCategories)]))))
		case 1:
			rules = append(rules, &domain.GroupNode{Operator: domain.And, Children: []domain.ConditionNode{
				cmp("qbittorrent.*.state", domain.OpEq, el(t, strconv.Quote(benchStates[i%len(benchStates)]))),
				cmp("qbittorrent.*.size_gb", domain.OpGt, el(t, "5.0"))}})
		case 2:
			rules = append(rules, &domain.GroupNode{Operator: domain.Or, Children: []domain.ConditionNode{
				cmp("qbittorrent.*.category", domain.OpEq, el(t, `"linux"`)),
				cmp("qbittorrent.*.category", domain.OpEq, el(t, `"tv"`))}})
		case 3:
			rules = append(rules, &domain.ExistsNode{Source: p("tautulli.*"), Negate: true,
				Condition: cmp("tautulli.*.days_since_watched", domain.OpLte, el(t, "90.0"))})
		case 4:
			// A correlated scalar subquery per outer row: the shape most at risk of losing the index seek.
			rules = append(rules, cmp("tautulli.*.play_count", domain.OpEq, el(t, "0")))
		}
	}

	start := time.Now()
	total := 0
	for _, tree := range rules {
		total += len(runCompiled(t, db, mustCompile(t, tree)))
	}
	elapsed := time.Since(start)
	t.Logf("50 rules over 10,000 torrents: %dms, %d matches", elapsed.Milliseconds(), total)
	if elapsed >= time.Second {
		t.Errorf("50 rule evaluations over 10,000 torrents took %dms, expected well under 1000ms.", elapsed.Milliseconds())
	}
	if total == 0 {
		t.Error("no rule matched anything, which makes the timing meaningless")
	}
}

func loadExampleRules(t *testing.T) *configport.RulesExportDto {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "examples", "example-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	dto, err := configport.DeserializeRules(string(data), configport.JSON)
	if err != nil || dto == nil {
		t.Fatal(err)
	}
	return dto
}

// examples/example-rules.json parses, compiles and validates the way a real import would.
func TestExampleRules_AllParseCompileAndValidate(t *testing.T) {
	dto := loadExampleRules(t)
	if n := len(dto.Rules); n < 5 || n > 10 {
		t.Fatalf("%d rules", n)
	}
	names := map[string]bool{}
	for _, r := range dto.Rules {
		name := domain.Str(r.Name)
		if names[name] {
			t.Errorf("duplicate name %s", name)
		}
		names[name] = true
		if r.UseAdvancedSql {
			t.Errorf("%s: examples should use the visual condition tree, not advanced SQL.", name)
		}
		tree, err := domain.ParseConditionNode(domain.Str(r.ConditionTreeJson))
		if err != nil || tree == nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if q := mustCompile(t, tree); domain.IsNullOrWhiteSpace(q.SQL) {
			t.Errorf("%s: empty SQL", name)
		}
		actions, isNull, err := domain.ParseActions(domain.Str(r.ActionsJson))
		if err != nil || isNull || len(actions) == 0 {
			t.Errorf("%s: actions %v %v", name, actions, err)
		}
		if _, isNull, err := domain.ParseIntList(domain.Str(r.TargetInstanceIdsJson)); err != nil || isNull {
			t.Errorf("%s: targets %v", name, err)
		}
		if !r.DryRun {
			t.Errorf("%s: example rules must ship with DryRun=true so importing them never immediately acts on real torrents.", name)
		}
		res, err := ValidateCron(r.CronExpression, r.TimeZoneId)
		if err != nil || !res.IsValid {
			t.Errorf("%s: %s %v", name, domain.Str(res.ErrorMessage), err)
		}
	}
}
