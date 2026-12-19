package runner

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/arpitnath/gru/internal/session"
)

const (
	loginRequest = "info:\n  name: login\n  type: http\n\nhttp:\n  method: POST\n  url: \"{{host}}/login\"\n\nruntime:\n  scripts:\n    - type: after-response\n      code: |-\n        bru.setVar(\"token\", res.body.token);\n        bru.setEnvVar(\"tenant\", \"acme\");\n"
	meRequest    = "info:\n  name: me\n  type: http\n\nhttp:\n  method: GET\n  url: \"{{host}}/me?tenant={{tenant}}\"\n  headers:\n    - name: authorization\n      value: \"Bearer {{token}}\"\n"
)

func loginAPI(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/login" {
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
		fmt.Fprint(w, `{"token":"tok_1"}`)
		return
	}
	cookie, _ := r.Cookie("sid")
	if r.Header.Get("Authorization") != "Bearer tok_1" || cookie == nil || r.URL.Query().Get("tenant") != "acme" {
		w.WriteHeader(http.StatusUnauthorized)
	}
}

func sessionFixture(t *testing.T) fixture {
	return setup(t, map[string]string{"login.yml": loginRequest, "me.yml": meRequest}, loginAPI)
}

func TestLoginInOneCallIsUsedByTheNext(t *testing.T) {
	f := sessionFixture(t)
	f.runner.Run("login")
	if err := f.runner.Close(); err != nil {
		t.Fatal(err)
	}
	second := f.again(t, Options{})
	if res := second.Run("me"); res.Exchange.Response.Status != 200 {
		t.Fatalf("the next call got %d: the token, the cookie or the environment change was not kept", res.Exchange.Response.Status)
	}
}

func TestScriptEnvironmentChangeStaysOutOfTheFile(t *testing.T) {
	f := sessionFixture(t)
	file := filepath.Join(f.root, "environments", "local.yml")
	before, _ := os.ReadFile(file)
	f.runner.Run("login")
	f.runner.Close()
	after, _ := os.ReadFile(file)
	if string(before) != string(after) {
		t.Fatal("running a request changed the environment file")
	}
	stored, _ := session.Open(f.root, "default").Load()
	if stored.Overlay["local"]["tenant"] != "acme" {
		t.Fatalf("the change is not in the session: %+v", stored.Overlay)
	}
}

func TestFreshIgnoresWhatWasStored(t *testing.T) {
	f := sessionFixture(t)
	f.runner.Run("login")
	f.runner.Close()
	if res := f.again(t, Options{Fresh: true}).Run("me"); res.Exchange.Response.Status != 401 {
		t.Fatalf("a fresh call got %d, want 401: it used stored state", res.Exchange.Response.Status)
	}
}

func TestSessionsAreSeparateByName(t *testing.T) {
	f := sessionFixture(t)
	f.runner.Run("login")
	f.runner.Close()
	if res := f.again(t, Options{Session: "other"}).Run("me"); res.Exchange.Response.Status != 401 {
		t.Fatalf("another session got %d, want 401", res.Exchange.Response.Status)
	}
}

func TestWritesAreNotedAsCreated(t *testing.T) {
	f := sessionFixture(t)
	f.runner.Run("login")
	f.runner.Run("me")
	f.runner.Close()
	stored, _ := session.Open(f.root, "default").Load()
	if len(stored.Created) != 1 || stored.Created[0].Method != "POST" || stored.Created[0].Exchange != 1 {
		t.Fatalf("created = %+v, want only the POST", stored.Created)
	}
}

func TestNothingToSaveWritesNoSessionFile(t *testing.T) {
	f := setup(t, map[string]string{"plain.yml": request("GET", "/x", "")}, ok)
	f.runner.Run("plain")
	f.runner.Close()
	if _, err := os.Stat(filepath.Join(f.root, ".gru", "sessions", "default.json")); err == nil {
		t.Fatal("a session file was written for a call that changed nothing")
	}
}
