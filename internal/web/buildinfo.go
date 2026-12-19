package web

import (
	"bytes"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
)

// buildInfo is Diagnostics.BuildInfo: identifies the running build for the Settings "Info" card.
// The Docker image has no git, so TORRENTRULER_GIT_SHA / TORRENTRULER_GIT_BRANCH (baked in by
// `docker build --build-arg`) come first; a run from a git checkout falls back to asking git.
type buildInfo struct {
	gitBranch, gitCommit string
	buildTimeUTC         *time.Time
	runtimeVersion       string
}

var (
	buildOnce sync.Once
	build     buildInfo
)

// getBuildInfo initializes everything on first use, as the static class's initializers do.
func getBuildInfo() *buildInfo {
	buildOnce.Do(func() {
		build.gitBranch = firstOf(nullIfUnset(os.Getenv("TORRENTRULER_GIT_BRANCH")), tryGit("branch", "--show-current"))
		build.gitCommit = firstOf(nullIfUnset(os.Getenv("TORRENTRULER_GIT_SHA")), tryGit("rev-parse", "--short", "HEAD"))
		build.buildTimeUTC = executableTimestamp()
		build.runtimeVersion = runtime.Version()
	})
	return &build
}

func firstOf(a, b *string) string {
	if a != nil {
		return *a
	}
	if b != nil {
		return *b
	}
	return "unknown"
}

func nullIfUnset(v string) *string {
	if domain.IsNullOrWhiteSpace(v) || v == "unknown" {
		return nil
	}
	return &v
}

// tryGit runs git best-effort: nil unless it exits 0 within 2 seconds with some output.
func tryGit(args ...string) *string {
	cmd := exec.Command("git", args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = new(bytes.Buffer)
	if err := cmd.Start(); err != nil {
		return nil
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		s := domain.Trim(out.String())
		if err != nil || domain.IsNullOrWhiteSpace(s) {
			return nil
		}
		return &s
	case <-time.After(2 * time.Second):
		cmd.Process.Kill()
		<-done
		return nil
	}
}

// executableTimestamp approximates the build time from the executable's last write time.
func executableTimestamp() *time.Time {
	p, err := os.Executable()
	if err != nil || p == "" {
		return nil
	}
	fi, err := os.Stat(p)
	if err != nil {
		return nil
	}
	t := fi.ModTime().UTC()
	return &t
}

// osDescription is RuntimeInformation.OSDescription on Linux: /etc/os-release's PRETTY_NAME
// (else "NAME[ VERSION]"), falling back to uname's sysname, release and version.
var osDescription = sync.OnceValue(func() string {
	if d := osReleasePrettyName("/etc/os-release"); d != nil {
		return *d
	}
	var u syscall.Utsname
	if err := syscall.Uname(&u); err != nil {
		return runtime.GOOS
	}
	str := func(a [65]int8) string {
		b := make([]byte, 0, len(a))
		for _, c := range a {
			if c == 0 {
				break
			}
			b = append(b, byte(c))
		}
		return string(b)
	}
	return strings.Join([]string{str(u.Sysname), str(u.Release), str(u.Version)}, " ")
})

// osReleasePrettyName is Interop.OSReleaseFile.GetPrettyName.
func osReleasePrettyName(path string) *string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(strings.ReplaceAll(text, "\r", "\n"), "\n")
	if strings.HasSuffix(text, "\n") || strings.HasSuffix(text, "\r") {
		lines = lines[:len(lines)-1] // ReadAllLines: no empty last line
	}
	field := func(line, prefix string, v *string) bool {
		if !strings.HasPrefix(line, prefix) {
			return false
		}
		f := line[len(prefix):]
		if len(f) >= 2 && (f[0] == '"' || f[0] == '\'') && f[0] == f[len(f)-1] {
			f = f[1 : len(f)-1]
		}
		*v = f
		return true
	}
	var pretty, name, version string
	for _, l := range lines {
		_ = field(l, "PRETTY_NAME=", &pretty) || field(l, "NAME=", &name) || field(l, "VERSION=", &version)
		if pretty != "" {
			return &pretty
		}
	}
	if name != "" {
		if version != "" {
			s := name + " " + version
			return &s
		}
		return &name
	}
	return nil
}
