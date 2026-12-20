package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func addRequest(t *testing.T, c cli, path, content string) {
	t.Helper()
	file := filepath.Join(c.root, path+".yml")
	os.MkdirAll(filepath.Dir(file), 0o755)
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func getRequest(path string) string {
	return "info:\n  name: r\n  type: http\n\nhttp:\n  method: GET\n  url: \"{{host}}" + path + "\"\n"
}

func TestBudgetHoldsForAnyBodySize(t *testing.T) {
	var body string
	c, _ := newCollection(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
	addRequest(t, c, "any", getRequest("/any"))
	row := `{"id":1,"email":"someone@example.test","roles":["a","b"]},`
	bodies := map[string]string{
		"one byte":       "x",
		"small json":     `{"ok":true}`,
		"large json":     `{"items":[` + strings.Repeat(row, 2000) + `{"id":2}]}`,
		"five megabytes": `{"items":[` + strings.Repeat(row, 90000) + `{"id":2}]}`,
		"large text":     strings.Repeat("plain text line\n", 5000),
		"wide json":      `{` + strings.Repeat(`"key_with_a_long_name":"value",`, 3000) + `"last":1}`,
	}
	for name, b := range bodies {
		body = b
		out, _ := c.run("run", "any", "-e", "local")
		if len(out) > invocationBudget {
			t.Errorf("%s: printed %d bytes, over the budget of %d", name, len(out), invocationBudget)
		}
		if len(b) > 2000 && !strings.Contains(out, "gru body r") {
			t.Errorf("%s: output was cut without saying how to get the rest: %q", name, out[:min(len(out), 300)])
		}
	}
}

func TestBinaryBodyIsNotPrinted(t *testing.T) {
	c, _ := newCollection(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write([]byte{0x89, 'P', 'N', 'G', 0, 1, 2, 3, 0xff, 0xfe})
	})
	addRequest(t, c, "image", getRequest("/image"))
	out, _ := c.run("run", "image", "-e", "local")
	if strings.ContainsRune(out, 0) || !strings.Contains(out, "not text") {
		t.Fatalf("binary body handling: %q", out)
	}
}

func TestVerdictIsFirstLineOfAFlow(t *testing.T) {
	c, _ := newCollection(t, users(3))
	out, code := c.run("run", "users/get", "users/list", "-e", "local")
	first, _, _ := strings.Cut(out, "\n")
	if code != 1 || first != "2 run, 1 ok, 1 failed" {
		t.Fatalf("exit %d, first line %q", code, first)
	}
}

func TestSameBodyIsNotReprinted(t *testing.T) {
	c, _ := newCollection(t, users(2))
	first, _ := c.run("run", "users/list", "-e", "local")
	second, _ := c.run("run", "users/list", "-e", "local")
	if !strings.Contains(first, `"total":2`) {
		t.Fatalf("first run did not print the body: %q", first)
	}
	if strings.Contains(second, `"total":2`) || !strings.Contains(second, "same as r1") {
		t.Fatalf("second run reprinted the body: %q", second)
	}
}

func TestInlineCheck(t *testing.T) {
	c, _ := newCollection(t, users(2))
	if out, code := c.run("run", "users/get", "-e", "local", "-x", "res.status eq 200", "-x", "res.body.total eq 2"); code != 0 || !strings.Contains(out, "checks 2/2") {
		t.Fatalf("passing checks: exit %d, %q", code, out)
	}
	out, code := c.run("run", "users/get", "-e", "local", "-x", "res.body.total eq 5")
	if code != 1 || !strings.Contains(out, "FAIL") || !strings.Contains(out, "expected 2 to equal 5") {
		t.Fatalf("failing check: exit %d, %q", code, out)
	}
	if _, code := c.run("run", "users/get", "-e", "local", "-x", "nonsense"); code != 2 {
		t.Fatalf("a malformed check gave exit %d, want 2", code)
	}
}

func TestInvocationBudgetHoldsForManyFailures(t *testing.T) {
	c, _ := newCollection(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"error":"column \"discount_id\" does not exist","trace":"`+strings.Repeat("at frame ", 40)+`"}`)
	})
	letters := "abcdefghijklmnopqrstuvwxyz"
	for i := range 80 {
		field := string(letters[i/26]) + string(letters[i%26])
		addRequest(t, c, fmt.Sprintf("suite/r%02d", i), getRequest("/x")+"\nruntime:\n  assertions:\n    - expression: res.body."+field+"\n      operator: eq\n      value: \"yes\"\n")
	}
	out, code := c.run("run", "suite", "-e", "local")
	if code != 1 || len(out) > invocationBudget {
		t.Fatalf("exit %d, %d bytes printed, budget %d", code, len(out), invocationBudget)
	}
	if !strings.HasPrefix(out, "80 run, 0 ok, 80 failed") || !strings.Contains(out, "not shown") || !strings.Contains(out, "gru log") {
		t.Fatalf("verdict or the note about what was left out is missing: first 200 bytes %q … last 200 bytes %q", out[:200], out[len(out)-200:])
	}
}

func TestManyFailuresWithOneCausePrintAsOne(t *testing.T) {
	c, _ := newCollection(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"error":"column \"discount_id\" does not exist"}`)
	})
	for i := range 40 {
		addRequest(t, c, fmt.Sprintf("suite/r%02d", i), getRequest(fmt.Sprintf("/x/%d", i))+"\nruntime:\n  assertions:\n    - expression: res.status\n      operator: eq\n      value: \"200\"\n")
	}
	out, code := c.run("run", "suite", "-e", "local")
	if code != 1 || len(out) > 1200 {
		t.Fatalf("exit %d, %d bytes printed for one cause:\n%s", code, len(out), out)
	}
	if !strings.HasPrefix(out, "40 run, 0 ok, 40 failed, 1 cause\n") || !strings.Contains(out, "40 × HTTP 500") || strings.Count(out, "discount_id") != 1 {
		t.Fatalf("want one cause shown once:\n%s", out)
	}
}

