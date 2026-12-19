package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
)

// Ported from ActionExecutorTests.

func qbtConn() map[int]*domain.SourceConnectionInfo {
	return map[int]*domain.SourceConnectionInfo{1: {InstanceID: 1, InstanceName: "qbt", SourceType: domain.Qbittorrent,
		BaseURL: "http://qbt.local", TimeoutSeconds: 30, VerifySSL: true}}
}

func matchesOf(hs ...string) []MatchedTorrent {
	var m []MatchedTorrent
	for _, h := range hs {
		m = append(m, MatchedTorrent{1, h})
	}
	return m
}

func execute(t *testing.T, e *ActionExecutor, actions []domain.ActionDefinition, inst map[int]*domain.SourceConnectionInfo, m []MatchedTorrent, dry bool) *ActionExecutionSummary {
	t.Helper()
	s, err := e.Execute(context.Background(), actions, inst, m, dry)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func only(t *testing.T, s *ActionExecutionSummary, o ActionOutcome) ActionResult {
	t.Helper()
	var found []ActionResult
	for _, r := range s.Results {
		if r.Outcome == o {
			found = append(found, r)
		}
	}
	if len(found) != 1 {
		t.Fatalf("outcome %d: %+v", o, s.Results)
	}
	return found[0]
}

func callsAre(t *testing.T, f *fakeQbt, want ...string) {
	t.Helper()
	if !eqStrings(f.calls, want) && !(len(f.calls) == 0 && len(want) == 0) {
		t.Fatalf("calls %v, want %v", f.calls, want)
	}
}

func st(h string) *domain.QbtTorrentState { return &domain.QbtTorrentState{Hash: h, Tags: []string{}} }

func TestActions_AddTags_SkipsTorrentsAlreadyTagged_AppliesOnlyToOthers(t *testing.T) {
	f := newFakeQbt()
	f.state["already-tagged"] = &domain.QbtTorrentState{Hash: "already-tagged", Tags: []string{"done"}}
	f.state["needs-tag"] = st("needs-tag")
	s := execute(t, NewActionExecutor(f), []domain.ActionDefinition{&domain.AddTagsAction{Tags: []*string{p("done")}}},
		qbtConn(), matchesOf("already-tagged", "needs-tag"), false)
	if only(t, s, OutcomeSkippedAlreadyMatching).TorrentHash != "already-tagged" || only(t, s, OutcomeApplied).TorrentHash != "needs-tag" {
		t.Fatal(s.Results)
	}
	callsAre(t, f, "AddTags:needs-tag:done")
}

func TestActions_RunningSameActionTwice_SecondRunIsANoOp(t *testing.T) {
	f := newFakeQbt()
	f.state["h1"] = st("h1")
	e := NewActionExecutor(f)
	acts := []domain.ActionDefinition{&domain.SetCategoryAction{Category: p("archived")}}
	if s := execute(t, e, acts, qbtConn(), matchesOf("h1"), false); s.AppliedCount() != 1 || len(f.calls) != 1 {
		t.Fatal(s.Results, f.calls)
	}
	if s := execute(t, e, acts, qbtConn(), matchesOf("h1"), false); s.AppliedCount() != 0 || s.SkippedCount() != 1 || len(f.calls) != 1 {
		t.Fatal(s.Results, f.calls)
	}
}

func TestActions_RemoveTags_SkipsTorrentsWithoutTheTag(t *testing.T) {
	f := newFakeQbt()
	f.state["h1"] = st("h1")
	s := execute(t, NewActionExecutor(f), []domain.ActionDefinition{&domain.RemoveTagsAction{Tags: []*string{p("stale")}}}, qbtConn(), matchesOf("h1"), false)
	if s.SkippedCount() != 1 {
		t.Fatal(s.Results)
	}
	callsAre(t, f)
}

func TestActions_SpeedLimits_AreIdempotent(t *testing.T) {
	f := newFakeQbt()
	f.state["h1"] = &domain.QbtTorrentState{Hash: "h1", Tags: []string{}, UploadLimitBytesPerSec: 1000}
	e := NewActionExecutor(f)
	if s := execute(t, e, []domain.ActionDefinition{&domain.SetUploadLimitAction{LimitBytesPerSec: 1000}}, qbtConn(), matchesOf("h1"), false); s.SkippedCount() != 1 {
		t.Fatal(s.Results)
	}
	callsAre(t, f)
	if s := execute(t, e, []domain.ActionDefinition{&domain.SetUploadLimitAction{LimitBytesPerSec: 2000}}, qbtConn(), matchesOf("h1"), false); s.AppliedCount() != 1 {
		t.Fatal(s.Results)
	}
	if len(f.calls) != 1 {
		t.Fatal(f.calls)
	}
}

func TestActions_DryRun_NeverCallsTheClient_ButReportsWhatWouldHappen(t *testing.T) {
	f := newFakeQbt()
	f.state["h1"] = st("h1")
	s := execute(t, NewActionExecutor(f), []domain.ActionDefinition{&domain.SetCategoryAction{Category: p("archived")}}, qbtConn(), matchesOf("h1"), true)
	if s.DryRunCount() != 1 || f.state["h1"].Category != nil {
		t.Fatal(s.Results)
	}
	callsAre(t, f)
}

func TestActions_UnknownInstance_ReportsFailureWithoutThrowing(t *testing.T) {
	s := execute(t, NewActionExecutor(newFakeQbt()), []domain.ActionDefinition{&domain.SetCategoryAction{Category: p("archived")}},
		map[int]*domain.SourceConnectionInfo{}, []MatchedTorrent{{99, "h1"}}, false)
	if len(s.Results) != 1 || s.Results[0].Outcome != OutcomeFailed || !strings.Contains(domain.Str(s.Results[0].Error), "not found") {
		t.Fatal(s.Results)
	}
}

func TestActions_Move(t *testing.T) {
	f := newFakeQbt()
	f.state["h1"] = &domain.QbtTorrentState{Hash: "h1", Tags: []string{}, SavePath: p("/old")}
	e := NewActionExecutor(f).WithMovePolling(5*time.Millisecond, 5)
	s := execute(t, e, []domain.ActionDefinition{&domain.MoveAction{DestinationPath: p("/new"), WaitForCompletion: true}}, qbtConn(), matchesOf("h1"), false)
	if len(s.Results) != 1 || s.Results[0].Outcome != OutcomeApplied || domain.Str(f.state["h1"].SavePath) != "/new" {
		t.Fatal("waits for completion:", s.Results)
	}

	f = newFakeQbt()
	f.state["h1"] = &domain.QbtTorrentState{Hash: "h1", Tags: []string{}, SavePath: p("/media/done")}
	s = execute(t, NewActionExecutor(f), []domain.ActionDefinition{&domain.MoveAction{DestinationPath: p("/media/done"), WaitForCompletion: true}}, qbtConn(), matchesOf("h1"), false)
	if s.SkippedCount() != 1 {
		t.Fatal("idempotent:", s.Results)
	}
	callsAre(t, f)

	f = newFakeQbt()
	f.convergeAfterPolls = 1000
	f.state["h1"] = &domain.QbtTorrentState{Hash: "h1", Tags: []string{}, SavePath: p("/old")}
	e = NewActionExecutor(f).WithMovePolling(2*time.Millisecond, 2)
	s = execute(t, e, []domain.ActionDefinition{&domain.MoveAction{DestinationPath: p("/new"), WaitForCompletion: true}}, qbtConn(), matchesOf("h1"), false)
	if len(s.Results) != 1 || s.Results[0].Outcome != OutcomeFailed || !strings.Contains(domain.Str(s.Results[0].Error), "did not complete") {
		t.Fatal("timeout:", s.Results)
	}
}

func TestActions_StopAndStart_SkipTorrentsAlreadyInThatState(t *testing.T) {
	f := newFakeQbt()
	for h, state := range map[string]string{"running": "downloading", "stopped": "stoppedDL", "paused": "pausedUP"} {
		f.state[h] = &domain.QbtTorrentState{Hash: h, Tags: []string{}, State: p(state)}
	}
	s := execute(t, NewActionExecutor(f), []domain.ActionDefinition{&domain.StopTorrentAction{}}, qbtConn(), matchesOf("running", "stopped", "paused"), false)
	if s.SkippedCount() != 2 || only(t, s, OutcomeApplied).TorrentHash != "running" {
		t.Fatal(s.Results)
	}
	callsAre(t, f, "Stop:running")

	f = newFakeQbt()
	f.state["running"] = &domain.QbtTorrentState{Hash: "running", Tags: []string{}, State: p("uploading")}
	f.state["stopped"] = &domain.QbtTorrentState{Hash: "stopped", Tags: []string{}, State: p("stoppedUP")}
	s = execute(t, NewActionExecutor(f), []domain.ActionDefinition{&domain.StartTorrentAction{}}, qbtConn(), matchesOf("running", "stopped"), false)
	if s.SkippedCount() != 1 || only(t, s, OutcomeApplied).TorrentHash != "stopped" {
		t.Fatal(s.Results)
	}
	callsAre(t, f, "Start:stopped")
}

func TestActions_AreBatched_OneCallCoversAllHashesForAnInstance(t *testing.T) {
	f := newFakeQbt()
	for _, h := range []string{"h1", "h2", "h3"} {
		f.state[h] = st(h)
	}
	s := execute(t, NewActionExecutor(f), []domain.ActionDefinition{&domain.SetCategoryAction{Category: p("batch")}}, qbtConn(), matchesOf("h1", "h2", "h3"), false)
	if s.AppliedCount() != 3 {
		t.Fatal(s.Results)
	}
	callsAre(t, f, "SetCategory:h1,h2,h3:batch")
}

func exists(t *testing.T, parts ...string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(parts...)); err != nil {
		t.Error(err)
	}
}

