package engine

import (
	"context"
	"os"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
	"github.com/jgarza9788/torrentruler/internal/logx"
)

// QbtActionClient is what the executor needs from qBittorrent (IQbtActionClient).
type QbtActionClient interface {
	GetCurrentState(ctx context.Context, conn *domain.SourceConnectionInfo, hashes []string) (map[string]*domain.QbtTorrentState, error)
	AddTags(ctx context.Context, conn *domain.SourceConnectionInfo, hashes, tags []string) error
	RemoveTags(ctx context.Context, conn *domain.SourceConnectionInfo, hashes, tags []string) error
	SetCategory(ctx context.Context, conn *domain.SourceConnectionInfo, hashes []string, category string) error
	SetLocation(ctx context.Context, conn *domain.SourceConnectionInfo, hashes []string, location *string) error
	SetUploadLimit(ctx context.Context, conn *domain.SourceConnectionInfo, hashes []string, bytesPerSec int64) error
	SetDownloadLimit(ctx context.Context, conn *domain.SourceConnectionInfo, hashes []string, bytesPerSec int64) error
	StartTorrents(ctx context.Context, conn *domain.SourceConnectionInfo, hashes []string) error
	StopTorrents(ctx context.Context, conn *domain.SourceConnectionInfo, hashes []string) error
	ExportTorrent(ctx context.Context, conn *domain.SourceConnectionInfo, hash string) ([]byte, error)
}

type ActionOutcome int

const (
	OutcomeApplied ActionOutcome = iota
	OutcomeSkippedAlreadyMatching
	OutcomeDryRun
	OutcomeFailed
)

// ActionResult is one action applied (or not) to one torrent.
type ActionResult struct {
	InstanceID  int
	TorrentHash string
	ActionType  string
	Outcome     ActionOutcome
	Error       *string
}

type ActionExecutionSummary struct{ Results []ActionResult }

func (s *ActionExecutionSummary) count(o ActionOutcome) int {
	n := 0
	for _, r := range s.Results {
		if r.Outcome == o {
			n++
		}
	}
	return n
}

func (s *ActionExecutionSummary) AppliedCount() int { return s.count(OutcomeApplied) }
func (s *ActionExecutionSummary) SkippedCount() int { return s.count(OutcomeSkippedAlreadyMatching) }
func (s *ActionExecutionSummary) DryRunCount() int  { return s.count(OutcomeDryRun) }
func (s *ActionExecutionSummary) FailedCount() int  { return s.count(OutcomeFailed) }

// SerializeResults is JsonSerializer.Serialize(summary.Results) with default options.
func SerializeResults(results []ActionResult) string {
	w := jsonx.NewWriter(false)
	w.StartArray()
	for _, r := range results {
		w.StartObject()
		w.Key("InstanceId")
		w.Int(int64(r.InstanceID))
		w.Key("TorrentHash")
		w.Str(r.TorrentHash)
		w.Key("ActionType")
		w.Str(r.ActionType)
		w.Key("Outcome")
		w.Int(int64(r.Outcome))
		w.Key("Error")
		w.StrP(r.Error)
		w.EndObject()
	}
	w.EndArray()
	return w.String()
}

// ActionExecutor applies rule actions to matched torrents, batched per instance.
type ActionExecutor struct {
	qbt              QbtActionClient
	log              *logx.Logger
	movePollInterval time.Duration
	moveMaxAttempts  int
}

func NewActionExecutor(qbt QbtActionClient) *ActionExecutor {
	return &ActionExecutor{qbt: qbt, log: logx.Get("TorrentRuler.Engine.Actions.ActionExecutor"), movePollInterval: 2 * time.Second, moveMaxAttempts: 15}
}

// WithMovePolling overrides the move wait (tests).
func (e *ActionExecutor) WithMovePolling(interval time.Duration, attempts int) *ActionExecutor {
	c := *e
	c.movePollInterval, c.moveMaxAttempts = interval, attempts
	return &c
}

func typeNameOf(a domain.ActionDefinition) (string, error) {
	if a == nil {
		return "", dotnet.NullReference()
	}
	return a.TypeName(), nil
}

func errMsg(err error) *string { s := err.Error(); return &s }

