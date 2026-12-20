package runner

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/arpitnath/gru/internal/journal"
	"github.com/arpitnath/gru/internal/model"
	"github.com/arpitnath/gru/internal/workspace"
)

type fixture struct {
	runner  *Runner
	journal *journal.Journal
	hits    *atomic.Int32
	root    string
}

// again is a second gru call in the same collection.
func (f fixture) again(t *testing.T, opt Options) *Runner {
	t.Helper()
	ws, err := workspace.Open(f.root)
	if err != nil {
		t.Fatal(err)
	}
	opt.Environment = "local"
	r, err := New(ws, journal.Open(f.root), opt)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func request(method, path, extra string) string {
	return fmt.Sprintf("info:\n  name: r\n  type: http\n\nhttp:\n  method: %s\n  url: \"{{host}}%s\"\n%s", method, path, extra)
}

func setup(t *testing.T, files map[string]string, handler http.HandlerFunc) fixture {
	t.Helper()
	hits := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		handler(w, r)
	}))
	t.Cleanup(server.Close)

	root := t.TempDir()
	files["opencollection.yml"] = "opencollection: \"1.0.0\"\ninfo:\n  name: test\n"
	files["environments/local.yml"] = "name: local\nvariables:\n  - name: host\n    value: " + server.URL + "\n"
	for name, content := range files {
		path := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	j := journal.Open(root)
	r, err := New(ws, j, Options{Environment: "local"})
	if err != nil {
		t.Fatal(err)
	}
	return fixture{r, j, hits, root}
}

func ok(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, `{"ok":true,"n":7}`)
}

const (
	passing = "\nruntime:\n  assertions:\n    - expression: res.status\n      operator: eq\n      value: \"200\"\n"
	failing = "\nruntime:\n  assertions:\n    - expression: res.body.n\n      operator: eq\n      value: \"8\"\n"
	// computed is a check only the script engine can decide.
	computed = "\nruntime:\n  assertions:\n    - expression: res.body.n + 1\n      operator: eq\n      value: \"8\"\n"
	throws   = "\nruntime:\n  scripts:\n    - type: before-request\n      code: |-\n        throw new Error(\"stop here\");\n"
)

func TestPlainRequestCompletesAndSkipsTheBox(t *testing.T) {
	f := setup(t, map[string]string{"plain.yml": request("GET", "/x", "")}, ok)
	res := f.runner.Run("plain")
	if res.Exchange.State != model.Completed || res.Exchange.Response.Status != 200 {
		t.Fatalf("exchange = %+v", res.Exchange)
	}
	if f.runner.boxStarts != 0 {
		t.Fatalf("a request with no scripts started the Box %d times", f.runner.boxStarts)
	}
	if string(res.Body) != `{"ok":true,"n":7}` {
		t.Fatalf("body = %q", res.Body)
	}
}

func TestEveryRequestProducesOneRecordedExchange(t *testing.T) {
	f := setup(t, map[string]string{
		"good.yml":    request("GET", "/x", passing),
		"bad.yml":     request("GET", "/x", failing),
		"script.yml":  request("GET", "/x", throws),
		"nowhere.yml": "info:\n  name: r\n  type: http\n\nhttp:\n  method: GET\n  url: \"http://127.0.0.1:1/x\"\n",
	}, ok)
	want := map[string]model.State{"good": model.Completed, "bad": model.Completed, "script": model.NotSent, "nowhere": model.NotSent}
	for path, state := range want {
		res := f.runner.Run(path)
		if res.Exchange.State != state {
			t.Errorf("%s: state %q, want %q (%v)", path, res.Exchange.State, state, res.Exchange.Problem)
		}
		if res.Exchange.ID == 0 {
			t.Errorf("%s: not recorded", path)
		}
	}
	lines, _ := f.journal.Recent(10, "")
	if len(lines) != len(want) {
		t.Fatalf("journal has %d exchanges, want %d", len(lines), len(want))
	}
}

func TestBeforeScriptFailureSendsNothing(t *testing.T) {
	f := setup(t, map[string]string{"script.yml": request("GET", "/x", throws)}, ok)
	res := f.runner.Run("script")
	if f.hits.Load() != 0 {
		t.Fatalf("%d requests reached the server", f.hits.Load())
	}
	if res.Exchange.Problem == nil || res.Exchange.Problem.Class != model.Refused || !strings.Contains(res.Exchange.Problem.Message, "stop here") {
		t.Fatalf("problem = %+v", res.Exchange.Problem)
	}
}

func TestFailedCheckIsRecordedWithWhatWasFound(t *testing.T) {
	f := setup(t, map[string]string{"bad.yml": request("GET", "/x", failing)}, ok)
	res := f.runner.Run("bad")
	if res.Exchange.Passed() {
		t.Fatal("exchange passed with a failing assertion")
	}
	c := res.Exchange.Checks[0]
	if c.OK || !strings.Contains(c.Found, "7") {
		t.Fatalf("check = %+v, want failed and found 7", c)
	}
}

