package sources

import (
	"os"
	"strings"
	"testing"

	"github.com/jgarza9788/torrentruler/internal/domain"
)

// Ported from QbtAdapterLiveTests and MediaAdapterLiveTests: opt-in checks against real
// servers, skipped unless <PREFIX>_LIVE_URL is set. For example:
//
//	QBT_LIVE_URL=http://host:8080 QBT_LIVE_USER=admin QBT_LIVE_PASS=secret go test ./internal/sources -run Live -v
//	JF_LIVE_URL=https://jelly.example.com JF_LIVE_KEY=abcdef go test ./internal/sources -run Live -v
//
// Prefixes: QBT, JF, PLEX, TAUTULLI, JELLYSTAT, JELLYGLANCE. <PREFIX>_LIVE_VERIFY_SSL=false accepts
// a self-signed https endpoint.

func liveConn(t *testing.T, prefix string, typ domain.SourceType) *domain.SourceConnectionInfo {
	url := os.Getenv(prefix + "_LIVE_URL")
	if domain.IsNullOrWhiteSpace(url) {
		t.Skipf("set %s_LIVE_URL to run the live %s test", prefix, typ)
	}
	env := func(k string) *string {
		if v, ok := os.LookupEnv(prefix + "_LIVE_" + k); ok {
			return &v
		}
		return nil
	}
	return &domain.SourceConnectionInfo{InstanceID: 1, InstanceName: "live", SourceType: typ, BaseURL: url,
		APIKey: env("KEY"), Username: env("USER"), Password: env("PASS"), TimeoutSeconds: 15,
		VerifySSL: !strings.EqualFold(os.Getenv(prefix+"_LIVE_VERIFY_SSL"), "false")}
}

func TestLive_Qbittorrent(t *testing.T) {
	c := liveConn(t, "QBT", domain.Qbittorrent)
	c.APIKey = nil
	a := NewQbtAdapter(NewHTTPClientFactory())
	r := a.TestConnection(bg, c)
	t.Logf("Success=%v  Duration=%dms  Message=%s", r.Success, r.Duration.Milliseconds(), str(r.Message))
	if !r.Success || !strings.Contains(str(r.Message), "qBittorrent") {
		t.Fatal(str(r.Message))
	}
	res, err := a.Fetch(bg, c)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Fetched %d torrent(s).", len(res.Torrents))
}

func TestLive_MediaAdapters(t *testing.T) {
	adapters := NewAdapters(NewHTTPClientFactory())
	for prefix, typ := range map[string]domain.SourceType{"JF": domain.Jellyfin, "PLEX": domain.Plex, "TAUTULLI": domain.Tautulli,
		"JELLYSTAT": domain.Jellystat, "JELLYGLANCE": domain.Jellyglance} {
		t.Run(typ.String(), func(t *testing.T) {
			c := liveConn(t, prefix, typ)
			c.InstanceName, c.Username, c.Password = prefix+"-live", nil, nil
			a, _ := adapters.Resolve(typ)
			r := a.TestConnection(bg, c)
			t.Logf("%s: Success=%v  %dms  %s", typ, r.Success, r.Duration.Milliseconds(), str(r.Message))
			if !r.Success {
				t.Fatal(str(r.Message))
			}
			res, err := a.Fetch(bg, c)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("fetched: %d media item(s), %d watch record(s)", len(res.MediaItems), len(res.WatchHistory))
			// A watch record with no file path can never be correlated to a torrent.
			if len(res.WatchHistory) > 0 {
				withPath := 0
				for _, w := range res.WatchHistory {
					if !domain.IsNullOrWhiteSpaceP(w.FilePath) {
						withPath++
					}
				}
				if withPath == 0 {
					t.Fatal("No watch record carried a file path, so none could ever match a torrent.")
				}
			}
		})
	}
}
