// Package session keeps what one call learned so the next call can use it.
package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const keepCreated = 200

type Cookie struct {
	Origin   string    `json:"origin"`
	Name     string    `json:"name"`
	Value    string    `json:"value"`
	Path     string    `json:"path,omitempty"`
	Domain   string    `json:"domain,omitempty"`
	Expires  time.Time `json:"expires,omitzero"`
	Secure   bool      `json:"secure,omitempty"`
	HTTPOnly bool      `json:"http_only,omitempty"`
}

// Created is a request that changed something on a server, kept so it can be found and cleaned up.
type Created struct {
	Method   string    `json:"method"`
	URL      string    `json:"url"`
	Exchange int       `json:"exchange"`
	Time     time.Time `json:"time"`
}

// Token is an OAuth2 access token, kept until it expires so each call does not fetch its own.
type Token struct {
	Value   string    `json:"value"`
	Expires time.Time `json:"expires"`
}

// Session is the stored state. Overlay holds, per environment, the variables scripts set there: the
// environment file itself is never changed.
type Session struct {
	Runtime     map[string]any            `json:"runtime"`
	Overlay     map[string]map[string]any `json:"overlay"`
	Cookies     []Cookie                  `json:"cookies"`
	Created     []Created                 `json:"created"`
	Tokens      map[string]Token          `json:"tokens,omitempty"`
	Environment string                    `json:"environment"`
	Updated     time.Time                 `json:"updated"`
}

// Changes is what one call did. Saving applies it to whatever is stored at that moment, so two calls that
// finish together both keep their changes.
type Changes struct {
	Set         map[string]any
	Removed     []string
	Overlay     map[string]map[string]any
	Cookies     []Cookie
	Created     []Created
	Tokens      map[string]Token
	Environment string
}

func (c Changes) empty() bool {
	return len(c.Set)+len(c.Removed)+len(c.Overlay)+len(c.Cookies)+len(c.Created)+len(c.Tokens) == 0 && c.Environment == ""
}

type Store struct {
	dir  string
	name string
	now  func() time.Time
}

// Open returns the named session of the collection at root. Nothing is read or created yet.
func Open(root, name string) *Store {
	return &Store{dir: filepath.Join(root, ".gru", "sessions"), name: name, now: time.Now}
}

func (s *Store) file() string { return filepath.Join(s.dir, s.name+".json") }

func empty() Session {
	return Session{Runtime: map[string]any{}, Overlay: map[string]map[string]any{}}
}

// Load reads the session. A missing one is empty. A damaged one is set aside and an empty one is returned
// together with an error that says so.
func (s *Store) Load() (Session, error) {
	raw, err := os.ReadFile(s.file())
	if errors.Is(err, fs.ErrNotExist) {
		return empty(), nil
	}
	if err != nil {
		return empty(), err
	}
	stored := empty()
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&stored); err != nil {
		aside := fmt.Sprintf("%s.damaged-%d", s.file(), s.now().Unix())
		os.Rename(s.file(), aside)
		return empty(), fmt.Errorf("the session file was damaged and has been set aside as %s; starting with an empty session", filepath.Base(aside))
	}
	if stored.Runtime == nil {
		stored.Runtime = map[string]any{}
	}
	if stored.Overlay == nil {
		stored.Overlay = map[string]map[string]any{}
	}
	stored.Cookies = slices.DeleteFunc(stored.Cookies, func(c Cookie) bool { return !c.Expires.IsZero() && c.Expires.Before(s.now()) })
	maps.DeleteFunc(stored.Tokens, func(_ string, t Token) bool { return t.Expires.Before(s.now()) })
	return stored, nil
}

func sameCookie(a, b Cookie) bool {
	return a.Origin == b.Origin && a.Name == b.Name && a.Path == b.Path && a.Domain == b.Domain
}

func (c Changes) apply(stored *Session) {
	for name, value := range c.Set {
		stored.Runtime[name] = value
	}
	for _, name := range c.Removed {
		delete(stored.Runtime, name)
	}
	for environment, variables := range c.Overlay {
		if stored.Overlay[environment] == nil {
			stored.Overlay[environment] = map[string]any{}
		}
		for name, value := range variables {
			stored.Overlay[environment][name] = value
		}
	}
	for _, cookie := range c.Cookies {
		stored.Cookies = slices.DeleteFunc(stored.Cookies, func(old Cookie) bool { return sameCookie(old, cookie) })
		stored.Cookies = append(stored.Cookies, cookie)
	}
	if len(c.Tokens) > 0 && stored.Tokens == nil {
		stored.Tokens = map[string]Token{}
	}
	maps.Copy(stored.Tokens, c.Tokens)
	stored.Created = append(stored.Created, c.Created...)
	if extra := len(stored.Created) - keepCreated; extra > 0 {
		stored.Created = stored.Created[extra:]
	}
	if c.Environment != "" {
		stored.Environment = c.Environment
	}
}

// Save applies one call's changes to the stored session, under the lock, and replaces the file in one step.
func (s *Store) Save(changes Changes) error {
	if changes.empty() {
		return nil
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()

	stored, _ := s.Load()
	changes.apply(&stored)
	stored.Updated = s.now().UTC()
	raw, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", s.file(), os.Getpid())
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.file())
}

// Reset removes the stored session.
func (s *Store) Reset() error {
	err := os.Remove(s.file())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
