package engine

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/jgarza9788/torrentruler/internal/domain"
)

// fakeQbt is TestHelpers/FakeQbtActionClient: write calls change state at once, except
// SetLocation, which converges only after convergeAfterPolls later GetCurrentState calls.
type fakeQbt struct {
	state              map[string]*domain.QbtTorrentState
	calls              []string
	convergeAfterPolls int
	pendingMoves       map[string]string
	pollCounts         map[string]int
}

func newFakeQbt() *fakeQbt {
	return &fakeQbt{state: map[string]*domain.QbtTorrentState{}, pendingMoves: map[string]string{}, pollCounts: map[string]int{}}
}

func (f *fakeQbt) GetCurrentState(_ context.Context, _ *domain.SourceConnectionInfo, hashes []string) (map[string]*domain.QbtTorrentState, error) {
	out := map[string]*domain.QbtTorrentState{}
	for _, h := range hashes {
		s, ok := f.state[h]
		if !ok {
			continue
		}
		if dest, ok := f.pendingMoves[h]; ok {
			f.pollCounts[h]++
			if f.pollCounts[h] > f.convergeAfterPolls {
				c := *s
				c.SavePath = domain.Ptr(dest)
				s = &c
				f.state[h] = s
				delete(f.pendingMoves, h)
			}
		}
		out[h] = s
	}
	return out, nil
}

func (f *fakeQbt) update(hashes []string, change func(*domain.QbtTorrentState)) {
	for _, h := range hashes {
		c := *f.state[h]
		change(&c)
		f.state[h] = &c
	}
}

func (f *fakeQbt) AddTags(_ context.Context, _ *domain.SourceConnectionInfo, hashes, tags []string) error {
	f.calls = append(f.calls, "AddTags:"+strings.Join(hashes, ",")+":"+strings.Join(tags, ","))
	for _, h := range hashes {
		s := f.state[h]
		for _, t := range tags {
			if !s.HasTag(t) {
				s.Tags = append(s.Tags, t)
			}
		}
	}
	return nil
}

func (f *fakeQbt) RemoveTags(_ context.Context, _ *domain.SourceConnectionInfo, hashes, tags []string) error {
	f.calls = append(f.calls, "RemoveTags:"+strings.Join(hashes, ",")+":"+strings.Join(tags, ","))
	for _, h := range hashes {
		s := f.state[h]
		for _, t := range tags {
			kept := s.Tags[:0]
			for _, x := range s.Tags {
				if !domain.EqualsIgnoreCase(x, t) {
					kept = append(kept, x)
				}
			}
			s.Tags = kept
		}
	}
	return nil
}

func (f *fakeQbt) SetCategory(_ context.Context, _ *domain.SourceConnectionInfo, hashes []string, category string) error {
	f.calls = append(f.calls, "SetCategory:"+strings.Join(hashes, ",")+":"+category)
	f.update(hashes, func(s *domain.QbtTorrentState) { s.Category = domain.Ptr(category) })
	return nil
}

func (f *fakeQbt) SetLocation(_ context.Context, _ *domain.SourceConnectionInfo, hashes []string, location *string) error {
	f.calls = append(f.calls, "SetLocation:"+strings.Join(hashes, ",")+":"+domain.Str(location))
	for _, h := range hashes {
		f.pendingMoves[h] = domain.Str(location)
		f.pollCounts[h] = 0
	}
	return nil
}

func (f *fakeQbt) SetUploadLimit(_ context.Context, _ *domain.SourceConnectionInfo, hashes []string, v int64) error {
	f.calls = append(f.calls, "SetUploadLimit:"+strings.Join(hashes, ",")+":"+strconv.FormatInt(v, 10))
	f.update(hashes, func(s *domain.QbtTorrentState) { s.UploadLimitBytesPerSec = v })
	return nil
}

func (f *fakeQbt) SetDownloadLimit(_ context.Context, _ *domain.SourceConnectionInfo, hashes []string, v int64) error {
	f.calls = append(f.calls, "SetDownloadLimit:"+strings.Join(hashes, ",")+":"+strconv.FormatInt(v, 10))
	f.update(hashes, func(s *domain.QbtTorrentState) { s.DownloadLimitBytesPerSec = v })
	return nil
}

func (f *fakeQbt) StartTorrents(_ context.Context, _ *domain.SourceConnectionInfo, hashes []string) error {
	f.calls = append(f.calls, "Start:"+strings.Join(hashes, ","))
	f.update(hashes, func(s *domain.QbtTorrentState) { s.State = domain.Ptr("downloading") })
	return nil
}

func (f *fakeQbt) StopTorrents(_ context.Context, _ *domain.SourceConnectionInfo, hashes []string) error {
	f.calls = append(f.calls, "Stop:"+strings.Join(hashes, ","))
	f.update(hashes, func(s *domain.QbtTorrentState) { s.State = domain.Ptr("stoppedDL") })
	return nil
}

func (f *fakeQbt) ExportTorrent(_ context.Context, _ *domain.SourceConnectionInfo, hash string) ([]byte, error) {
	f.calls = append(f.calls, "Export:"+hash)
	if _, ok := f.state[hash]; !ok {
		return nil, errors.New("Torrent '" + hash + "' not found.")
	}
	return []byte("d4:infod4:name" + strconv.Itoa(len(hash)) + ":" + hash + "ee"), nil
}
