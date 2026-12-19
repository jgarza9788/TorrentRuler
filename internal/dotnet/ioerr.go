package dotnet

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// IOError is Interop.GetExceptionForIoErrno: the exception .NET raises on Unix for an errno
// from a file-system call on path.
func IOError(err error, path string, isDirError bool) error {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return NewException("IOException", err.Error())
	}
	switch errno {
	case syscall.ENOENT, syscall.ENOTDIR:
		if !isDirError && (path == "" || parentDirectoryExists(path)) {
			return NewException("FileNotFoundException", pathMsg("Could not find file '%s'.", "Unable to find the specified file.", path))
		}
		return NewException("DirectoryNotFoundException", pathMsg("Could not find a part of the path '%s'.", "Could not find a part of the path.", path))
	case syscall.EACCES, syscall.EBADF, syscall.EPERM:
		return &Exception{Type: "UnauthorizedAccessException", Message: pathMsg("Access to the path '%s' is denied.", "Access to the path is denied.", path),
			Inner: NewException("IOException", StrError(errno))}
	case syscall.ENAMETOOLONG:
		return NewException("PathTooLongException", pathMsg("The path '%s' is too long, or a component of the specified path is too long.", "The specified file name or path is too long, or a component of the specified path is too long.", path))
	case syscall.EAGAIN:
		return NewException("IOException", pathMsg("The process cannot access the file '%s' because it is being used by another process.", "The process cannot access the file because it is being used by another process.", path))
	case syscall.ECANCELED:
		return NewException("OperationCanceledException", OperationCanceledMsg)
	case syscall.EFBIG:
		return NewException("ArgumentOutOfRangeException", "Specified file length was too large for the file system. (Parameter 'value')")
	case syscall.EEXIST:
		if path != "" {
			return NewException("IOException", "The file '"+path+"' already exists.")
		}
	}
	msg := StrError(errno)
	if path != "" {
		msg += " : '" + path + "'"
	}
	return NewException("IOException", msg)
}

// parentDirectoryExists is Directory.Exists(Path.GetDirectoryName(TrimEndingDirectorySeparator(p))).
func parentDirectoryExists(p string) bool {
	if len(p) > 1 {
		p = strings.TrimSuffix(p, "/")
	}
	i := strings.LastIndexByte(p, '/')
	if i < 0 || p == "/" {
		return false
	}
	parent := p[:i]
	if parent == "" {
		parent = "/"
	}
	return DirectoryExists(parent)
}

func pathMsg(withPath, without, path string) string {
	if path == "" {
		return without
	}
	return strings.Replace(withPath, "%s", path, 1)
}

// StrError is glibc's strerror text (Go's table is the same text, lower-cased at the start).
func StrError(e syscall.Errno) string {
	s := e.Error()
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// GetFullPath is Path.GetFullPath on Unix: relative paths are joined to the working directory
// and "." / ".." segments and duplicate separators are removed; a trailing separator is kept.
func GetFullPath(p string) (string, error) {
	if p == "" {
		return "", NewException("ArgumentException", "The value cannot be an empty string. (Parameter 'path')")
	}
	if strings.ContainsRune(p, 0) {
		return "", NewException("ArgumentException", "Null character in path. (Parameter 'path')")
	}
	if !strings.HasPrefix(p, "/") {
		wd, err := os.Getwd()
		if err != nil {
			return "", IOError(err, "", true)
		}
		p = wd + "/" + p
	}
	trailing := strings.HasSuffix(p, "/")
	c := filepath.Clean(p)
	if trailing && c != "/" {
		c += "/"
	}
	return c, nil
}

// PathCombine is Path.Combine(a, b) on Unix.
func PathCombine(a, b string) string {
	if b == "" {
		return a
	}
	if a == "" || strings.HasPrefix(b, "/") {
		return b
	}
	if strings.HasSuffix(a, "/") {
		return a + b
	}
	return a + "/" + b
}

// DirectoryExists is Directory.Exists: false for anything invalid or unreachable.
func DirectoryExists(p string) bool {
	full, err := GetFullPath(p)
	if err != nil {
		return false
	}
	fi, err := os.Stat(full)
	return err == nil && fi.IsDir()
}

// FileExists is File.Exists: true for an existing non-directory. A trailing separator never
// names a file.
func FileExists(p string) bool {
	full, err := GetFullPath(p)
	if err != nil || strings.HasSuffix(full, "/") {
		return false
	}
	fi, err := os.Stat(full)
	if err != nil {
		// A dangling symlink still counts as a file.
		li, lerr := os.Lstat(full)
		return lerr == nil && li.Mode()&fs.ModeSymlink != 0
	}
	return !fi.IsDir()
}

// CreateDirectory is Directory.CreateDirectory(path) (FileSystem.CreateDirectory on Unix).
func CreateDirectory(p string) error {
	if p == "" {
		return NewException("ArgumentException", "The value cannot be an empty string. (Parameter 'path')")
	}
	full, err := GetFullPath(p)
	if err != nil {
		return err
	}
	if len(full) == 1 {
		return nil
	}
	err = mkdir(trimEndSep(full))
	if err == nil {
		return nil
	}
	if err == syscall.EEXIST && isDir(full) {
		return nil
	}
	if err != syscall.ENOENT {
		return IOError(err, full, false)
	}
	return createParentsAndDirectory(full)
}

func trimEndSep(p string) string {
	if len(p) > 1 {
		return strings.TrimSuffix(p, "/")
	}
	return p
}

func mkdir(p string) error {
	for {
		err := syscall.Mkdir(p, 0o777)
		if err != syscall.EINTR {
			if err == nil {
				return nil
			}
			return err
		}
	}
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func createParentsAndDirectory(full string) error {
	lengths := []int{len(full)}
	i := len(full) - 1
	if full[i] == '/' {
		i--
	}
	for {
		if full[i] != '/' {
			i--
			continue
		}
		path := full[:i]
		err := mkdir(path)
		if err == nil {
			break
		}
		if err == syscall.ENOENT {
			lengths = append(lengths, len(path))
			i--
			if i <= 0 {
				break
			}
			continue
		}
		if err == syscall.EEXIST {
			break
		}
		return IOError(err, path, false)
	}
	for k := len(lengths) - 1; k >= 0; k-- {
		path := full[:lengths[k]]
		err := mkdir(path)
		if err == nil {
			continue
		}
		if err == syscall.EEXIST {
			if k != 0 {
				continue
			}
			if isDir(path) {
				break
			}
		}
		return IOError(err, path, false)
	}
	return nil
}

// WriteAllBytes is File.WriteAllBytes(path, data).
func WriteAllBytes(p string, data []byte) error {
	full, err := GetFullPath(p)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_CLOEXEC, 0o666)
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		if err == syscall.EISDIR {
			err = syscall.EACCES
		}
		// Creating a file: a missing path blames the directory.
		return IOError(err, full, err == syscall.ENOENT)
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return IOError(err, full, false)
	}
	if err := f.Close(); err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return IOError(err, full, false)
	}
	return nil
}
