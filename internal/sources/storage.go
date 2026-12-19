package sources

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// StorageUsageService reports disk usage for configured storage paths and caches recursive
// folder sizes.
type StorageUsageService struct {
	mu    sync.Mutex
	sizes map[int]folderSize
}

type folderSize struct {
	size       int64
	computedAt time.Time
}

func NewStorageUsageService() *StorageUsageService {
	return &StorageUsageService{sizes: map[int]folderSize{}}
}

func dirExists(p string) bool {
	if p == "" || strings.ContainsRune(p, 0) {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func fileExists(p string) bool {
	if p == "" || strings.ContainsRune(p, 0) {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// GetUsage never fails: an unreachable or missing path comes back unavailable with an error.
func (s *StorageUsageService) GetUsage(cfg *domain.StoragePathConfig) domain.StorageUsageRecord {
	if !dirExists(cfg.Path) && !fileExists(cfg.Path) {
		return unavailable(cfg, "Path does not exist or is not mounted.")
	}
	mount, ok := findDriveForPath(cfg.Path)
	if !ok {
		return unavailable(cfg, "Could not resolve a mounted volume for this path.")
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(mount, &st); err != nil {
		return unavailable(cfg, dotnet.IOError(err, mount, true).Error())
	}
	total := int64(st.Bsize) * int64(st.Blocks)
	free := int64(st.Bsize) * int64(st.Bavail)
	used := total - free
	r := domain.StorageUsageRecord{
		StoragePathID: cfg.ID, Name: cfg.Name, Path: cfg.Path, Available: true,
		TotalBytes: total, UsedBytes: used, FreeBytes: free,
	}
	if total > 0 {
		r.UsedPercent = round1(float64(used) * 100.0 / float64(total))
		r.FreePercent = round1(float64(free) * 100.0 / float64(total))
	}
	s.mu.Lock()
	if c, ok := s.sizes[cfg.ID]; ok {
		size, at := c.size, c.computedAt
		r.FolderSizeBytes, r.FolderSizeComputedAt = &size, &at
	}
	s.mu.Unlock()
	return r
}

// round1 is Math.Round(v, 1).
func round1(v float64) float64 { return dotnet.RoundToEven(v*10) / 10 }

func unavailable(cfg *domain.StoragePathConfig, msg string) domain.StorageUsageRecord {
	return domain.StorageUsageRecord{StoragePathID: cfg.ID, Name: cfg.Name, Path: cfg.Path, Available: false, Error: &msg}
}

// GetOrComputeFolderSize returns the cached recursive folder size while it is younger than
// FolderSizeScanIntervalMinutes, otherwise recomputes it; force always recomputes.
func (s *StorageUsageService) GetOrComputeFolderSize(ctx context.Context, cfg *domain.StoragePathConfig, force bool) (*int64, error) {
	if !force {
		s.mu.Lock()
		c, ok := s.sizes[cfg.ID]
		s.mu.Unlock()
		if ok && dotnet.UtcNow().Sub(c.computedAt) < time.Duration(cfg.FolderSizeScanIntervalMinutes)*time.Minute {
			size := c.size
			return &size, nil
		}
	}
	if !dirExists(cfg.Path) {
		return nil, nil
	}
	if ctx.Err() != nil {
		return nil, &dotnet.Exception{Type: "TaskCanceledException", Message: dotnet.TaskCanceledMsg}
	}
	size, err := computeDirectorySize(ctx, cfg.Path)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.sizes[cfg.ID] = folderSize{size, dotnet.UtcNow()}
	s.mu.Unlock()
	return &size, nil
}

// computeDirectorySize walks iteratively, skipping entries it can't read. Like .NET's
// enumeration, a symlink to a directory is descended into and a symlink to a file counts the
// link's own size.
func computeDirectorySize(ctx context.Context, root string) (int64, error) {
	var total int64
	stack := []string{root}
	for len(stack) > 0 {
		if ctx.Err() != nil {
			return 0, &dotnet.Exception{Type: "OperationCanceledException", Message: dotnet.OperationCanceledMsg}
		}
		dir := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		var subdirs []string
		for _, e := range entries {
			p := filepath.Join(dir, e.Name())
			isDir := e.IsDir()
			if e.Type()&os.ModeSymlink != 0 {
				if fi, err := os.Stat(p); err == nil && fi.IsDir() {
					isDir = true
				}
			}
			if isDir {
				subdirs = append(subdirs, p)
				continue
			}
			if fi, err := os.Lstat(p); err == nil {
				total += fi.Size()
			}
		}
		stack = append(stack, subdirs...)
	}
	return total, nil
}

// findDriveForPath is DriveInfo.GetDrives() filtered to ready drives whose root is a
// (case-insensitive, plain string) prefix of the full path, longest root first.
func findDriveForPath(path string) (string, bool) {
	full, ok := getFullPath(path)
	if !ok {
		return "", false
	}
	mounts := mountPoints()
	var cands []string
	for _, m := range mounts {
		if !dirExists(m) {
			continue
		}
		root, ok := getFullPath(m)
		if !ok {
			continue
		}
		if domain.HasPrefixIgnoreCase(full, root) {
			cands = append(cands, root)
		}
	}
	if len(cands) == 0 {
		return "", false
	}
	sort.SliceStable(cands, func(i, j int) bool { return len(cands[i]) > len(cands[j]) })
	return cands[0], true
}

// getFullPath is Path.GetFullPath on Unix.
func getFullPath(p string) (string, bool) {
	if p == "" || strings.ContainsRune(p, 0) {
		return "", false
	}
	if !filepath.IsAbs(p) {
		wd, err := os.Getwd()
		if err != nil {
			return "", false
		}
		p = wd + "/" + p
	}
	trailing := strings.HasSuffix(p, "/")
	c := filepath.Clean(p)
	if trailing && c != "/" {
		c += "/"
	}
	return c, true
}

// mountPoints lists /proc/mounts' mount points in order (getmntent decoding \ooo escapes).
func mountPoints() []string {
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		out = append(out, unescapeMount(fields[1]))
	}
	return out
}

func unescapeMount(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && isOctal(s[i+1]) && isOctal(s[i+2]) && isOctal(s[i+3]) {
			b.WriteByte((s[i+1]-'0')<<6 | (s[i+2]-'0')<<3 | (s[i+3] - '0'))
			i += 3
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isOctal(c byte) bool { return c >= '0' && c <= '7' }
