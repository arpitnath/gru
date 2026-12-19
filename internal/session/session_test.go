package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

func clock() time.Time { return now }

func open(t *testing.T, root string) *Store {
	t.Helper()
	return &Store{dir: filepath.Join(root, ".gru", "sessions"), name: "default", now: clock}
}

func TestSaveThenLoad(t *testing.T) {
	root := t.TempDir()
	changes := Changes{
		Set:         map[string]any{"token": "tok_1", "count": json.Number("3")},
		Overlay:     map[string]map[string]any{"local": {"host": "http://x"}},
		Cookies:     []Cookie{{Origin: "http://x", Name: "sid", Value: "abc", Path: "/"}},
		Created:     []Created{{Method: "POST", URL: "http://x/orders", Exchange: 4, Time: now}},
		Environment: "local",
	}
	if err := open(t, root).Save(changes); err != nil {
		t.Fatal(err)
	}
	got, err := open(t, root).Load()
	if err != nil {
		t.Fatal(err)
	}
	if got.Runtime["token"] != "tok_1" || got.Overlay["local"]["host"] != "http://x" || len(got.Cookies) != 1 || len(got.Created) != 1 || got.Environment != "local" {
		t.Fatalf("loaded %+v", got)
	}
	info, _ := os.Stat(filepath.Join(root, ".gru", "sessions", "default.json"))
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("session file mode is %v, want readable only by the user", info.Mode().Perm())
	}
}

func TestParallelCallsLoseNothing(t *testing.T) {
	root := t.TempDir()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := open(t, root).Save(Changes{Set: map[string]any{fmt.Sprintf("v%d", i): i}}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	got, err := open(t, root).Load()
	if err != nil || len(got.Runtime) != 20 {
		t.Fatalf("%d of 20 variables kept (%v)", len(got.Runtime), err)
	}
}

func TestRemoveAndOverwrite(t *testing.T) {
	root := t.TempDir()
	open(t, root).Save(Changes{Set: map[string]any{"a": "1", "b": "2"}})
	open(t, root).Save(Changes{Set: map[string]any{"a": "changed"}, Removed: []string{"b"}})
	got, _ := open(t, root).Load()
	if got.Runtime["a"] != "changed" || len(got.Runtime) != 1 {
		t.Fatalf("runtime = %v", got.Runtime)
	}
}

func TestDamagedFileStartsEmptyAndIsKept(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".gru", "sessions")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "default.json"), []byte("{not json"), 0o600)
	got, err := open(t, root).Load()
	if err == nil || len(got.Runtime) != 0 {
		t.Fatalf("want an empty session and a warning, got %+v, %v", got, err)
	}
	kept, _ := filepath.Glob(filepath.Join(dir, "default.json.damaged*"))
	if len(kept) != 1 {
		t.Fatalf("the damaged file was not kept aside: %v", kept)
	}
}

func TestExpiredCookiesAreDropped(t *testing.T) {
	root := t.TempDir()
	open(t, root).Save(Changes{Cookies: []Cookie{
		{Origin: "http://x", Name: "old", Value: "1", Expires: now.Add(-time.Hour)},
		{Origin: "http://x", Name: "live", Value: "2", Expires: now.Add(time.Hour)},
		{Origin: "http://x", Name: "session", Value: "3"},
	}})
	got, _ := open(t, root).Load()
	if len(got.Cookies) != 2 {
		t.Fatalf("cookies kept: %+v", got.Cookies)
	}
}

func TestACookieWithTheSameNameReplacesTheOld(t *testing.T) {
	root := t.TempDir()
	open(t, root).Save(Changes{Cookies: []Cookie{{Origin: "http://x", Name: "sid", Value: "old", Path: "/"}}})
	open(t, root).Save(Changes{Cookies: []Cookie{{Origin: "http://x", Name: "sid", Value: "new", Path: "/"}}})
	got, _ := open(t, root).Load()
	if len(got.Cookies) != 1 || got.Cookies[0].Value != "new" {
		t.Fatalf("cookies = %+v", got.Cookies)
	}
}

func TestCreatedKeepsTheLastTwoHundred(t *testing.T) {
	root := t.TempDir()
	var many []Created
	for i := range 250 {
		many = append(many, Created{Method: "POST", URL: "http://x", Exchange: i + 1})
	}
	open(t, root).Save(Changes{Created: many})
	got, _ := open(t, root).Load()
	if len(got.Created) != 200 || got.Created[199].Exchange != 250 {
		t.Fatalf("%d kept, last is r%d", len(got.Created), got.Created[len(got.Created)-1].Exchange)
	}
}

func TestResetClears(t *testing.T) {
	root := t.TempDir()
	open(t, root).Save(Changes{Set: map[string]any{"a": "1"}})
	if err := open(t, root).Reset(); err != nil {
		t.Fatal(err)
	}
	got, err := open(t, root).Load()
	if err != nil || len(got.Runtime) != 0 {
		t.Fatalf("after reset: %+v, %v", got, err)
	}
}

func TestAStaleLockIsTaken(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".gru", "sessions")
	os.MkdirAll(dir, 0o700)
	lock := filepath.Join(dir, "default.lock")
	os.WriteFile(lock, nil, 0o600)
	old := time.Now().Add(-time.Minute)
	os.Chtimes(lock, old, old)
	if err := open(t, root).Save(Changes{Set: map[string]any{"a": "1"}}); err != nil {
		t.Fatalf("a lock left behind a minute ago stopped the save: %v", err)
	}
}

func TestUnwritableFolderIsAnError(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, ".gru"), []byte("a file where the folder should be"), 0o600)
	if err := open(t, root).Save(Changes{Set: map[string]any{"a": "1"}}); err == nil {
		t.Fatal("want an error")
	}
}