// Execute is ActionExecutor.ExecuteAsync. An error is an exception escaping the C# method.
func (e *ActionExecutor) Execute(ctx context.Context, actions []domain.ActionDefinition, instancesByID map[int]*domain.SourceConnectionInfo,
	matches []MatchedTorrent, dryRun bool) (*ActionExecutionSummary, error) {
	results := []ActionResult{}
	// GroupBy keeps first-appearance order of keys and element order within a group.
	var order []int
	groups := map[int][]MatchedTorrent{}
	for _, m := range matches {
		if _, ok := groups[m.InstanceID]; !ok {
			order = append(order, m.InstanceID)
		}
		groups[m.InstanceID] = append(groups[m.InstanceID], m)
	}
	for _, id := range order {
		group := groups[id]
		conn, ok := instancesByID[id]
		if !ok {
			for _, m := range group {
				for _, a := range actions {
					r, err := failure(m, a, "Target instance not found or not enabled.")
					if err != nil {
						return nil, err
					}
					results = append(results, r)
				}
			}
			continue
		}
		var hashes []string
		seen := map[string]bool{}
		for _, m := range group {
			if !seen[m.TorrentHash] {
				seen[m.TorrentHash] = true
				hashes = append(hashes, m.TorrentHash)
			}
		}
		state, err := e.qbt.GetCurrentState(ctx, conn, hashes)
		if err != nil {
			e.log.Warn(err, "Could not read current state for instance {InstanceName}", conn.InstanceName)
			for _, m := range group {
				for _, a := range actions {
					r, ferr := failure(m, a, "Could not read current state: "+err.Error())
					if ferr != nil {
						return nil, ferr
					}
					results = append(results, r)
				}
			}
			continue
		}
		for _, a := range actions {
			rs, err := e.applyAction(ctx, conn, a, hashes, state, dryRun)
			if err != nil {
				return nil, err
			}
			results = append(results, rs...)
		}
	}
	return &ActionExecutionSummary{Results: results}, nil
}

func failure(m MatchedTorrent, a domain.ActionDefinition, msg string) (ActionResult, error) {
	t, err := typeNameOf(a)
	if err != nil {
		return ActionResult{}, err
	}
	return ActionResult{InstanceID: m.InstanceID, TorrentHash: m.TorrentHash, ActionType: t, Outcome: OutcomeFailed, Error: &msg}, nil
}

func (e *ActionExecutor) applyAction(ctx context.Context, conn *domain.SourceConnectionInfo, a domain.ActionDefinition, hashes []string,
	state map[string]*domain.QbtTorrentState, dryRun bool) ([]ActionResult, error) {
	typeName, err := typeNameOf(a)
	if err != nil {
		return nil, err
	}
	var results []ActionResult
	var toApply []string
	for _, h := range hashes {
		already := false
		if s, ok := state[h]; ok {
			already, err = isAlreadyApplied(a, s)
			if err != nil {
				return nil, err
			}
		}
		if already {
			results = append(results, ActionResult{InstanceID: conn.InstanceID, TorrentHash: h, ActionType: typeName, Outcome: OutcomeSkippedAlreadyMatching})
		} else {
			toApply = append(toApply, h)
		}
	}
	if len(toApply) == 0 {
		return results, nil
	}
	if dryRun {
		for _, h := range toApply {
			results = append(results, ActionResult{InstanceID: conn.InstanceID, TorrentHash: h, ActionType: typeName, Outcome: OutcomeDryRun})
		}
		return results, nil
	}
	if ex, ok := a.(*domain.ExportTorrentAction); ok {
		return append(results, e.exportTorrents(ctx, conn, ex, toApply, state)...), nil
	}
	if err := e.applyToClient(ctx, conn, a, toApply); err != nil {
		e.log.Warn(err, "Action {ActionType} failed for instance {InstanceName}", typeName, conn.InstanceName)
		for _, h := range toApply {
			results = append(results, ActionResult{InstanceID: conn.InstanceID, TorrentHash: h, ActionType: typeName, Outcome: OutcomeFailed, Error: errMsg(err)})
		}
		return results, nil
	}
	for _, h := range toApply {
		results = append(results, ActionResult{InstanceID: conn.InstanceID, TorrentHash: h, ActionType: typeName, Outcome: OutcomeApplied})
	}
	return results, nil
}

func hasTag(s *domain.QbtTorrentState, t *string) bool { return t != nil && s.HasTag(*t) }

func isAlreadyApplied(a domain.ActionDefinition, s *domain.QbtTorrentState) (bool, error) {
	switch x := a.(type) {
	case *domain.AddTagsAction:
		if x.Tags == nil {
			return false, dotnet.ArgumentNull("source")
		}
		for _, t := range x.Tags {
			if !hasTag(s, t) {
				return false, nil
			}
		}
		return true, nil
	case *domain.RemoveTagsAction:
		if x.Tags == nil {
			return false, dotnet.ArgumentNull("source")
		}
		for _, t := range x.Tags {
			if hasTag(s, t) {
				return false, nil
			}
		}
		return true, nil
	case *domain.SetCategoryAction:
		if s.Category == nil || x.Category == nil {
			return s.Category == nil && x.Category == nil, nil
		}
		return *s.Category == *x.Category, nil
	case *domain.SetUploadLimitAction:
		return s.UploadLimitBytesPerSec == x.LimitBytesPerSec, nil
	case *domain.SetDownloadLimitAction:
		return s.DownloadLimitBytesPerSec == x.LimitBytesPerSec, nil
	case *domain.MoveAction:
		return normalizePath(s.SavePath) == normalizePath(x.DestinationPath), nil
	case *domain.StartTorrentAction:
		return !isStopped(s.State), nil
	case *domain.StopTorrentAction:
		return isStopped(s.State), nil
	case *domain.ExportTorrentAction:
		return exportAlreadyOnDisk(x, s)
	}
	return false, nil
}

