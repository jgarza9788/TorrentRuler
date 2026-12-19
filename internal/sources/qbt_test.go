package sources

import (
	"strings"
	"testing"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
)

// Ported from QbtAdapterTests and QbtAdapterActionTests.

func qbt() *QbtAdapter { return NewQbtAdapter(NewHTTPClientFactory()) }

func qbtConn(base string) *domain.SourceConnectionInfo {
	return conn(1, "Main", domain.Qbittorrent, base)
}

func errContains(t *testing.T, err error, fragments ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, f := range fragments {
		if !strings.Contains(err.Error(), f) {
			t.Errorf("%q lacks %q", err.Error(), f)
		}
	}
}

func TestQbt_ParsesTorrents_WithoutLogin_WhenNoUsernameConfigured(t *testing.T) {
	base := fakeServer(t, func(r fakeReq) reply {
		if r.Path != "/api/v2/torrents/info" {
			t.Errorf("path %s", r.Path)
		}
		return jsonReply(`[
  {"hash":"abc123","name":"Ubuntu ISO","category":"linux","tags":"iso, verified","save_path":"/downloads","content_path":"/downloads/ubuntu.iso","size":123456,"progress":1.0,"state":"uploading","downloaded":123456,"uploaded":50000,"ratio":0.4,"added_on":1700000000,"completion_on":1700005000,"up_limit":0,"dl_limit":0,"tracker":"udp://tracker.example.org:451/announce","total_size":200000,"amount_left":0,"completed":123456,"dlspeed":0,"upspeed":1048576,"eta":8640000,"seeding_time":86400,"time_active":172800,"num_seeds":3,"num_complete":12,"num_leechs":1,"num_incomplete":50,"availability":1.0,"auto_tmm":true,"ratio_limit":-2,"seeding_time_limit":-2,"last_activity":1700009000,"seen_complete":1700008000}
]`)
	})
	res, err := qbt().Fetch(bg, qbtConn(base))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Torrents) != 1 {
		t.Fatal(res.Torrents)
	}
	tr := res.Torrents[0]
	unix := func(s int64) string { return time.Unix(s, 0).UTC().Format(time.RFC3339) }
	strIs(t, tr.Hash, "abc123")
	strIs(t, tr.Name, "Ubuntu ISO")
	strIs(t, tr.Category, "linux")
	if strings.Join(tr.Tags, "|") != "iso|verified" {
		t.Error(tr.Tags)
	}
	timeIs(t, tr.AddedOn, unix(1700000000))
	timeIs(t, tr.CompletionOn, unix(1700005000))
	timeIs(t, tr.LastActivityOn, unix(1700009000))
	timeIs(t, tr.SeenCompleteOn, unix(1700008000))
	strIs(t, tr.Tracker, "udp://tracker.example.org:451/announce")
	if tr.SizeBytes != 123456 || tr.TotalSizeBytes != 200000 || tr.UploadSpeedBytesPerSec != 1048576 || tr.EtaSeconds != 8640000 ||
		tr.SeedingTimeSeconds != 86400 || tr.ConnectedSeeds != 3 || tr.TotalSeeds != 12 || tr.TotalLeechers != 50 ||
		!tr.AutoTmmEnabled || tr.RatioLimit != -2 {
		t.Errorf("%+v", tr)
	}
}

// login answers /auth/login with the given reply and checks every other request carries cookie.
func loginServer(t *testing.T, login reply, cookie string, then reply) (string, *bool) {
	called := new(bool)
	base := fakeServer(t, func(r fakeReq) reply {
		if r.Path == "/api/v2/auth/login" {
			*called = true
			return login
		}
		if !*called {
			t.Errorf("%s called before login", r.Path)
		}
		if !hasCookie(r, cookie) {
			t.Errorf("%s: cookie %v, want %s", r.Path, r.Header.Values("Cookie"), cookie)
		}
		return then
	})
	return base, called
}

func TestQbt_LogsInFirst_WhenUsernameConfigured(t *testing.T) {
	base, called := loginServer(t, reply{Body: "Ok.", Headers: map[string]string{"Set-Cookie": "SID=testsid; path=/"}}, "SID=testsid", jsonReply("[]"))
	res, err := qbt().Fetch(bg, withLogin(qbtConn(base), "admin", "pw"))
	if err != nil || !*called || len(res.Torrents) != 0 {
		t.Fatal(err, *called, res)
	}
}

