// Satisfies: S2.7.6.
package direct

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	gohand "github.com/SARTHAK2511/GoHand"
)

const chatGPTBase = gohand.ChatGPTBase

// Serialize account selection, logout and rotation. A login in another
// terminal must never silently change the signer of an open conversation.
func withChatGPT(fn func(*gohand.ChatGPTStore) error) error {
	dir, err := harnessDir("chatgpt")
	if err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "manager.lock"), os.O_CREATE|os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errors.New("ChatGPT login or refresh in progress; try again")
	}
	for _, name := range []string{"auth.json", "host_id", "auth.lock", "manager.lock"} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 1<<20 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || info.Sys().(*syscall.Stat_t).Nlink != 1 {
			return errors.New("unsafe Manager ChatGPT state")
		}
	}
	store, err := gohand.OpenChatGPT(dir)
	if err != nil {
		return err
	}
	return fn(store)
}

func chatGPTIdentity() (id string, err error) {
	err = withChatGPT(func(store *gohand.ChatGPTStore) error {
		var e error
		id, e = store.Identity()
		return e
	})
	return
}

func chatGPTToken(id string, force bool) (token string, err error) {
	err = withChatGPT(func(store *gohand.ChatGPTStore) error {
		var e error
		token, e = store.Token(id, force)
		return e
	})
	return
}

func chatGPTModels(ctx context.Context, id string) ([]string, error) {
	token, err := chatGPTToken(id, false)
	if err != nil {
		return nil, err
	}
	return modelList(ctx, chatGPTBase, token, "chatgpt")
}

func chatGPTAction(action string, out io.Writer) error {
	return withChatGPT(func(store *gohand.ChatGPTStore) error {
		switch action {
		case "login":
			fmt.Fprintln(out, "Sign in to Manager with your ChatGPT plan. This does not change your gateway or Actors.")
			if err := store.Login(); err != nil {
				return err
			}
		case "logout":
			revoked, err := store.Logout()
			if err != nil {
				return errors.New("could not clear Manager ChatGPT sign-in")
			}
			fmt.Fprintln(out, "Signed out of Manager ChatGPT locally.")
			if !revoked {
				return errors.New("server revocation not confirmed; review your ChatGPT connected apps")
			}
			return nil
		}
		id, err := store.Identity()
		if err != nil {
			return err
		}
		if id == "" {
			fmt.Fprintln(out, "Manager ChatGPT · not signed in · manager harness login")
			return nil
		}
		fmt.Fprintf(out, "Manager ChatGPT · signed in · registration %s · manager harness --chatgpt\n", id[:8])
		return nil
	})
}