func isStopped(state *string) bool {
	return state != nil && (domain.HasPrefixIgnoreCase(*state, "stopped") || domain.HasPrefixIgnoreCase(*state, "paused"))
}

func normalizePath(p *string) string {
	s := ""
	if p != nil {
		s = *p
	}
	s = strings.ReplaceAll(domain.Trim(s), "\\", "/")
	return strings.TrimRight(s, "/")
}

func joinable(list []*string) []string {
	out := make([]string, len(list))
	for i, t := range list {
		if t != nil {
			out[i] = *t
		}
	}
	return out
}

func (e *ActionExecutor) applyToClient(ctx context.Context, conn *domain.SourceConnectionInfo, a domain.ActionDefinition, hashes []string) error {
	switch x := a.(type) {
	case *domain.AddTagsAction:
		if x.Tags == nil {
			return dotnet.ArgumentNull("values") // string.Join(',', null)
		}
		return e.qbt.AddTags(ctx, conn, hashes, joinable(x.Tags))
	case *domain.RemoveTagsAction:
		if x.Tags == nil {
			return dotnet.ArgumentNull("values")
		}
		return e.qbt.RemoveTags(ctx, conn, hashes, joinable(x.Tags))
	case *domain.SetCategoryAction:
		return e.qbt.SetCategory(ctx, conn, hashes, domain.Str(x.Category))
	case *domain.SetUploadLimitAction:
		return e.qbt.SetUploadLimit(ctx, conn, hashes, x.LimitBytesPerSec)
	case *domain.SetDownloadLimitAction:
		return e.qbt.SetDownloadLimit(ctx, conn, hashes, x.LimitBytesPerSec)
	case *domain.MoveAction:
		if err := e.qbt.SetLocation(ctx, conn, hashes, x.DestinationPath); err != nil {
			return err
		}
		if x.WaitForCompletion {
			return e.waitForMove(ctx, conn, hashes, x.DestinationPath)
		}
		return nil
	case *domain.StartTorrentAction:
		return e.qbt.StartTorrents(ctx, conn, hashes)
	case *domain.StopTorrentAction:
		return e.qbt.StopTorrents(ctx, conn, hashes)
	}
	return dotnet.NewException("NotSupportedException", "Unsupported action type '"+a.TypeName()+"'.")
}

func (e *ActionExecutor) waitForMove(ctx context.Context, conn *domain.SourceConnectionInfo, hashes []string, dest *string) error {
	want := normalizePath(dest)
	for attempt := 0; attempt < e.moveMaxAttempts; attempt++ {
		if err := delay(ctx, e.movePollInterval); err != nil {
			return err
		}
		state, err := e.qbt.GetCurrentState(ctx, conn, hashes)
		if err != nil {
			return err
		}
		all := true
		for _, h := range hashes {
			s, ok := state[h]
			if !ok || normalizePath(s.SavePath) != want {
				all = false
				break
			}
		}
		if all {
			return nil
		}
	}
	return dotnet.NewException("TimeoutException", "Move did not complete within the expected time.")
}

// delay is Task.Delay(d, ct).
func delay(ctx context.Context, d time.Duration) error {
	if ctx.Err() != nil {
		return dotnet.NewException("TaskCanceledException", dotnet.TaskCanceledMsg)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return dotnet.NewException("TaskCanceledException", dotnet.TaskCanceledMsg)
	}
}

func (e *ActionExecutor) exportTorrents(ctx context.Context, conn *domain.SourceConnectionInfo, a *domain.ExportTorrentAction, hashes []string,
	state map[string]*domain.QbtTorrentState) []ActionResult {
	var results []ActionResult
	for _, h := range hashes {
		s := state[h]
		err := func() error {
			data, err := e.qbt.ExportTorrent(ctx, conn, h)
			if err != nil {
				return err
			}
			dir, err := exportDirectory(a, s)
			if err != nil {
				return err
			}
			if err := dotnet.CreateDirectory(dir); err != nil {
				return err
			}
			var name *string
			if s != nil {
				name = s.Name
			}
			if ctx.Err() != nil {
				return dotnet.NewException("TaskCanceledException", dotnet.TaskCanceledMsg)
			}
			return dotnet.WriteAllBytes(dotnet.PathCombine(dir, exportFileName(h, name)), data)
		}()
		if err != nil {
			var dest any
			if a.DestinationPath != nil {
				dest = *a.DestinationPath
			}
			e.log.Warn(err, "Exporting torrent {Hash} to {Destination} failed", h, dest)
			results = append(results, ActionResult{InstanceID: conn.InstanceID, TorrentHash: h, ActionType: "ExportTorrentAction", Outcome: OutcomeFailed, Error: errMsg(err)})
			continue
		}
		results = append(results, ActionResult{InstanceID: conn.InstanceID, TorrentHash: h, ActionType: "ExportTorrentAction", Outcome: OutcomeApplied})
	}
	return results
}