func TestQbt_LoginSucceeds_WithQbit52Contract_204AndPortSuffixedCookie(t *testing.T) {
	// qBittorrent 5.2+: HTTP 204, empty body, cookie "QBT_SID_<port>" instead of 200 / "Ok." / "SID=".
	base, called := loginServer(t, reply{Status: 204, Headers: map[string]string{"Set-Cookie": "QBT_SID_8090=6PxMW8iSpH5RgMP3o5d8/bwJheedLe+f; HttpOnly; path=/"}},
		"QBT_SID_8090=6PxMW8iSpH5RgMP3o5d8/bwJheedLe+f", jsonReply("[]"))
	res, err := qbt().Fetch(bg, withLogin(qbtConn(base), "admin", "pw"))
	if err != nil || !*called || len(res.Torrents) != 0 {
		t.Fatal(err, *called, res)
	}
}

func TestQbt_LoginFailures(t *testing.T) {
	base := fakeServer(t, func(fakeReq) reply { return reply{Body: "Fails."} })
	_, err := qbt().Fetch(bg, withLogin(qbtConn(base), "admin", "wrong"))
	errContains(t, err, "Fails.", "Tools") // the "check its Tools -> Log" ban hint

	base = fakeServer(t, func(r fakeReq) reply {
		if r.Path != "/api/v2/auth/login" {
			t.Errorf("path %s", r.Path)
		}
		return reply{Status: 403, Body: "Ban expired in 3540 seconds"}
	})
	_, err = qbt().Fetch(bg, withLogin(qbtConn(base), "admin", "pw"))
	errContains(t, err, "HTTP 403", "Ban expired")
}

func TestQbt_TestConnection_Failures(t *testing.T) {
	base := fakeServer(t, func(fakeReq) reply { return reply{Status: 403, Body: "forbidden"} })
	r := qbt().TestConnection(bg, withLogin(qbtConn(base), "admin", "pw"))
	if r.Success || !strings.Contains(str(r.Message), "HTTP 403") {
		t.Errorf("forbidden: %+v %s", r, str(r.Message))
	}
	r = qbt().TestConnection(bg, conn(1, "Dead", domain.Qbittorrent, deadURL(t)))
	if r.Success || !strings.Contains(str(r.Message), "Connection refused") {
		t.Errorf("unreachable: %s", str(r.Message))
	}
}

type call struct{ Path, Body string }

func recorder(t *testing.T, respond func(path string) reply) (string, *[]call) {
	calls := &[]call{}
	base := fakeServer(t, func(r fakeReq) reply {
		*calls = append(*calls, call{r.Path, r.Body})
		if respond != nil {
			return respond(r.Path)
		}
		return reply{}
	})
	return base, calls
}

func callsAre(t *testing.T, got []call, want ...call) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("call %d: %v, want %v", i, got[i], want[i])
		}
	}
}

func TestQbt_WriteMethods_PostTheExpectedForms(t *testing.T) {
	a := qbt()
	base, calls := recorder(t, nil)
	c := qbtConn(base)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(a.AddTags(bg, c, []string{"h1", "h2"}, []string{"done", "verified"}))
	callsAre(t, *calls, call{"/api/v2/torrents/addTags", "hashes=h1%7Ch2&tags=done%2Cverified"})

	*calls = nil
	must(a.RemoveTags(bg, c, []string{"h1"}, []string{"stale"}))
	callsAre(t, *calls, call{"/api/v2/torrents/removeTags", "hashes=h1&tags=stale"})

	*calls = nil
	must(a.SetCategory(bg, c, []string{"h1", "h2"}, "archived"))
	callsAre(t, *calls, call{"/api/v2/torrents/setCategory", "hashes=h1%7Ch2&category=archived"},
		call{"/api/v2/torrents/setAutoManagement", "hashes=h1%7Ch2&enable=true"})

	*calls = nil
	must(a.SetLocation(bg, c, []string{"h1"}, domain.Ptr("/media/cold-storage")))
	callsAre(t, *calls, call{"/api/v2/torrents/setAutoManagement", "hashes=h1&enable=false"},
		call{"/api/v2/torrents/setLocation", "hashes=h1&location=%2Fmedia%2Fcold-storage"})

	// A stray pasted space or newline cannot break the move.
	*calls = nil
	must(a.SetLocation(bg, c, []string{"h1"}, domain.Ptr("  /media/cold-storage \r\n")))
	if (*calls)[1].Body != "hashes=h1&location=%2Fmedia%2Fcold-storage" {
		t.Error((*calls)[1].Body)
	}

	*calls = nil
	must(a.SetUploadLimit(bg, c, []string{"h1"}, 500_000))
	callsAre(t, *calls, call{"/api/v2/torrents/setUploadLimit", "hashes=h1&limit=500000"})

	*calls = nil
	must(a.SetDownloadLimit(bg, c, []string{"h1"}, 0))
	if len(*calls) != 1 || (*calls)[0].Path != "/api/v2/torrents/setDownloadLimit" {
		t.Error(*calls)
	}

	*calls = nil
	must(a.StartTorrents(bg, c, []string{"h1", "h2"}))
	callsAre(t, *calls, call{"/api/v2/torrents/start", "hashes=h1%7Ch2"})

	*calls = nil
	must(a.StopTorrents(bg, c, []string{"h1"}))
	callsAre(t, *calls, call{"/api/v2/torrents/stop", "hashes=h1"})
}

