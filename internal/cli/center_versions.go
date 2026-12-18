// Local releases are explicitly enrolled, never discovered in a checkout.
// Satisfies: S2.7.6.
package cli

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"manager/internal/privatejson"
	"manager/internal/project"
)

const versionLimit = 5

type releaseIndex struct {
	Launcher string   `json:"launcher"`
	Builds   []string `json:"builds"` // newest first, full SHA-256, never paths
}
type releaseList struct {
	releaseIndex
	installed partnerBuild
	index     int
}

func (b partnerBuild) hash() string { return hex.EncodeToString(b.digest[:]) }
func releaseDir(path string) string { return filepath.Join(filepath.Dir(path), ".manager-versions") }
func validReleaseHash(id string) bool {
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == 32 && hex.EncodeToString(b) == id
}
func readReleases(current partnerBuild) (releaseList, error) {
	r := releaseList{installed: current}
	dir := releaseDir(current.path)
	if err := project.CheckHome(dir); err != nil {
		return r, err
	}
	list, err := privatejson.Read[releaseIndex](filepath.Join(dir, "index.json"), 2048)
	if err != nil {
		return r, err
	}
	if list.Launcher != current.path || len(list.Builds) == 0 || len(list.Builds) > versionLimit {
		return r, errors.New("no verified versions for this launcher")
	}
	for i, id := range list.Builds {
		if !validReleaseHash(id) || slices.Contains(list.Builds[:i], id) {
			return r, errors.New("invalid local build history")
		}
	}
	r.releaseIndex = *list
	r.index = slices.Index(r.Builds, current.hash())
	if r.index < 0 {
		return r, errors.New("installed build not in local history")
	}
	return r, nil
}
func (r releaseList) target(action string) (string, error) {
	switch action {
	case "install":
		if r.index == 0 {
			return "", errors.New("latest verified build already installed")
		}
		return r.Builds[0], nil
	case "rollback":
		if r.index+1 >= len(r.Builds) {
			return "", errors.New("no earlier build retained")
		}
		return r.Builds[r.index+1], nil
	}
	return "", errors.New("unknown build action")
}
func (r releaseList) description() string {
	var b strings.Builder
	for i, id := range r.Builds {
		label := ""
		if i == 0 {
			label = "  latest"
		}
		if i == r.index {
			label += "  installed"
		}
		fmt.Fprintf(&b, "%s%s\n", id[:12], label)
	}
	return strings.TrimSpace(b.String())
}

// A directory lock serializes changes across terminals. Never authorize a
// choice against a different installation or a different release ordering.
func lockReleases(path string, create bool) (func(), error) {
	if !trustedLauncher(path) {
		return nil, errors.New("unsafe installation directory")
	}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return nil, errors.New("expected a user-owned Manager installation")
	}
	dir := releaseDir(path)
	if create {
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return nil, err
		}
	}
	if err := project.CheckHome(dir); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("another installation in progress")
	}
	return func() { f.Close() }, nil
}

// Copy, sync and verify before the atomic rename. The launcher is never
// linked to a backup: changing one cannot change the other.
func copyRelease(source, target, hash string, prior *partnerBuild) error {
	b, err := readPartnerBuild(source)
	if err != nil || b.hash() != hash {
		return errors.New("build verification failed")
	}
	in, err := os.OpenFile(source, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	f, err := os.CreateTemp(filepath.Dir(target), ".manager-copy-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = io.Copy(f, in)
	if err == nil {
		err = f.Chmod(0755)
	}
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	check, err := readPartnerBuild(f.Name())
	if err != nil || check.hash() != hash {
		return errors.New("copied build verification failed")
	}
	if prior != nil {
		if err := prior.verify(); err != nil {
			return err
		}
	}
	return os.Rename(f.Name(), target)
}

// Enrollment is a shell-only operation with an explicit expected digest.
// An existing older build is never promoted by enrolling it again.
func enrollRelease(path, source, hash string) error {
	if !validReleaseHash(hash) || !filepath.IsAbs(source) {
		return errors.New("supply absolute build path and SHA-256")
	}
	close, err := lockReleases(path, true)
	if err != nil {
		return err
	}
	defer close()
	current, err := readPartnerBuild(path)
	if err != nil {
		return err
	}
	dir := releaseDir(path)
	index := filepath.Join(dir, "index.json")
	r, err := readReleases(current)
	if err != nil {
		if _, statErr := os.Lstat(index); !os.IsNotExist(statErr) {
			return err
		}
		r.releaseIndex = releaseIndex{Launcher: path, Builds: []string{current.hash()}}
		if err = copyRelease(path, filepath.Join(dir, current.hash()), current.hash(), nil); err != nil {
			return err
		}
	}
	if slices.Contains(r.Builds, hash) {
		return errors.New("already enrolled; use manager install to select latest")
	}
	old := ""
	if len(r.Builds) == versionLimit {
		if r.index == versionLimit-1 {
			return errors.New("install a newer build before rotating this backup")
		}
		old = r.Builds[versionLimit-1]
		r.Builds = r.Builds[:versionLimit-1]
	}
	if err = copyRelease(source, filepath.Join(dir, hash), hash, nil); err != nil {
		return err
	}
	r.Builds = append([]string{hash}, r.Builds...)
	data, err := json.Marshal(r.releaseIndex)
	if err != nil || len(data) > 2048 {
		return errors.New("invalid release index")
	}
	f, err := os.CreateTemp(dir, ".index-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	if err = current.verify(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), index); err != nil {
		return err
	}
	if old != "" {
		return os.Remove(filepath.Join(dir, old))
	}
	return nil
}
func (r releaseList) activate(id string) error {
	path := r.installed.path
	close, err := lockReleases(path, false)
	if err != nil {
		return err
	}
	defer close()
	fresh, err := readReleases(r.installed)
	if err != nil || !slices.Equal(fresh.Builds, r.Builds) || !slices.Contains(r.Builds, id) || id == r.installed.hash() {
		return errors.New("versions changed; reopen /versions")
	}
	dir := releaseDir(path)
	backup, err := readPartnerBuild(filepath.Join(dir, r.installed.hash()))
	if err != nil || backup.digest != r.installed.digest {
		return errors.New("current backup missing or changed")
	}
	if err = copyRelease(filepath.Join(dir, id), path, id, &r.installed); err != nil {
		return err
	}
	now, err := readPartnerBuild(path)
	if err != nil || now.hash() != id {
		return errors.New("installed build changed; recheck versions")
	}
	return nil
}
func localVersions(path string) (releaseList, error) {
	b, err := readPartnerBuild(path)
	if err != nil {
		return releaseList{}, err
	}
	r, err := readReleases(b)
	if os.IsNotExist(err) {
		return r, errors.New("no local versions enrolled")
	}
	return r, err
}
func versionsCommand(args []string) error {
	path, err := os.Executable()
	if err != nil {
		return err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if len(args) == 4 && args[0] == "versions" && args[1] == "add" {
		return enrollRelease(path, args[2], args[3])
	}
	if len(args) != 1 {
		return errors.New("use manager versions [add ABSOLUTE_PATH SHA256] | install | rollback")
	}
	r, err := localVersions(path)
	if err != nil {
		return err
	}
	if args[0] == "versions" {
		fmt.Println(r.description())
		return nil
	}
	id, err := r.target(args[0])
	if err != nil {
		return err
	}
	if err = r.activate(id); err != nil {
		return err
	}
	fmt.Printf("Manager %s → %s · installed locally\n", r.installed.id(), id[:12])
	return nil
}
