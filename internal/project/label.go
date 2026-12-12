package project

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// Display returns a local label. Project selection and host bindings always
// use the original directory or named key, even if a label is edited.
// Satisfies: F2.13.
func (p Project) Display() string {
	if p.Label != "" {
		return p.Label
	}
	return p.Name
}

func readLabel(dir string) string {
	f, err := os.OpenFile(filepath.Join(dir, "project.label"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(f, 64))
	if err != nil || !validName.Match(data) {
		return ""
	}
	return string(data)
}

// SetLabel updates the display preference without rewriting the registry.
// Serialize collision checks across all projects in this Manager home.
func (p Project) SetLabel(label string) error {
	if p.ID == "legacy" || !validName.MatchString(label) || projectID.MatchString(label) || label == "legacy" {
		return errors.New("use a non-reserved project label of 1-63 letters, digits, underscores or hyphens starting with a letter or digit")
	}
	home := filepath.Dir(p.Dir)
	if err := CheckHome(home); err != nil {
		return err
	}
	if err := CheckHome(p.Dir); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(home, "labels.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	projects, err := Discover(home)
	if err != nil {
		return err
	}
	for _, other := range projects {
		if other.ID != p.ID && (other.Name == label || other.Display() == label) {
			return fmt.Errorf("project label %q already in use", label)
		}
	}
	path := filepath.Join(p.Dir, "project.label")
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) && readLabel(p.Dir) == "" {
		return errors.New("refusing to replace invalid project.label")
	}
	f, err := os.CreateTemp(p.Dir, ".label-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(label)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