func exportAlreadyOnDisk(a *domain.ExportTorrentAction, s *domain.QbtTorrentState) (bool, error) {
	dir, err := exportDirectory(a, s)
	if err != nil {
		return false, err
	}
	if !dotnet.DirectoryExists(dir) {
		return false, nil
	}
	found, err := anyFileMatching(dir, "[", s.Hash+"].torrent")
	if err != nil || found {
		return found, err
	}
	return dotnet.FileExists(dotnet.PathCombine(dir, s.Hash+".torrent")), nil
}

// anyFileMatching is Directory.EnumerateFiles(dir, "*" + mid + suffix).Any() on Linux:
// case-sensitive; "*" and "?" in the pattern are wildcards.
func anyFileMatching(dir, mid, suffix string) (bool, error) {
	full, err := dotnet.GetFullPath(dir)
	if err != nil {
		return false, err
	}
	root := full
	if len(root) > 1 {
		root = strings.TrimSuffix(root, "/")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return false, dotnet.IOError(unwrapPathErr(err), root, true)
	}
	pattern := []rune("*" + mid + suffix)
	for _, en := range entries {
		isDir := en.IsDir()
		if en.Type()&os.ModeSymlink != 0 {
			if fi, err := os.Stat(root + "/" + en.Name()); err == nil && fi.IsDir() {
				isDir = true
			}
		}
		if isDir {
			continue
		}
		if wildMatch(pattern, []rune(en.Name())) {
			return true, nil
		}
	}
	return false, nil
}

func unwrapPathErr(err error) error {
	if pe, ok := err.(*os.PathError); ok {
		return pe.Err
	}
	return err
}

func wildMatch(p, s []rune) bool {
	if len(p) == 0 {
		return len(s) == 0
	}
	switch p[0] {
	case '*':
		for i := 0; i <= len(s); i++ {
			if wildMatch(p[1:], s[i:]) {
				return true
			}
		}
		return false
	case '?':
		return len(s) > 0 && wildMatch(p[1:], s[1:])
	}
	return len(s) > 0 && s[0] == p[0] && wildMatch(p[1:], s[1:])
}

func exportDirectory(a *domain.ExportTorrentAction, s *domain.QbtTorrentState) (string, error) {
	if a.DestinationPath == nil {
		return "", dotnet.NullReference()
	}
	root := domain.Trim(*a.DestinationPath)
	if a.Layout == domain.LayoutPerCategory && s != nil && !domain.IsNullOrWhiteSpaceP(s.Category) {
		return dotnet.PathCombine(root, sanitizeSegment(*s.Category)), nil
	}
	return root, nil
}

func exportFileName(hash string, name *string) string {
	if domain.IsNullOrWhiteSpaceP(name) {
		return hash + ".torrent"
	}
	return sanitizeSegment(*name) + " [" + hash + "].torrent"
}

// sanitizeSegment works on UTF-16 code units like the C# original, so a 150-unit cut can split
// a surrogate pair (which then becomes U+FFFD when the name is encoded for the file system).
func sanitizeSegment(v string) string {
	u := utf16.Encode([]rune(v))
	for i, c := range u {
		if c < ' ' || strings.ContainsRune(`<>:"/\|?*`, rune(c)) {
			u[i] = '_'
		}
	}
	cleaned := trim16(u, true, true)
	if s := string(utf16.Decode(cleaned)); s == "" || s == "." || s == ".." {
		return "_"
	}
	if len(cleaned) > 150 {
		cleaned = trim16(cleaned[:150], false, true)
	}
	return string(utf16.Decode(cleaned))
}

func trim16(u []uint16, start, end bool) []uint16 {
	isWS := func(c uint16) bool { return (c < 0xD800 || c > 0xDFFF) && domain.IsWhiteSpace(rune(c)) }
	i, j := 0, len(u)
	if start {
		for i < j && isWS(u[i]) {
			i++
		}
	}
	if end {
		for j > i && isWS(u[j-1]) {
			j--
		}
	}
	return u[i:j]
}