func TestRunFailedRerunsOnlyWhatFailed(t *testing.T) {
	broken := true
	var seen []string
	c, _ := newCollection(t, func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Path)
		if broken && r.URL.Path == "/users" {
			users(3)(w, r)
			return
		}
		users(2)(w, r)
	})
	if out, code := c.run("run", "users", "-e", "local"); code != 1 {
		t.Fatalf("first run: exit %d\n%s", code, out)
	}
	broken, seen = false, nil
	out, code := c.run("run", "--failed")
	if code != 0 || len(seen) != 1 || seen[0] != "/users" {
		t.Fatalf("exit %d, requests made %v\n%s", code, seen, out)
	}
	if out, code := c.run("run", "--failed"); code != 0 || !strings.Contains(out, "nothing failed") {
		t.Fatalf("with nothing left to rerun: exit %d, %q", code, out)
	}
}

func TestFindShowsNeedsAndSetsAndExplainSaysWhoSetsANeed(t *testing.T) {
	c, _ := newCollection(t, users(2))
	addRequest(t, c, "auth/login", "info:\n  name: login\n  type: http\n\nhttp:\n  method: POST\n  url: \"{{host}}/login\"\n\nruntime:\n  scripts:\n    - type: after-response\n      code: |-\n        bru.setVar(\"token\", res.body.token);\n")
	addRequest(t, c, "orders/list", "info:\n  name: orders\n  type: http\n\nhttp:\n  method: GET\n  url: \"{{host}}/orders\"\n  headers:\n    - name: authorization\n      value: \"Bearer {{token}}\"\n")
	out, _ := c.run("find", "login")
	if !strings.Contains(out, "auth/login  POST") || !strings.Contains(out, "sets: token") {
		t.Fatalf("find = %q", out)
	}
	out, _ = c.run("find", "orders")
	if !strings.Contains(out, "needs: host, token") {
		t.Fatalf("find = %q", out)
	}
	out, _ = c.run("explain", "orders/list", "-e", "local")
	if !strings.Contains(out, "token is set by: auth/login") {
		t.Fatalf("explain = %q", out)
	}
}

