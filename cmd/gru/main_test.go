package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type cli struct {
	t    *testing.T
	root string
}

func (c cli) run(args ...string) (string, int) {
	c.t.Helper()
	return c.runWith("", args...)
}

func (c cli) runWith(stdin string, args ...string) (string, int) {
	c.t.Helper()
	var out, errOut bytes.Buffer
	code := run(append(args, "-C", c.root), strings.NewReader(stdin), &out, &errOut)
	return out.String(), code
}

func newCollection(t *testing.T, handler http.HandlerFunc) (cli, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	root := t.TempDir()
	files := map[string]string{
		"opencollection.yml":     "opencollection: \"1.0.0\"\ninfo:\n  name: test\n",
		"environments/local.yml": "name: local\nvariables:\n  - name: host\n    value: " + server.URL + "\n",
		"users/list.yml":         "info:\n  name: list\n  type: http\n\nhttp:\n  method: GET\n  url: \"{{host}}/users\"\n\nruntime:\n  assertions:\n    - expression: res.body.total\n      operator: eq\n      value: \"2\"\n",
		"users/get.yml":          "info:\n  name: get\n  type: http\n\nhttp:\n  method: GET\n  url: \"{{host}}/users/1\"\n  headers:\n    - name: authorization\n      value: \"Bearer tok_secret\"\n",
	}
	for name, content := range files {
		path := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte(content), 0o644)
	}
	return cli{t, root}, server
}

func users(total int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-Id", "req_42")
		fmt.Fprintf(w, `{"total":%d,"items":[{"id":1,"email":"a@x.io"},{"id":2,"email":"b@x.io"}]}`, total)
	}
}

func TestRecallNeedsNoNetwork(t *testing.T) {
	c, server := newCollection(t, users(2))
	if out, code := c.run("run", "users/list", "-e", "local"); code != 0 {
		t.Fatalf("run failed with %d: %s", code, out)
	}
	server.Close()

	checks := []struct {
		args []string
		want string
	}{
		{[]string{"log"}, "users/list"},
		{[]string{"head", "r1"}, "x-request-id: req_42"},
		{[]string{"body", "r1", "-p", "items[1].email"}, "b@x.io"},
		{[]string{"body"}, `"total":2`},
		{[]string{"find", "users"}, "users/get"},
		{[]string{"explain", "users/get", "-e", "local"}, "/users/1"},
	}
	for _, check := range checks {
		out, code := c.run(check.args...)
		if code != 0 || !strings.Contains(out, check.want) {
			t.Errorf("gru %v: exit %d, output %q, want it to contain %q", check.args, code, out, check.want)
		}
	}
}

func TestExplainSendsNothingAndHidesCredentials(t *testing.T) {
	hits := 0
	c, _ := newCollection(t, func(w http.ResponseWriter, r *http.Request) { hits++ })
	out, code := c.run("explain", "users/get", "-e", "local")
	if code != 0 || hits != 0 {
		t.Fatalf("exit %d, %d requests sent", code, hits)
	}
	if strings.Contains(out, "tok_secret") || !strings.Contains(out, "***") {
		t.Fatalf("credentials shown: %q", out)
	}
}

func TestDiffAgainstLastPassing(t *testing.T) {
	total := 2
	c, _ := newCollection(t, func(w http.ResponseWriter, r *http.Request) { users(total)(w, r) })
	c.run("run", "users/list", "-e", "local")
	total = 3
	if _, code := c.run("run", "users/list", "-e", "local"); code != 1 {
		t.Fatalf("a failing assertion gave exit %d, want 1", code)
	}
	out, code := c.run("diff", "r2")
	if code != 0 || !strings.Contains(out, "~ total: 2 → 3") || !strings.Contains(out, "r1 → r2") {
		t.Fatalf("exit %d, diff = %q", code, out)
	}
}

func TestExitCodes(t *testing.T) {
	c, _ := newCollection(t, users(2))
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"ok", []string{"run", "users/list", "-e", "local"}, 0},
		{"usage: unknown command", []string{"frobnicate"}, 2},
		{"usage: unknown flag", []string{"run", "users/list", "--nope"}, 2},
		{"not found: request", []string{"run", "users/nope", "-e", "local"}, 3},
		{"not found: environment", []string{"run", "users/list", "-e", "stagin"}, 3},
		{"not found: exchange", []string{"head", "r999"}, 3},
		{"network", []string{"send", "GET", "http://127.0.0.1:1/x"}, 4},
	}
	for _, tc := range cases {
		if out, code := c.run(tc.args...); code != tc.want {
			t.Errorf("%s: exit %d, want %d (%s)", tc.name, code, tc.want, out)
		}
	}
}

func TestLargeBodyPrintsAsShapeWithinBudget(t *testing.T) {
	c, _ := newCollection(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"total":2,"items":[`+strings.Repeat(`{"id":1,"email":"a@x.io","roles":["a","b"]},`, 400)+`{"id":2}]}`)
	})
	out, _ := c.run("run", "users/list", "-e", "local")
	if len(out) > 2500 || !strings.Contains(out, "items:[401×{id,email,roles:[…]}]") || !strings.Contains(out, "gru body r1") {
		t.Fatalf("%d bytes of output: %q", len(out), out)
	}
}

func TestEvalPrintsOnlyTheReturnedValue(t *testing.T) {
	c, _ := newCollection(t, users(2))
	out, code := c.runWith(`
		const list = await run('users/list');
		const one = await run('users/get');
		return {emails: list.body.items.map(i => i.email), total: one.body.total};
	`, "eval", "-", "-e", "local")
	want := `{"emails":["a@x.io","b@x.io"],"total":2}` + "\ncalls: 2 (r1 to r2)\n"
	if code != 0 || out != want {
		t.Fatalf("exit %d, output %q, want %q", code, out, want)
	}
}

func TestEvalFailedExpectationIsExitOne(t *testing.T) {
	c, _ := newCollection(t, users(2))
	out, code := c.runWith(`const r = await run('users/get'); expect(r.body.total).to.equal(9);`, "eval", "-", "-e", "local")
	if code != 1 || !strings.Contains(out, "program failed: expected 2 to equal 9") || !strings.Contains(out, "calls: 1 (r1)") {
		t.Fatalf("exit %d, output %q", code, out)
	}
}

func TestEvalTimeLimitIsExitFive(t *testing.T) {
	c, _ := newCollection(t, users(2))
	out, code := c.runWith(`while (true) { await sleep(10); }`, "eval", "-", "-e", "local", "--limit", "200ms")
	if code != 5 || !strings.Contains(out, "time limit of 200ms") {
		t.Fatalf("exit %d, output %q", code, out)
	}
}
