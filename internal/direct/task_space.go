package direct

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"manager/internal/project"
	"manager/internal/shell"
)

var errSpace = errors.New("workspace missing or replaced · not using the source folder")

func checkSpace(dir string) error {
	if p, err := filepath.EvalSymlinks(dir); err != nil || p != dir || project.CheckHome(dir) != nil {
		return errSpace
	}
	dot := filepath.Join(dir, ".git")
	if st, err := os.Lstat(dot); err != nil || !st.IsDir() {
		return errSpace
	}
	if key, ok := readPlain(filepath.Join(dot, "manager-root"), 64); !ok || key != filepath.Base(dir) {
		return errSpace
	}
	return nil
}

// A throwaway Git directory exposes only committed objects and refs, not
// upload-pack helpers, hooks, remote URLs, filters or the host index.
func exposeHead(src, bare string) error {
	dot := filepath.Join(src, ".git")
	if st, err := os.Lstat(dot); err != nil || !st.IsDir() || strings.HasPrefix(bare, src+"/") || strings.ContainsAny(src, "\r\n") {
		return errors.New("use a Git root or start blank with b")
	}
	root, err := os.OpenRoot(dot)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range []string{"HEAD", "objects", "refs", "packed-refs", "shallow"} {
		info, e := root.Lstat(name)
		if os.IsNotExist(e) && (name == "packed-refs" || name == "shallow") {
			continue
		}
		folder := name == "objects" || name == "refs"
		if e != nil || folder && !info.IsDir() || !folder && !info.Mode().IsRegular() {
			return errors.New("invalid source Git metadata")
		}
		if name == "HEAD" || name == "shallow" {
			data, err := inputFile(root, name, 1<<20)
			if err != nil {
				return err
			}
			if err = os.WriteFile(filepath.Join(bare, name), data, 0600); err != nil {
				return err
			}
		} else if err = os.Symlink(filepath.Join(dot, name), filepath.Join(bare, name)); err != nil {
			return err
		}
	}
	return nil
}

// Seed from committed HEAD, or start blank (for example, research notes).
// When detaching, the task subtree itself moves separately, even in clean
// mode. Never include a sibling's brief in the published worktree.
func copySpace(parent context.Context, src, dst string, managed, carry bool) error {
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()
	if err := os.Mkdir(dst, 0700); err != nil {
		return err
	}
	home := filepath.Dir(dst)
	if managed {
		if err := checkSpace(src); err != nil {
			return err
		}
	}
	git := func(args ...string) error { return shell.CheckoutGit(ctx, dst, home, args...) }
	bare := ""
	if src != "" {
		bare = filepath.Join(home, "source")
		if err := os.Mkdir(bare, 0700); err != nil {
			return err
		}
		if err := exposeHead(src, bare); err != nil {
			return err
		}
	}
	// A managed blank workspace has an unborn HEAD. Only recognize an empty
	// history when explicitly marked at creation, never on a failed fetch.
	if managed && blankHead(src) {
		bare = ""
	}
	if err := shell.SeedCheckout(ctx, dst, home, bare, "HEAD", "work"); err != nil {
		return errors.New("cannot copy committed HEAD · use b for a blank workspace")
	}
	if bare != "" {
		if err := git("update-ref", "HEAD", "FETCH_HEAD"); err != nil {
			return err
		}
		if err := git("read-tree", "HEAD"); err != nil {
			return err
		}
	} else if err := os.WriteFile(filepath.Join(dst, ".git", "manager-blank"), nil, 0600); err != nil {
		return err
	}
	if managed {
		if err := git("rm", "--cached", "-rq", "--ignore-unmatch", "--", taskDir); err != nil {
			return err
		}
	}
	if carry {
		// Read only via the new repo's index. Include edits, deletions and new
		// nonignored files; exclude all task metadata and leave staging alone.
		if err := git("--work-tree="+src, "add", "-A", "--", ".", ":(exclude)"+taskDir); err != nil {
			return err
		}
	}
	if err := git("checkout-index", "--all"); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(dst, taskDir)); !os.IsNotExist(err) {
		return errors.New("source already contains .work · not overwriting")
	}
	if bare != "" {
		if err := git("reset", "--mixed", "HEAD"); err != nil {
			return err
		}
	} else if err := git("read-tree", "--empty"); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dst, ".git", "manager-root"), []byte(filepath.Base(dst)), 0600)
}
func blankHead(src string) bool {
	dot := filepath.Join(src, ".git")
	if _, err := os.Lstat(filepath.Join(dot, "manager-blank")); err != nil {
		return false
	}
	if head, ok := readPlain(filepath.Join(dot, "HEAD"), 4096); !ok || head != "ref: refs/heads/work\n" {
		return false
	}
	_, ref := os.Lstat(filepath.Join(dot, "refs", "heads", "work"))
	_, packed := os.Lstat(filepath.Join(dot, "packed-refs"))
	return os.IsNotExist(ref) && os.IsNotExist(packed)
}