func TestMachineReadableOutput(t *testing.T) {
	c, _ := newCollection(t, users(3))
	out, code := c.run("run", "users/get", "users/list", "-e", "local", "-o", "json")
	var got struct {
		OK        bool `json:"ok"`
		Exit      int  `json:"exit"`
		Exchanges []struct {
			ID     string `json:"id"`
			Path   string `json:"path"`
			State  string `json:"state"`
			Status int    `json:"status"`
			Passed bool   `json:"passed"`
			Checks []struct {
				Name  string `json:"name"`
				OK    bool   `json:"ok"`
				Found string `json:"found"`
			} `json:"checks"`
		} `json:"exchanges"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if code != 1 || got.OK || got.Exit != 1 || len(got.Exchanges) != 2 {
		t.Fatalf("exit %d, parsed %+v", code, got)
	}
	list := got.Exchanges[1]
	if list.ID != "r2" || list.Path != "users/list" || list.State != "completed" || list.Status != 200 || list.Passed || len(list.Checks) != 1 || list.Checks[0].OK {
		t.Fatalf("second exchange = %+v", list)
	}
}

var changing = regexp.MustCompile(`\b\d+ms\b|\br\d+\b|/\d{6}\.body`)

func TestOutputIsStable(t *testing.T) {
	c, _ := newCollection(t, users(2))
	a, _ := c.run("run", "users/get", "-e", "local")
	c2, _ := newCollection(t, users(2))
	b, _ := c2.run("run", "users/get", "-e", "local")
	if changing.ReplaceAllString(a, "") != changing.ReplaceAllString(b, "") {
		t.Fatalf("the same call printed differently:\n%s\n---\n%s", a, b)
	}
}

func TestLongPassingRunPrintsOnlyTheVerdict(t *testing.T) {
	c, _ := newCollection(t, users(2))
	for i := range 30 {
		addRequest(t, c, fmt.Sprintf("suite/r%02d", i), getRequest("/users"))
	}
	if out, code := c.run("run", "suite", "-e", "local"); code != 0 || out != "30 run, 30 ok, 0 failed\n" {
		t.Fatalf("exit %d, printed %q", code, out)
	}
}

func TestIdeasCanBeSwitchedOffForMeasuring(t *testing.T) {
	c, _ := newCollection(t, users(2))
	run := func(without string, args ...string) (string, int) {
		var out, errOut bytes.Buffer
		code := app{policy: c.policy, without: strings.Split(without, ",")}.run(append(args, "-C", c.root), strings.NewReader("return 1"), &out, &errOut)
		return out.String(), code
	}
	if out, code := run("programs", "eval", "-"); code != 2 || !strings.Contains(out, "unknown command") {
		t.Fatalf("eval without programs: exit %d, %q", code, out)
	}
	if out, _ := run("programs", "--help"); strings.Contains(out, "eval") || strings.Contains(out, "program") {
		t.Fatalf("help without programs still mentions them:\n%s", out)
	}
	if out, _ := run("", "--help"); !strings.Contains(out, "gru eval") {
		t.Fatal("the normal help lost its programs")
	}
	if out, _ := run("programs", "help", "all"); strings.Contains(out, "eval") || strings.Contains(out, "program") {
		t.Fatalf("the full help without programs still mentions them:\n%s", out)
	}
	if out, code := run("programs", "help", "eval"); code != 2 {
		t.Fatalf("help on programs while they are off: exit %d, %q", code, out)
	}
	big := `{"items":[` + strings.Repeat(`{"id":1,"email":"someone@example.test"},`, 600) + `{"id":2}]}`
	c2, _ := newCollection(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, big) })
	var out, errOut bytes.Buffer
	app{policy: c2.policy, without: []string{"budget"}}.run([]string{"run", "users/get", "-e", "local", "-C", c2.root}, strings.NewReader(""), &out, &errOut)
	if !strings.Contains(out.String(), big) {
		t.Fatalf("without the budget the whole body should print; got %d bytes", out.Len())
	}
}

func TestExplainLeavesDynamicVariablesForTheRealSend(t *testing.T) {
	c, _ := newCollection(t, users(2))
	addRequest(t, c, "fresh", "info:\n  name: r\n  type: http\n\nhttp:\n  method: GET\n  url: \"{{host}}/users?ref={{$guid}}\"\n")
	out, code := c.run("explain", "fresh", "-e", "local")
	if code != 0 || !strings.Contains(out, "/users?ref={{$guid}}") || !strings.Contains(out, "filled when the request is sent: $guid") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if out, code := c.run("run", "fresh", "-e", "local"); code != 0 || strings.Contains(out, "$guid") {
		t.Fatalf("a real send should fill it: exit %d\n%s", code, out)
	}
}

func TestHelpShowsAProgramAsAFileFirst(t *testing.T) {
	c, _ := newCollection(t, users(2))
	out, _ := c.run("help", "eval")
	file, stdin := strings.Index(out, "gru eval count.js"), strings.Index(out, "gru eval -")
	if file < 0 || (stdin >= 0 && stdin < file) {
		t.Fatalf("the help should show a program run from a file before any other way:\n%s", out)
	}
}

func TestDefaultHelpIsShortAndPointsToTheRest(t *testing.T) {
	c, _ := newCollection(t, users(2))
	out, code := c.run("--help")
	if code != 0 || len(out) > 1700 {
		t.Fatalf("exit %d, the default help is %d bytes; it is read on every turn and should stay under 1700", code, len(out))
	}
	for _, want := range []string{"gru find", "gru explain", "gru run", "gru send", "gru body", "gru eval", "-p <path>", "-x '<check>'", "--until", "--follow", "-e <env>", "-v k=v", "gru help run"} {
		if !strings.Contains(out, want) {
			t.Errorf("the default help does not mention %q", want)
		}
	}
	if again, _ := c.run("help"); again != out {
		t.Error("gru help and gru --help differ")
	}
}

func TestEveryFlagIsExplainedSomewhere(t *testing.T) {
	c, _ := newCollection(t, users(2))
	all, _ := c.run("help", "all")
	flags, _ := c.run("help", "flags")
	for _, flag := range []string{"-e <env>", "-v k=v", "-s <name>", "--fresh", "--failed", "--parallel", "-p <path>", "-x '<check>'", "-H 'k: v'", "-d <text>", "--max", "-o json", "--limit", "--until", "--follow", "--count", "--where", "--insecure", "--expand-runtime", "-C <dir>"} {
		if !strings.Contains(all, flag) || !strings.Contains(flags, flag) {
			t.Errorf("%q is missing from gru help all or gru help flags", flag)
		}
	}
}

func TestHelpByTopicAndByCommand(t *testing.T) {
	c, _ := newCollection(t, users(2))
	for topic, want := range map[string]string{"run": "gru send <METHOD> <url>", "look": "gru diff <id> [id]", "eval": "In a program:", "policy": "policy.yml", "flags": "--parallel"} {
		if out, code := c.run("help", topic); code != 0 || !strings.Contains(out, want) {
			t.Errorf("gru help %s: exit %d, missing %q in:\n%s", topic, code, want, out)
		}
	}
	byCommand, _ := c.run("body", "--help")
	byTopic, _ := c.run("help", "look")
	if byCommand != byTopic {
		t.Errorf("gru body --help should be the help on looking:\n%s", byCommand)
	}
	if out, code := c.run("help", "nothing"); code != 2 || !strings.Contains(out, "Topics:") {
		t.Errorf("an unknown topic: exit %d, %q", code, out)
	}
}
