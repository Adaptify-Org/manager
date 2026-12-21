// Satisfies: S2.7.6.
package direct

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"unicode/utf8"
)

// Open through the workspace root, never by following project-controlled
// links to unrelated locations. Use nonblocking reads to reject FIFOs.
func inputFile(root *os.Root, name string, limit int64) ([]byte, error) {
	if !filepath.IsLocal(name) || filepath.Clean(name) != name {
		return nil, errors.New("expected a workspace-relative path")
	}
	for parent := filepath.Dir(name); parent != "."; parent = filepath.Dir(parent) {
		st, err := root.Lstat(parent)
		if err != nil || !st.IsDir() {
			return nil, errors.New("not a workspace directory")
		}
	}
	st, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > limit || st.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, errors.New("unsupported file, link or size")
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(st, info) {
		return nil, errors.New("file changed")
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, errors.New("unreadable or oversized file")
	}
	return b, nil
}

// Skills expose metadata, never execute a script or modify a grant. An explicit
// invocation inserts a path for the model to read. Project definitions win by name.
type Skill struct {
	Name, Description, Path string
	Manual                  bool
}

var skillID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`)

func discoverSkills(cwd string) []Skill {
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return nil
	}
	defer root.Close()
	found := map[string]Skill{}
	for _, dir := range []string{".agents/skills", ".freehand/skills", ".manager/skills"} {
		st, err := root.Lstat(filepath.Dir(dir))
		if err != nil || !st.IsDir() {
			continue
		}
		st, err = root.Lstat(dir)
		if err != nil || !st.IsDir() {
			continue
		}
		f, err := root.Open(dir)
		if err != nil {
			continue
		}
		entries, _ := f.ReadDir(1024)
		f.Close()
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, e := range entries {
			if !e.IsDir() || !skillID.MatchString(e.Name()) {
				continue
			}
			path := filepath.Join(dir, e.Name(), "SKILL.md")
			b, err := inputFile(root, path, 256<<10)
			if err != nil || !utf8.Valid(b) {
				continue
			}
			skill := Skill{Name: e.Name(), Path: path}
			lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
			if strings.TrimSpace(lines[0]) == "---" {
				key := ""
				for _, line := range lines[1:] {
					if strings.TrimSpace(line) == "---" {
						break
					}
					if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
						if key == "description" {
							skill.Description += " " + strings.TrimSpace(line)
						}
						continue
					}
					k, v, ok := strings.Cut(line, ":")
					if !ok {
						continue
					}
					key = strings.TrimSpace(k)
					v = strings.Trim(strings.TrimSpace(v), "\"'")
					switch key {
					case "name":
						skill.Name = v
					case "description":
						skill.Description = strings.Trim(v, "|>-")
					case "disable-model-invocation":
						switch strings.ToLower(v) {
						case "true", "yes", "1":
							skill.Manual = true
						}
					}
				}
			}
			if !skillID.MatchString(skill.Name) {
				continue
			}
			desc := []rune(strings.Join(strings.Fields(skill.Description), " "))
			skill.Description = string(desc[:min(len(desc), 500)])
			found[skill.Name] = skill
		}
	}
	out := make([]Skill, 0, len(found))
	for _, s := range found {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
func skillCatalog(skills []Skill) string {
	var b strings.Builder
	for _, s := range skills {
		if !s.Manual && b.Len() < 32000 {
			fmt.Fprintf(&b, "- %s (%s): %s\n", s.Name, s.Path, s.Description)
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return "\nAvailable project skills (read SKILL.md when relevant):\n" + b.String()
}

func (chat *Chat) Skills() []Skill {
	if chat.c == nil || !chat.c.live || chat.c.engine == nil {
		return nil
	}
	return chat.c.skills
}
func (chat *Chat) PrepareSkill(name string) (string, error) {
	for _, s := range chat.Skills() {
		if s.Name == name {
			return "Use the project skill @" + s.Path + ". ", nil
		}
	}
	return "", errors.New("unknown skill")
}

// Mention completion is local: insert a path, not the file contents.
func (chat *Chat) Complete(prefix string) []string {
	if strings.Contains(prefix, "..") || filepath.IsAbs(prefix) {
		return nil
	}
	if chat.c == nil || !chat.c.live {
		return nil
	}
	dir, part := filepath.Split(prefix)
	dir = filepath.Clean(dir)
	if !filepath.IsLocal(dir) {
		return nil
	}
	root, err := os.OpenRoot(chat.c.cwd)
	if err != nil {
		return nil
	}
	defer root.Close()
	for p := dir; p != "."; p = filepath.Dir(p) {
		st, e := root.Lstat(p)
		if e != nil || !st.IsDir() {
			return nil
		}
	}
	f, err := root.Open(dir)
	if err != nil {
		return nil
	}
	defer f.Close()
	entries, _ := f.ReadDir(5000)
	var matches []string
	for _, entry := range entries {
		n := entry.Name()
		if !strings.HasPrefix(n, part) || strings.HasPrefix(n, ".") && !strings.HasPrefix(part, ".") || entry.Type()&os.ModeSymlink != 0 || n == ".git" || n == "node_modules" || strings.ContainsAny(n, "\r\n\t") {
			continue
		}
		name := filepath.Join(dir, n)
		if entry.IsDir() {
			name += "/"
		}
		matches = append(matches, name)
	}
	sort.Strings(matches)
	return matches
}

// Only the explicit @image:path form attaches bytes. Text, plain @paths,
// pasted logs and model-generated messages do not imply upload consent.
func imageInputs(cwd, prompt string) ([]string, error) {
	var urls []string
	var root *os.Root
	for _, token := range strings.Fields(prompt) {
		path, ok := strings.CutPrefix(token, "@image:")
		if !ok {
			continue
		}
		if len(urls) >= 4 {
			return nil, errors.New("attach at most four images per message")
		}
		if root == nil {
			var err error
			root, err = os.OpenRoot(cwd)
			if err != nil {
				return nil, err
			}
			defer root.Close()
		}
		b, err := inputFile(root, path, 4000000)
		if err != nil {
			return nil, fmt.Errorf("image %q: %w", path, err)
		}
		mime := http.DetectContentType(b)
		switch mime {
		case "image/png", "image/jpeg", "image/gif", "image/webp":
		default:
			return nil, errors.New("expected a PNG, JPEG, GIF or WebP image")
		}
		urls = append(urls, "data:"+mime+";base64,"+base64.StdEncoding.EncodeToString(b))
	}
	return urls, nil
}
