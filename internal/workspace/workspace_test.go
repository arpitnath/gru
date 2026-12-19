package workspace

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arpitnath/gru/internal/model"
)

func collection(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	files["opencollection.yml"] = "opencollection: \"1.0.0\"\ninfo:\n  name: test\n"
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const plainRequest = "info:\n  name: r\n  type: http\n\nhttp:\n  method: GET\n  url: \"{{host}}/x\"\n"

func problemClass(t *testing.T, err error) model.Class {
	t.Helper()
	var p *model.Problem
	if !errors.As(err, &p) {
		t.Fatalf("want a problem, got %v", err)
	}
	return p.Class
}

func TestLocateFromNestedFolder(t *testing.T) {
	root := collection(t, map[string]string{"a/b/c/r.yml": plainRequest})
	w, err := Open(filepath.Join(root, "a", "b", "c"))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(root)
	got, _ := filepath.EvalSymlinks(w.Root)
	if got != want {
		t.Fatalf("root = %s, want %s", got, want)
	}
}

func TestNoCollectionIsNotFound(t *testing.T) {
	_, err := Open(t.TempDir())
	if problemClass(t, err) != model.NotFound {
		t.Fatalf("class = %v, want not found", err)
	}
}

func TestOneRequestReadsOnlyItsAncestors(t *testing.T) {
	files := map[string]string{"a/folder.yml": "info:\n  name: a\n  type: folder\n", "a/b/folder.yml": "info:\n  name: b\n  type: folder\n", "a/b/target.yml": plainRequest}
	for i := range 500 {
		files[filepath.Join("other", "r"+string(rune('a'+i%26))+strings.Repeat("x", i/26)+".yml")] = plainRequest
	}
	w, err := Open(collection(t, files))
	if err != nil {
		t.Fatal(err)
	}
	var opened []string
	w.readFile = func(path string) ([]byte, error) {
		opened = append(opened, filepath.Base(path))
		return os.ReadFile(path)
	}
	_, folders, err := w.Request("a/b/target")
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) != 2 {
		t.Fatalf("got %d folders, want 2", len(folders))
	}
	if len(opened) != 3 {
		t.Fatalf("opened %d files %v, want 3: the request and its two folder files", len(opened), opened)
	}
}

func TestRequestPathForms(t *testing.T) {
	w, _ := Open(collection(t, map[string]string{"users/login.yml": plainRequest}))
	for _, path := range []string{"users/login", "users/login.yml", `users\login`, "/users/login/"} {
		item, _, err := w.Request(path)
		if err != nil {
			t.Errorf("%q: %v", path, err)
			continue
		}
		if item.Path != "users/login" || item.Method != "GET" {
			t.Errorf("%q: path %q method %q", path, item.Path, item.Method)
		}
	}
}

func TestTypedVariableValues(t *testing.T) {
	env := `name: local
variables:
  - name: plain
    value: hello
  - name: inferred
    value: 300
  - name: typed_num
    value:
      type: number
      data: "42"
  - name: typed_bool
    value:
      type: boolean
      data: "true"
  - name: typed_obj
    value:
      type: object
      data: '{"k":"v"}'
  - name: hidden
    secret: true
  - name: off
    value: x
    disabled: true
`
	w, _ := Open(collection(t, map[string]string{"environments/local.yml": env}))
	item, err := w.Environment("local")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]model.Variable{}
	for _, v := range item.Variables {
		got[v.Name] = v
	}
	if got["plain"].Value != "hello" {
		t.Errorf("plain = %#v", got["plain"].Value)
	}
	for _, name := range []string{"inferred", "typed_num"} {
		if _, isText := got[name].Value.(string); isText {
			t.Errorf("%s stayed text: %#v", name, got[name].Value)
		}
	}
	if got["typed_bool"].Value != true {
		t.Errorf("typed_bool = %#v", got["typed_bool"].Value)
	}
	if obj, ok := got["typed_obj"].Value.(json.RawMessage); !ok || string(obj) != `{"k":"v"}` {
		t.Errorf("typed_obj = %#v", got["typed_obj"].Value)
	}
	if !got["hidden"].Secret || !got["off"].Disabled {
		t.Errorf("flags lost: hidden=%+v off=%+v", got["hidden"], got["off"])
	}
}

func TestMissingRequestSuggestsCloseMatches(t *testing.T) {
	w, _ := Open(collection(t, map[string]string{"users/login.yml": plainRequest, "users/logout.yml": plainRequest}))
	_, _, err := w.Request("login")
	if problemClass(t, err) != model.NotFound || !strings.Contains(err.Error(), "users/login") {
		t.Fatalf("got %v, want not found naming users/login", err)
	}
}

func TestMissingEnvironmentListsNames(t *testing.T) {
	w, _ := Open(collection(t, map[string]string{"environments/local.yml": "name: local\n", "environments/prod.yml": "name: prod\n"}))
	_, err := w.Environment("stagin")
	if problemClass(t, err) != model.NotFound || !strings.Contains(err.Error(), "local") || !strings.Contains(err.Error(), "prod") {
		t.Fatalf("got %v, want not found listing local and prod", err)
	}
}

func TestBadYAMLNamesFile(t *testing.T) {
	w, _ := Open(collection(t, map[string]string{"bad.yml": "info: [unclosed\n"}))
	_, _, err := w.Request("bad")
	if problemClass(t, err) != model.Refused || !strings.Contains(err.Error(), "bad.yml") {
		t.Fatalf("got %v, want refused naming bad.yml", err)
	}
}

func TestRequestsUnderAFolderInOrder(t *testing.T) {
	seq := func(n string) string {
		return "info:\n  name: r\n  type: http\n  seq: " + n + "\n\nhttp:\n  method: GET\n  url: \"x\"\n"
	}
	w, _ := Open(collection(t, map[string]string{"f/third.yml": seq("3"), "f/first.yml": seq("1"), "f/second.yml": seq("2"), "f/folder.yml": "info:\n  name: f\n  type: folder\n", "environments/local.yml": "name: local\n"}))
	got, err := w.Requests("f")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "f/first,f/second,f/third" {
		t.Fatalf("order = %v", got)
	}
}
