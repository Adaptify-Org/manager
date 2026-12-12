// Package volume maps named storage to virtual, read-only MCP paths.
// It never changes a provider's working directory or exposes a host path.
// Satisfies: F1.17.
package volume

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/compose-spec/compose-go/v2/format"
	"github.com/compose-spec/compose-go/v2/types"
	"golang.org/x/sys/unix"
)

var (
	nameRE      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	partRE      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]{0,254}$`)
	unavailable = errors.New("volume file unavailable")
)

// ValidName accepts one opaque host alias.
func ValidName(name string) bool { return nameRE.MatchString(name) }

// ValidPath accepts canonical virtual paths without hidden segments.
func ValidPath(path string) bool {
	if len(path) > 512 || !strings.HasPrefix(path, "/") {
		return false
	}
	for _, part := range strings.Split(path[1:], "/") {
		if !partRE.MatchString(part) {
			return false
		}
	}
	return true
}

// Parse accepts only the named, read-only subset of the Compose syntax.
func Parse(spec string) (source, target string, ok bool) {
	v, err := format.ParseVolume(spec)
	if err != nil || v.Type != types.VolumeTypeVolume || !v.ReadOnly || !ValidName(v.Source) ||
		!ValidPath(v.Target) || spec != v.Source+":"+v.Target+":ro" {
		return "", "", false
	}
	return v.Source, v.Target, true
}

// Storage belongs to the private connection. Only listed files can be requested.
type Storage struct {
	Project string   `yaml:"project,omitempty" json:",omitempty"`
	Root    string   `yaml:"root"`
	Files   []string `yaml:"files"`
}

// Valid checks the private declaration without opening any files.
func (v Storage) Valid() bool {
	if !filepath.IsAbs(v.Root) || v.Root == "/" || filepath.Clean(v.Root) != v.Root || len(v.Files) == 0 {
		return false
	}
	for _, name := range v.Files {
		if !ValidPath("/" + name) {
			return false
		}
	}
	return true
}

// Allows checks the exact spelling before a request can enter history.
func (v Storage) Allows(name string) bool { return v.Valid() && slices.Contains(v.Files, name) }

// Read walks from / using directory descriptors. Never follow a symlink,
// even if an intermediate directory is replaced during the lookup.
func (v Storage) Read(name string) (string, error) {
	if !v.Allows(name) {
		return "", unavailable
	}
	data, err := v.readListed(name)
	if err != nil {
		return "", unavailable
	}
	return data, nil
}

func (v Storage) readListed(name string) (string, error) {
	const flags = unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	fd, err := unix.Open("/", flags|unix.O_DIRECTORY, 0)
	if err != nil {
		return "", unavailable
	}
	parts := strings.Split(v.Root[1:]+"/"+name, "/")
	for _, part := range parts[:len(parts)-1] {
		next, e := unix.Openat(fd, part, flags|unix.O_DIRECTORY, 0)
		unix.Close(fd)
		if e != nil {
			return "", unavailable
		}
		fd = next
	}
	defer unix.Close(fd)
	leaf := parts[len(parts)-1]
	var st unix.Stat_t
	err = unix.Fstatat(fd, leaf, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return "", os.ErrNotExist
	}
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Size > 65536 {
		return "", unavailable
	}
	file, err := unix.Openat(fd, leaf, flags|unix.O_NOCTTY, 0)
	if err != nil {
		return "", unavailable
	}
	f := os.NewFile(uintptr(file), "volume")
	defer f.Close()
	var current unix.Stat_t
	if unix.Fstat(file, &current) != nil || current.Dev != st.Dev || current.Ino != st.Ino || current.Nlink != 1 || current.Mode&unix.S_IFMT != unix.S_IFREG {
		return "", unavailable
	}
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(data) > 65536 || !utf8.Valid(data) || slices.Contains(data, byte(0)) {
		return "", unavailable
	}
	return string(data), nil
}
