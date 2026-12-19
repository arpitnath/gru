package runner

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const (
	login    = "\nruntime:\n  scripts:\n    - type: after-response\n      code: |-\n        bru.setVar(\"token\", res.body.token);\n"
	useToken = "  headers:\n    - name: authorization\n      value: \"Bearer {{token}}\"\n"
)

func TestNeedsComeFromReferencesAndSetsFromScripts(t *testing.T) {
	f := setup(t, map[string]string{
		"auth/login.yml":  request("POST", "/login", login),
		"orders/list.yml": request("GET", "/orders?limit={{limit}}", useToken),
	}, ok)
	entries, err := f.runner.Map()
	if err != nil || len(entries) != 2 {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
	if e := entries[0]; e.Path != "auth/login" || !slices.Equal(e.Needs, []string{"host"}) || !slices.Equal(e.Sets, []string{"token"}) {
		t.Fatalf("login entry = %+v", e)
	}
	if e := entries[1]; !slices.Equal(e.Needs, []string{"host", "limit", "token"}) || len(e.Sets) != 0 {
		t.Fatalf("list entry = %+v", e)
	}
	if f.hits.Load() != 0 || f.runner.boxStarts != 0 {
		t.Fatalf("building the map sent %d requests and started the Box %d times", f.hits.Load(), f.runner.boxStarts)
	}
}

func TestSetsSeenInAnExchangeAreKnown(t *testing.T) {
	indirect := "\nruntime:\n  scripts:\n    - type: after-response\n      code: |-\n        const name = \"session_\" + \"id\";\n        bru.setVar(name, \"s1\");\n"
	f := setup(t, map[string]string{"start.yml": request("GET", "/x", indirect)}, ok)
	if entries, _ := f.runner.Map(); len(entries[0].Sets) != 0 {
		t.Fatalf("before any run, sets = %v", entries[0].Sets)
	}
	f.runner.Run("start")
	if entries, _ := f.runner.Map(); !slices.Equal(entries[0].Sets, []string{"session_id"}) {
		t.Fatalf("after a run, sets = %v", entries[0].Sets)
	}
}

func TestExplainNamesTheRequestThatSetsANeed(t *testing.T) {
	f := setup(t, map[string]string{
		"auth/login.yml":  request("POST", "/login", login),
		"orders/list.yml": request("GET", "/orders?limit={{limit}}", useToken),
	}, ok)
	if got := f.runner.SetBy("token"); !slices.Equal(got, []string{"auth/login"}) {
		t.Fatalf("token is set by %v", got)
	}
	if got := f.runner.SetBy("limit"); len(got) != 0 {
		t.Fatalf("limit is set by %v, want nothing", got)
	}
}

func TestFailuresGroupByCause(t *testing.T) {
	files := map[string]string{}
	for i := range 6 {
		files[fmt.Sprintf("a/broken%d.yml", i)] = request("GET", fmt.Sprintf("/broken/%d", i), passing)
	}
	for i := range 3 {
		files[fmt.Sprintf("b/wrong%d.yml", i)] = request("GET", "/fine", failing)
	}
	files["c/good.yml"] = request("GET", "/fine", passing)
	f := setup(t, files, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/broken") {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprintf(w, `{"error":"boom %s"}`, r.URL.Path)
			return
		}
		ok(w, r)
	})
	var results []Result
	paths, _ := f.runner.ws.Requests("")
	for _, p := range paths {
		results = append(results, f.runner.Run(p))
	}
	tri := f.runner.Triage(results)
	if len(tri.Causes) != 2 {
		t.Fatalf("want 2 causes, got %+v", tri.Causes)
	}
	if c := tri.Causes[0]; c.What != "HTTP 500" || len(c.Paths) != 6 || c.First != results[0].Exchange.ID {
		t.Fatalf("first cause = %+v", c)
	}
	if c := tri.Causes[1]; len(c.Paths) != 3 || !strings.Contains(c.What, "res.body.n eq") {
		t.Fatalf("second cause = %+v", c)
	}
}

func TestFailureThatOnlyLackedAVariableIsDownstream(t *testing.T) {
	f := setup(t, map[string]string{
		"1-login.yml":  request("POST", "/login", login+"  assertions:\n    - expression: res.status\n      operator: eq\n      value: \"200\"\n"),
		"2-orders.yml": request("GET", "/orders", useToken+passing),
	}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" || r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		ok(w, r)
	})
	results := []Result{f.runner.Run("1-login"), f.runner.Run("2-orders")}
	tri := f.runner.Triage(results)
	if len(tri.Causes) != 1 || !slices.Equal(tri.Causes[0].Paths, []string{"1-login"}) {
		t.Fatalf("causes = %+v", tri.Causes)
	}
	if len(tri.Downstream) != 1 || tri.Downstream[0].Path != "2-orders" || tri.Downstream[0].Needed != "token" || tri.Downstream[0].From != "1-login" {
		t.Fatalf("downstream = %+v", tri.Downstream)
	}
}

func TestFailureIsNewWhenTheLastRunPassed(t *testing.T) {
	healthy := true
	f := setup(t, map[string]string{"a.yml": request("GET", "/x", passing), "b.yml": request("GET", "/y", passing)}, func(w http.ResponseWriter, r *http.Request) {
		if !healthy || r.URL.Path == "/y" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		ok(w, r)
	})
	f.runner.Run("a")
	f.runner.Run("b")
	healthy = false
	second := f.again(t, Options{})
	tri := second.Triage([]Result{second.Run("a"), second.Run("b")})
	if !slices.Equal(tri.New, []string{"a"}) {
		t.Fatalf("new = %v, want only a (b was failing before too)", tri.New)
	}
}