func TestAdHocTakesTheSamePath(t *testing.T) {
	f := setup(t, map[string]string{}, ok)
	res := f.runner.Send(model.Item{Name: "ad hoc", Method: "GET", URL: "{{host}}/x", Auth: model.Auth{Type: "none"}})
	if res.Exchange.State != model.Completed || res.Exchange.ID == 0 || res.Exchange.Path != "send" {
		t.Fatalf("exchange = %+v", res.Exchange)
	}
}

func TestFlowSharesVariablesAndCookies(t *testing.T) {
	login := request("POST", "/login", "\nruntime:\n  scripts:\n    - type: after-response\n      code: |-\n        bru.setVar(\"token\", res.body.token);\n")
	me := "info:\n  name: me\n  type: http\n\nhttp:\n  method: GET\n  url: \"{{host}}/me\"\n  headers:\n    - name: authorization\n      value: \"Bearer {{token}}\"\n"
	f := setup(t, map[string]string{"login.yml": login, "me.yml": me}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			fmt.Fprint(w, `{"token":"tok_1"}`)
			return
		}
		cookie, _ := r.Cookie("sid")
		if r.Header.Get("Authorization") != "Bearer tok_1" || cookie == nil || cookie.Value != "abc" {
			w.WriteHeader(http.StatusUnauthorized)
		}
	})
	first := f.runner.Run("login")
	if got := first.Exchange.Set; len(got) != 1 || got[0] != "token" {
		t.Fatalf("variables set = %v, want [token]", got)
	}
	if res := f.runner.Run("me"); res.Exchange.Response.Status != 200 {
		t.Fatalf("second request got %d: the token or the cookie was not carried over", res.Exchange.Response.Status)
	}
}

func TestInheritedAuthAndHeaders(t *testing.T) {
	files := map[string]string{
		"api/folder.yml":   "info:\n  name: api\n  type: folder\n\nrequest:\n  headers:\n    - name: x-team\n      value: folder\n    - name: x-keep\n      value: kept\n  auth:\n    type: bearer\n    token: tok_folder\n",
		"api/inherit.yml":  "info:\n  name: r\n  type: http\n\nhttp:\n  method: GET\n  url: \"{{host}}/x\"\n  headers:\n    - name: x-team\n      value: request\n  auth: inherit\n",
		"api/explicit.yml": "info:\n  name: r\n  type: http\n\nhttp:\n  method: GET\n  url: \"{{host}}/x\"\n  auth: none\n",
	}
	var got http.Header
	f := setup(t, files, func(w http.ResponseWriter, r *http.Request) { got = r.Header.Clone() })
	f.runner.Run("api/inherit")
	if got.Get("Authorization") != "Bearer tok_folder" || got.Get("x-team") != "request" || got.Get("x-keep") != "kept" {
		t.Fatalf("inherit: headers = %v", got)
	}
	f.runner.Run("api/explicit")
	if got.Get("Authorization") != "" {
		t.Fatalf("auth none still sent %q", got.Get("Authorization"))
	}
}

func TestUnsupportedFeatureIsRefusedBeforeSending(t *testing.T) {
	files := map[string]string{
		"multipart.yml": "info:\n  name: r\n  type: http\n\nhttp:\n  method: POST\n  url: \"{{host}}/x\"\n  body:\n    type: multipart-form\n    data: []\n",
		"ntlm.yml":      "info:\n  name: r\n  type: http\n\nhttp:\n  method: GET\n  url: \"{{host}}/x\"\n  auth:\n    type: ntlm\n",
		"graphql.yml":   "info:\n  name: r\n  type: graphql\n\nhttp:\n  method: POST\n  url: \"{{host}}/x\"\n",
	}
	f := setup(t, files, ok)
	for path, word := range map[string]string{"multipart": "multipart-form", "ntlm": "ntlm", "graphql": "graphql"} {
		res := f.runner.Run(path)
		p := res.Exchange.Problem
		if p == nil || p.Class != model.Refused || !strings.Contains(p.Message, word) {
			t.Errorf("%s: problem = %+v, want refused naming %s", path, p, word)
		}
	}
	if f.hits.Load() != 0 {
		t.Fatalf("%d refused requests reached the server", f.hits.Load())
	}
}

func TestMissingRequestIsNotFoundAndNotRecorded(t *testing.T) {
	f := setup(t, map[string]string{}, ok)
	res := f.runner.Run("nope")
	if res.Exchange.Problem == nil || res.Exchange.Problem.Class != model.NotFound || res.Exchange.ID != 0 {
		t.Fatalf("exchange = %+v", res.Exchange)
	}
}