func TestActions_ExportTorrent(t *testing.T) {
	export := func(dir string, layout domain.TorrentExportLayout) []domain.ActionDefinition {
		return []domain.ActionDefinition{&domain.ExportTorrentAction{DestinationPath: p(dir), Layout: layout}}
	}
	named := func(h, name string) *domain.QbtTorrentState {
		return &domain.QbtTorrentState{Hash: h, Name: p(name), Tags: []string{}}
	}

	// One file per torrent, named from the torrent name and hash.
	dir := t.TempDir()
	f := newFakeQbt()
	f.state["hash-a"] = named("hash-a", "Ubuntu 24.04")
	f.state["hash-b"] = named("hash-b", "Some/Bad:Name")
	if s := execute(t, NewActionExecutor(f), export(dir, domain.LayoutFlat), qbtConn(), matchesOf("hash-a", "hash-b"), false); s.AppliedCount() != 2 {
		t.Fatal(s.Results)
	}
	exists(t, dir, "Ubuntu 24.04 [hash-a].torrent")
	exists(t, dir, "Some_Bad_Name [hash-b].torrent")

	// Skips torrents already on disk.
	dir = t.TempDir()
	f = newFakeQbt()
	f.state["h1"] = named("h1", "already here")
	os.WriteFile(filepath.Join(dir, "whatever the old name was [h1].torrent"), []byte("stale"), 0o644)
	if s := execute(t, NewActionExecutor(f), export(dir, domain.LayoutFlat), qbtConn(), matchesOf("h1"), false); s.SkippedCount() != 1 {
		t.Fatal(s.Results)
	}
	callsAre(t, f)

	// Per-category layout writes into a category subfolder.
	dir = t.TempDir()
	f = newFakeQbt()
	f.state["h1"] = named("h1", "film")
	f.state["h1"].Category = p("movies")
	f.state["h2"] = named("h2", "loose")
	if s := execute(t, NewActionExecutor(f), export(dir, domain.LayoutPerCategory), qbtConn(), matchesOf("h1", "h2"), false); s.AppliedCount() != 2 {
		t.Fatal(s.Results)
	}
	exists(t, dir, "movies", "film [h1].torrent")
	exists(t, dir, "loose [h2].torrent")

	// A dry run writes nothing.
	dir = t.TempDir()
	f = newFakeQbt()
	f.state["h1"] = named("h1", "n")
	if s := execute(t, NewActionExecutor(f), export(dir, domain.LayoutFlat), qbtConn(), matchesOf("h1"), true); s.DryRunCount() != 1 {
		t.Fatal(s.Results)
	}
	callsAre(t, f)
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatal(entries)
	}

	// A failure for one torrent does not stop the others.
	dir = t.TempDir()
	f = newFakeQbt()
	f.state["good"] = named("good", "ok")
	s := execute(t, NewActionExecutor(f), export(dir, domain.LayoutFlat), qbtConn(), matchesOf("good", "missing"), false)
	if s.AppliedCount() != 1 || s.FailedCount() != 1 {
		t.Fatal(s.Results)
	}
	exists(t, dir, "ok [good].torrent")
}
