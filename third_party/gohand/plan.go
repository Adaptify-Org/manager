package gohand

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/auth"
)

const ChatGPTBase = auth.Resource

// ChatGPTStore is only used under the host's private directory and lock.
// Never let an empty path or another CLI's auth environment select a store.
type ChatGPTStore struct{ store *auth.Store }

func OpenChatGPT(root string) (*ChatGPTStore, error) {
	if root == "" || auth.AuthBase() != "https://auth.openai.com" {
		return nil, errors.New("ChatGPT requires Manager storage and the official OpenAI issuer")
	}
	store := auth.NewStore(root)
	store.Manager = true
	return &ChatGPTStore{store}, nil
}

func (s *ChatGPTStore) Login() error {
	options := auth.DefaultOptions()
	options.Manager = true
	// Always register after a logout, never reuse another client's registration.
	signedIn, err := s.store.HasLogin()
	if err != nil {
		return err
	}
	options.NewAccount = !signedIn
	if !signedIn {
		// An expired registration is different from an intentional logout.
		// Login verifies both the existing issued client and subject before save.
		acct, err := s.store.Active()
		if err != nil {
			return err
		}
		if acct != nil {
			renew, _ := acct.Get("manager_renewal")
			if renew == true {
				field := func(key string) string { v, _ := acct.Get(key); str, _ := v.(string); return str }
				if field("issuer") != "https://auth.openai.com" || field("client_id") == "" || field("subject") == "" {
					return errors.New("cannot renew invalid Manager registration")
				}
				options.NewAccount = false
			}
		}
	}
	_, _, err = auth.Login(s.store, options)
	if err != nil {
		return errors.New("ChatGPT browser sign-in did not complete; retry manager harness login")
	}
	return nil
}

func (s *ChatGPTStore) Logout() (bool, error) { return auth.Logout(s.store) }

// Identity survives access-token rotation. No token, email or subject is a
// session identifier. Distinct OAuth registrations cannot inherit grants.
func (s *ChatGPTStore) Identity() (string, error) {
	a, err := s.store.Active()
	if err != nil {
		return "", errors.New("cannot load Manager ChatGPT account")
	}
	return registrationID(a)
}

// RegistrationIDs lists opaque plan registrations without selecting an account,
// refreshing access, or exposing account records to the caller.
func (s *ChatGPTStore) RegistrationIDs() ([]string, error) {
	data, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	raw, _ := data.Get("accounts")
	accounts, ok := raw.(auth.Obj)
	if !ok {
		return nil, errors.New("invalid Manager ChatGPT accounts")
	}
	var ids []string
	for _, key := range accounts.Keys() {
		raw, _ := accounts.Get(key)
		a, _ := raw.(auth.Obj)
		if id, err := registrationID(a); err == nil && id != "" {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func registrationID(a auth.Obj) (string, error) {
	if a == nil {
		return "", nil
	}
	field := func(k string) string { v, _ := a.Get(k); x, _ := v.(string); return x }
	plan, _ := a.Get("plan_usage")
	if field("refresh_token") == "" {
		return "", nil
	}
	if plan != true || field("issuer") != "https://auth.openai.com" || field("subject") == "" || field("client_id") == "" || field("access_token") == "" {
		return "", errors.New("ChatGPT plan access missing; run manager harness login")
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(field("issuer")+"\x00"+field("subject")+"\x00"+field("client_id")))), nil
}

func (s *ChatGPTStore) Token(id string, force bool) (string, error) {
	current, err := s.Identity()
	if err != nil || id == "" || current != id {
		return "", errors.New("ChatGPT account unavailable or changed")
	}
	token, err := s.store.AccessToken(force, 20*time.Second)
	if err != nil {
		return "", errors.New("cannot refresh ChatGPT sign-in; run manager harness login")
	}
	current, err = s.Identity()
	if err != nil || current != id {
		return "", errors.New("ChatGPT account changed during refresh")
	}
	return token, nil
}