func TestQbt_GetCurrentState_ParsesTagsAndCategoryAndLimits(t *testing.T) {
	base := fakeServer(t, func(r fakeReq) reply {
		if r.Path != "/api/v2/torrents/info" || r.Query != "hashes=h1%7Ch2" {
			t.Errorf("%s?%s", r.Path, r.Query)
		}
		return jsonReply(`[
  {"hash":"h1","name":"A","category":"linux","tags":"done, verified","save_path":"/downloads/a","size":1,"progress":1,"up_limit":1000,"dl_limit":2000,"state":"stoppedUP"},
  {"hash":"h2","name":"B","category":"","tags":"","save_path":"/downloads/b","size":1,"progress":1,"up_limit":0,"dl_limit":0,"state":"downloading"}
]`)
	})
	s, err := qbt().GetCurrentState(bg, qbtConn(base), []string{"h1", "h2"})
	if err != nil || len(s) != 2 {
		t.Fatal(err, s)
	}
	h1, h2 := s["h1"], s["h2"]
	if !h1.HasTag("done") || !h1.HasTag("verified") || str(h1.Category) != "linux" || h1.UploadLimitBytesPerSec != 1000 ||
		h1.DownloadLimitBytesPerSec != 2000 || str(h1.State) != "stoppedUP" {
		t.Errorf("%+v", h1)
	}
	if h2.Category != nil || len(h2.Tags) != 0 || str(h2.State) != "downloading" {
		t.Errorf("%+v", h2)
	}
}

func TestQbt_WriteMethods_LogInFirst_WhenCredentialsConfigured(t *testing.T) {
	base, called := loginServer(t, reply{Body: "Ok.", Headers: map[string]string{"Set-Cookie": "SID=abc123; path=/"}}, "SID=abc123", reply{})
	if err := qbt().SetCategory(bg, withLogin(qbtConn(base), "admin", "pw"), []string{"h1"}, "x"); err != nil || !*called {
		t.Fatal(err, *called)
	}
}

func TestQbt_WriteErrors_ExplainWhatWentWrong(t *testing.T) {
	failOn := func(suffix string, status int) func(string) reply {
		return func(path string) reply {
			if strings.HasSuffix(path, suffix) {
				return reply{Status: status}
			}
			return reply{}
		}
	}
	// qBittorrent answers setLocation failures with a bare status: 409 means it could not create the directory.
	base, _ := recorder(t, failOn("setLocation", 409))
	err := qbt().SetLocation(bg, qbtConn(base), []string{"h1"}, domain.Ptr("/media/cold-storage"))
	errContains(t, err, "409", "could not create the save directory", "/media/cold-storage", "NOT applied to move destinations")

	base, _ = recorder(t, failOn("setLocation", 403))
	err = qbt().SetLocation(bg, qbtConn(base), []string{"h1"}, domain.Ptr("/media/cold-storage"))
	errContains(t, err, "no write access")
	if strings.Contains(err.Error(), "API key") {
		t.Error("the generic 403 credentials hint must not fire:", err)
	}

	base, _ = recorder(t, failOn("setCategory", 409))
	errContains(t, qbt().SetCategory(bg, qbtConn(base), []string{"h1"}, "archived"), "'archived' does not exist")
}
