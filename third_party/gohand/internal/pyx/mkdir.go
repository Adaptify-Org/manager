package pyx

import (
	"errors"
	"os"
	"path"
	"strings"
	"syscall"
)

// PathNorm is str(pathlib.PurePosixPath(p)): empty components and "." are dropped, a trailing slash goes, and
// exactly two leading slashes are kept (POSIX leaves them implementation-defined).
func PathNorm(p string) string {
	if p == "" {
		return "."
	}
	var parts []string
	for _, c := range strings.Split(p, "/") {
		if c != "" && c != "." {
			parts = append(parts, c)
		}
	}
	root := ""
	if strings.HasPrefix(p, "/") {
		root = "/"
		if strings.HasPrefix(p, "//") && !strings.HasPrefix(p, "///") {
			root = "//"
		}
	}
	if root == "" && len(parts) == 0 {
		return "."
	}
	return root + strings.Join(parts, "/")
}

// MkdirParents is Path(p).mkdir(parents=True, exist_ok=True) (Python 3.12): the error names the path whose mkdir
// failed first, with the errno of that call (an existing non-directory is FileExistsError, a file in the way
// NotADirectoryError on the full path), not the failing parent as os.MkdirAll reports it.
func MkdirParents(p string) error {
	p = PathNorm(p)
	err := syscall.Mkdir(p, 0o777)
	if err == nil {
		return nil
	}
	var en syscall.Errno
	if errors.As(err, &en) && en == syscall.ENOENT {
		parent := path.Dir(p)
		if parent == p || p == "." || p == "/" {
			return &os.PathError{Op: "mkdir", Path: p, Err: en}
		}
		if perr := MkdirParents(parent); perr != nil {
			return perr
		}
		return MkdirParents0(p)
	}
	if fi, serr := os.Stat(p); serr == nil && fi.IsDir() {
		return nil
	}
	return &os.PathError{Op: "mkdir", Path: p, Err: err}
}

// MkdirParents0 is Path(p).mkdir(parents=False, exist_ok=True).
func MkdirParents0(p string) error {
	err := syscall.Mkdir(p, 0o777)
	if err == nil {
		return nil
	}
	if fi, serr := os.Stat(p); serr == nil && fi.IsDir() {
		return nil
	}
	return &os.PathError{Op: "mkdir", Path: p, Err: err}
}

// OSErrorClass is the Python exception class OSError(errno, ...) is constructed as for an errno.
func OSErrorClass(en syscall.Errno) string {
	switch en {
	case syscall.ENOENT:
		return "FileNotFoundError"
	case syscall.EEXIST:
		return "FileExistsError"
	case syscall.EACCES, syscall.EPERM:
		return "PermissionError"
	case syscall.ENOTDIR:
		return "NotADirectoryError"
	case syscall.EISDIR:
		return "IsADirectoryError"
	case syscall.ESRCH:
		return "ProcessLookupError"
	case syscall.ECHILD:
		return "ChildProcessError"
	case syscall.EINTR:
		return "InterruptedError"
	case syscall.EAGAIN:
		return "BlockingIOError"
	case syscall.EPIPE:
		return "BrokenPipeError"
	case syscall.ECONNREFUSED:
		return "ConnectionRefusedError"
	case syscall.ECONNRESET:
		return "ConnectionResetError"
	case syscall.ECONNABORTED:
		return "ConnectionAbortedError"
	case syscall.ETIMEDOUT:
		return "TimeoutError"
	}
	return "OSError"
}
