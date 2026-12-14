// Checked Git candidates for private plan runs.
// Satisfies: S1.21.2.
package shell

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Check the exact submission in a fresh sandbox. Make a Git bundle before
// any proposed code runs and move it outside the sandbox. Never use an
// agent's repository, config or index to produce a release artifact.
// Satisfies: S1.21.2.
func (c Config) Check(ctx context.Context, change Change) (string, string) {
	dst := c.Review("check")
	clean, err := dst.Stage(ctx, change)
	if err != nil {
		return "", "staging_failed"
	}
	defer clean()
	files, err := dst.transfer(ctx, "/usr/bin/git diff --cached --name-only -z")
	if err != nil {
		return "", "paths_failed"
	}
	checks, ok := candidateChecks(files)
	if !ok {
		return "", "unsupported_path"
	}
	return dst.bundle(ctx, checks)
}

const makeBundle = `set -eu
/usr/bin/git diff --cached --check
tree=$(/usr/bin/git write-tree)
commit=$(/usr/bin/git commit-tree "$tree" -p HEAD -m 'Private plan candidate')
/usr/bin/git update-ref refs/heads/candidate "$commit"
/usr/bin/git bundle create ../candidate.bundle refs/heads/candidate ^HEAD
printf '%s' "$commit"
`

func (c Config) bundle(ctx context.Context, checks []string) (string, string) {
	out, err := c.transfer(ctx, makeBundle)
	if err != nil || !gitObject.Match(out) {
		return "", "diff_or_bundle_failed"
	}
	dir := filepath.Dir(c.store)
	tmp := c.store + ".bundle"
	if os.Rename(filepath.Join(c.store+".dev", "candidate.bundle"), tmp) != nil {
		return "", "storage_failed"
	}
	defer os.Remove(tmp)
	if os.Chmod(tmp, 0600) != nil {
		return "", "storage_failed"
	}
	for _, cmd := range checks {
		if _, err := c.transfer(ctx, cmd); err != nil {
			return "", "checks_failed"
		}
	}
	if ctx.Err() != nil || os.Rename(tmp, filepath.Join(dir, string(out)+".bundle")) != nil {
		return "", "storage_failed"
	}
	return string(out), "passed"
}

// Only fixed checks over simple relative paths. Any project code they run
// inherits the same offline development sandbox as the original executor.
var checkPath = regexp.MustCompile(`^[a-zA-Z0-9._/-]+$`)

func candidateChecks(files []byte) ([]string, bool) {
	commands := map[string]bool{}
	packages := map[string][]string{}
	if len(files) < 2 || files[len(files)-1] != 0 {
		return nil, false
	}
	for _, raw := range bytes.Split(files[:len(files)-1], []byte{0}) {
		path := string(raw)
		if !checkPath.Match(raw) || !filepath.IsLocal(path) || filepath.Clean(path) != path {
			return nil, false
		}
		switch filepath.Ext(path) {
		case ".go":
			dir := filepath.Dir(path)
			test := strings.TrimSuffix(strings.TrimSuffix(path, ".go"), "_test") + "_test.go"
			packages[dir] = append(packages[dir], "./"+test)
		case ".mod", ".sum":
			commands["go test -count=1 ./..."] = true
		case ".sh":
			commands["if test -f ./"+path+"; then /bin/sh -n ./"+path+"; fi"] = true
		case ".ts", ".tsx":
			parts := strings.Split(path, "/")
			if len(parts) < 3 || parts[0] != "apps" {
				return nil, false
			}
			commands["apps/node_modules/.bin/tsc --noEmit -p apps/"+parts[1]] = true
		case ".js", ".mjs", ".cjs":
			commands["if test -f ./"+path+"; then node --check ./"+path+"; fi"] = true
		}
	}
	for dir, tests := range packages {
		commands[goChecks("./"+dir, tests)] = true
	}
	var checks []string
	for command := range commands {
		checks = append(checks, command)
	}
	sort.Strings(checks)
	return checks, true
}

// Host integration tests may depend on services outside this sandbox.
// Vet the entire package, then select tests from affected files. Only
// identifier characters enter the regex. No repository text becomes shell
// syntax. A failed test can never trigger a retry with a narrower filter.
func goChecks(dir string, tests []string) string {
	return "set -eu\npkg=" + dir + "\nset -- " + strings.Join(tests, " ") + `
go vet "$pkg"
pattern=""
for file in "$@"; do
  if test -f "$file"; then
    names=$(/usr/bin/awk '/^func Test[A-Za-z0-9_]+\(/ {
      sub(/^func /, ""); sub(/\(.*/, ""); print
    }' "$file")
    for name in $names; do pattern="${pattern:+$pattern|}$name"; done
  fi
done
if test -z "$pattern"; then
  go test -count=1 "$pkg"
else
  result=$(go test -v -count=1 -run "^($pattern)$" "$pkg")
  printf '%s\n' "$result" | /usr/bin/grep -q '^--- PASS: Test'
fi
`
}
