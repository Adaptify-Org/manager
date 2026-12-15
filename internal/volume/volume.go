// Package volume maps named storage to virtual, read-only MCP paths.
// It never changes a provider's working directory or exposes a host path.
// Satisfies: F1.17.
package volume

import (
	"errors"
	"fmt"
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

// A volume name is an alias of up to 128 characters. A path part holds up
// to 255 bytes, the file system's own name limit, and a whole path up to
// 1024 bytes, macOS's PATH_MAX, so any file the host can open fits.
var (
	nameRE      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	partRE      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]{0,254}$`)
	unavailable = errors.New("volume file unavailable")
)

// ValidName accepts one opaque host alias.
func ValidName(name string) bool { return nameRE.MatchString(name) }

// ValidPath accepts canonical virtual paths without hidden segments.
func ValidPath(path string) bool {
	if len(path) > 1024 || !strings.HasPrefix(path, "/") {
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

// ReadPart is the most of a file one read answers unless the application
// sets another size, so a large file arrives in parts instead of whole.
const ReadPart = 64 << 10

// Read walks from / using directory descriptors. Never follow a symlink,
// even if an intermediate directory is replaced during the lookup. It
// answers the file from offset, at most part bytes, ReadPart when part is
// zero, cut back to whole characters. A file longer than that part ends
// the answer with a line naming the bytes shown and the next offset.
func (v Storage) Read(name string, offset int64, part int) (string, error) {
	if !v.Allows(name) || offset < 0 || part < 0 {
		return "", unavailable
	}
	if part == 0 {
		part = ReadPart
	}
	data, start, size, err := v.readListed(name, offset, part)
	end := start + int64(len(data))
	switch {
	case err != nil:
		return "", unavailable
	case start == 0 && end == size:
		return string(data), nil
	case end < size:
		return fmt.Sprintf("%s\n[Manager showed bytes %d to %d of %d. Read it again with offset %d for the next part.]", data, start, end, size, end), nil
	}
	return fmt.Sprintf("%s\n[Manager showed bytes %d to %d of %d, the end of the file.]", data, start, end, size), nil
}

// readListed reads at most part bytes of a listed file from offset, from
// and to whole characters, and gives where they start and the file's size.
func (v Storage) readListed(name string, offset int64, part int) (data []byte, start, size int64, err error) {
	const flags = unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	fd, err := unix.Open("/", flags|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, 0, 0, unavailable
	}
	parts := strings.Split(v.Root[1:]+"/"+name, "/")
	for _, dir := range parts[:len(parts)-1] {
		next, e := unix.Openat(fd, dir, flags|unix.O_DIRECTORY, 0)
		unix.Close(fd)
		if e != nil {
			return nil, 0, 0, unavailable
		}
		fd = next
	}
	defer unix.Close(fd)
	leaf := parts[len(parts)-1]
	var st unix.Stat_t
	err = unix.Fstatat(fd, leaf, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return nil, 0, 0, os.ErrNotExist
	}
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || offset > st.Size {
		return nil, 0, 0, unavailable
	}
	file, err := unix.Openat(fd, leaf, flags|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, 0, 0, unavailable
	}
	f := os.NewFile(uintptr(file), "volume")
	defer f.Close()
	var current unix.Stat_t
	if unix.Fstat(file, &current) != nil || current.Dev != st.Dev || current.Ino != st.Ino || current.Nlink != 1 || current.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, 0, 0, unavailable
	}
	data, err = io.ReadAll(io.NewSectionReader(f, offset, int64(part)+utf8.UTFMax))
	if err != nil {
		return nil, 0, 0, unavailable
	}
	// Start and end on whole characters.
	start = offset
	for len(data) > 0 && !utf8.RuneStart(data[0]) && start-offset < utf8.UTFMax {
		data, start = data[1:], start+1
	}
	n := min(len(data), part)
	for n > 0 && n < len(data) && !utf8.RuneStart(data[n]) {
		n--
	}
	// A part smaller than one character still takes that character, so
	// each read moves on.
	if n == 0 && len(data) > 0 {
		_, n = utf8.DecodeRune(data)
	}
	data = data[:n]
	if !utf8.Valid(data) || slices.Contains(data, byte(0)) {
		return nil, 0, 0, unavailable
	}
	return data, start, current.Size, nil
}
