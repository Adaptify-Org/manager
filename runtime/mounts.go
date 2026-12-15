package runtime

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"

	"manager/agent"
	"manager/internal/driver"
	"manager/internal/volume"
)

// Mounts separates shared declarations, local saved settings and the
// current Process. The same target can be occupied only once.
// Satisfies: F1.17.
type Mounts struct {
	Compose []string `json:"compose,omitempty"`
	Saved   []string `json:"saved,omitempty"`
	Live    []string `json:"live,omitempty"`
	File    string   `json:"file"`
}

type mountedActor struct {
	Volumes []string `yaml:"volumes,flow"`
}
type mountFile struct {
	Version int                     `yaml:"version"`
	Actors  map[string]mountedActor `yaml:"actors"`
}

var invalidMount = errors.New("invalid or unsafe private volume configuration")

func (h *Host) mounts(name string, a agent.Actor, p *Process) (Mounts, error) {
	v := Mounts{Compose: a.Volumes, File: filepath.Join(h.home, "mount-"+name+".compose.yaml")}
	if p != nil {
		v.Live = p.Volumes
	}
	f, err := os.OpenFile(v.File, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return v, nil
	}
	if err != nil {
		return v, invalidMount
	}
	defer f.Close()
	info, err := f.Stat()
	// Manager reads the file whole; 64 KiB holds about a thousand saved
	// mounts, and the bound keeps a damaged file from filling memory.
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 65536 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return v, invalidMount
	}
	dec := yaml.NewDecoder(io.LimitReader(f, 65537))
	dec.KnownFields(true)
	var doc mountFile
	if dec.Decode(&doc) != nil || dec.Decode(new(any)) != io.EOF || doc.Version != 1 || len(doc.Actors) != 1 {
		return v, invalidMount
	}
	item, ok := doc.Actors[name]
	if !ok {
		return v, invalidMount
	}
	v.Saved = item.Volumes
	return v, nil
}

func (v Mounts) all() []string { return slices.Concat(v.Compose, v.Saved, v.Live) }

// Project turns use only their own saved aliases. A plain session cannot
// resolve an ambiguous path and must select a project in its request.
func (v Mounts) forProject(project string) []string {
	if project == "" {
		return v.all()
	}
	active := slices.Clone(v.Compose)
	for _, spec := range v.Saved {
		source, _, ok := volume.Parse(spec)
		if !ok || source == project {
			active = append(active, spec)
		}
	}
	return append(active, v.Live...)
}

func mountConfig(name string, specs []string) ([]byte, error) {
	return yaml.Marshal(mountFile{1, map[string]mountedActor{name: {specs}}})
}

func (v Mounts) save(name string) error {
	data, err := mountConfig(name, v.Saved)
	if err != nil || len(data) > 65536 {
		return invalidMount
	}
	f, err := os.CreateTemp(filepath.Dir(v.File), ".mount-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), v.File)
}

// Mount changes only a named volume on a predeclared Agentfile target.
// Empty spec lists the effective configuration. Saving does not grant a read.
func (h *Host) Mount(name, spec string, save, remove bool) (Mounts, error) {
	var result Mounts
	err := h.locked(func(r *Registry) error {
		a, ok := r.Actors[name]
		if !ok {
			return errors.New("unknown Actor")
		}
		var live *Process
		for i := range r.Processes {
			p := &r.Processes[i]
			if p.Actor == name && p.active() && !p.Resident() && p.From == "" {
				if live != nil {
					return errors.New("multiple active Processes, wait for a single run")
				}
				live = p
			}
		}
		v, err := h.mounts(name, a, live)
		if err != nil {
			return err
		}
		if spec == "" {
			result = v
			return nil
		}
		before := slices.Clone(v.Saved)
		if remove {
			source, target, err := v.detach(spec)
			if err != nil {
				return err
			}
			r.revokeMount(name, source, target)
		} else {
			if !slices.Contains(r.AccessFor(name).MCP["manager"], "read") {
				return errors.New("Actor needs manager.read and a declared volume target")
			}
			if err := v.attach(h, name, a, live, spec, save); err != nil {
				return err
			}
		}
		if live != nil {
			live.Volumes = v.Live
		}
		if !slices.Equal(before, v.Saved) {
			if err := v.save(name); err != nil {
				return err
			}
		}
		result = v
		return h.save(r)
	})
	return result, err
}

func (v *Mounts) attach(h *Host, name string, a agent.Actor, live *Process, spec string, save bool) error {
	source, _, ok := volume.Parse(spec)
	if !ok {
		return errors.New("use NAME:/target:ro")
	}
	if live != nil && live.Project != "" && live.Project != source {
		return errors.New("volume does not match the running project")
	}
	if _, ok := driver.Storage(h.home, name, a, source); !ok {
		return errors.New("volume not declared on every private connection")
	}
	if save {
		v.Live = slices.DeleteFunc(v.Live, func(s string) bool { return s == spec })
		if !slices.Contains(v.Saved, spec) {
			v.Saved = append(v.Saved, spec)
		}
	} else {
		if live == nil {
			return errors.New("no running Process, use --save to mount for future runs")
		}
		if !slices.Contains(v.all(), spec) {
			v.Live = append(v.Live, spec)
		}
	}
	if live != nil && live.Project != "" {
		return a.ValidateVolumes(v.forProject(live.Project))
	}
	return a.ValidateVolumes(v.all())
}

func (v *Mounts) detach(request string) (string, string, error) {
	var spec string
	for _, s := range slices.Concat(v.Live, v.Saved) {
		_, dest, ok := volume.Parse(s)
		if !ok || dest != request && s != request {
			continue
		}
		if spec != "" && s != spec {
			return "", "", errors.New("several projects use that path, specify VOLUME:/target:ro")
		}
		spec = s
	}
	if spec == "" {
		return "", "", errors.New("no local mount at that target, change Compose for a declared volume")
	}
	match := func(s string) bool { return s == spec }
	v.Live = slices.DeleteFunc(v.Live, match)
	v.Saved = slices.DeleteFunc(v.Saved, match)
	source, target, _ := volume.Parse(spec)
	return source, target, nil
}

func (r *Registry) revokeMount(name, source, target string) {
	for i := range r.Processes {
		for j := range r.Processes[i].Permissions {
			q := &r.Processes[i].Permissions[j]
			if q.Actor == name && q.Volume == source && (q.Tool == "manager.read" || q.Tool == "manager.workspace") &&
				(q.Target == target || strings.HasPrefix(q.Target, target+"/")) && (q.State == "pending" || q.State == "approved") {
				q.close("revoked", time.Now().UTC())
			}
		}
	}
}
