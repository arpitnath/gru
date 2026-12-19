package resolver

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/arpitnath/gru/internal/model"
)

func scopes() model.Scopes {
	return model.Scopes{
		Collection:  map[string]any{"name": "collection", "version": "v1"},
		Environment: map[string]any{"name": "environment", "host": "https://api.example.com", "base": "{{host}}/{{version}}", "key": "{{process.env.GRU_TEST_KEY}}", "api_key": "s3cr3t"},
		Folder:      map[string]any{"name": "folder"},
		Request:     map[string]any{"name": "request"},
		Runtime:     map[string]any{},
		Secret:      map[string]bool{"api_key": true},
	}
}

func one(t *testing.T, s model.Scopes, text string) (string, string, Report) {
	t.Helper()
	plan := model.Plan{URL: text, Scopes: s}
	masked, report, problem := Fill(&plan, Options{Secret: func(name string) (string, bool) { return os.LookupEnv(strings.ToUpper(name)) }})
	if problem != nil {
		t.Fatalf("%q: %v", text, problem)
	}
	return plan.URL, masked.URL, report
}

func TestScopeOrder(t *testing.T) {
	s := scopes()
	for _, want := range []string{"request", "folder", "environment", "collection"} {
		if got, _, _ := one(t, s, "{{name}}"); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		switch want {
		case "request":
			delete(s.Request, "name")
		case "folder":
			delete(s.Folder, "name")
		case "environment":
			delete(s.Environment, "name")
		}
	}
	s.Runtime["name"] = "runtime"
	if got, _, _ := one(t, s, "{{name}}"); got != "runtime" {
		t.Fatalf("runtime did not win: %q", got)
	}
}

func TestFileValueIsExpanded(t *testing.T) {
	t.Setenv("GRU_TEST_KEY", "k-123")
	if got, _, _ := one(t, scopes(), "{{base}}/users"); got != "https://api.example.com/v1/users" {
		t.Fatalf("got %q", got)
	}
	if got, _, _ := one(t, scopes(), "{{key}}"); got != "k-123" {
		t.Fatalf("process env inside a file value: got %q", got)
	}
}

func TestRuntimeValueIsNotExpandedAndIsReported(t *testing.T) {
	s := scopes()
	s.Runtime["from_response"] = "hello {{api_key}}"
	got, _, report := one(t, s, "{{from_response}}")
	if got != "hello {{api_key}}" {
		t.Fatalf("a runtime value was expanded: %q", got)
	}
	if len(report.LeftAlone) != 1 || report.LeftAlone[0] != "from_response" {
		t.Fatalf("left alone = %v, want [from_response]", report.LeftAlone)
	}
}

func TestExpandRuntimeRestoresBrunosBehaviour(t *testing.T) {
	s := scopes()
	s.Runtime["endpoint"] = "{{host}}/users"
	plan := model.Plan{URL: "{{endpoint}}", Scopes: s}
	if _, _, problem := Fill(&plan, Options{ExpandRuntime: true}); problem != nil || plan.URL != "https://api.example.com/users" {
		t.Fatalf("got %q, %v", plan.URL, problem)
	}
}

func TestCycleIsRefusedAndNamed(t *testing.T) {
	s := scopes()
	s.Environment["a"], s.Environment["b"] = "{{b}}", "{{a}}"
	plan := model.Plan{URL: "x {{a}}", Scopes: s}
	_, _, problem := Fill(&plan, Options{})
	if problem == nil || problem.Class != model.Refused || !strings.Contains(problem.Message, "a → b → a") {
		t.Fatalf("problem = %v, want refused naming a → b → a", problem)
	}
}

func TestUnresolvedIsListedAndLeftAsWritten(t *testing.T) {
	got, _, report := one(t, scopes(), "{{missing}}/x?p={{page}}&q={{missing}}")
	if got != "{{missing}}/x?p={{page}}&q={{missing}}" {
		t.Fatalf("got %q", got)
	}
	if strings.Join(report.Unresolved, ",") != "missing,page" {
		t.Fatalf("unresolved = %v", report.Unresolved)
	}
}

func TestPathsIntoObjectsAndLists(t *testing.T) {
	s := scopes()
	s.Request["user"], _ = model.Value([]byte(`{"name": "arpit", "tags": ["x", "y"]}`))
	s.Request["list"], _ = model.Value([]byte(`[1, "two", {"k": "v"}]`))
	s.Request["dotted.key"] = "exact"
	for text, want := range map[string]string{
		"{{user.name}}": "arpit", "{{user.tags[1]}}": "y", "{{list[1]}}": "two", "{{list[2].k}}": "v",
		"{{dotted.key}}": "exact", "{{user}}": `{"name":"arpit","tags":["x","y"]}`, "{{list[0]}}": "1",
		"{{user.missing}}": "{{user.missing}}", "{{list[9]}}": "{{list[9]}}", "{{list.length}}": "3", "{{user.name.length}}": "5",
	} {
		if got, _, _ := one(t, s, text); got != want {
			t.Errorf("%s = %q, want %q", text, got, want)
		}
	}
}

func TestSecretIsRealOnTheWireAndMaskedEverywhereElse(t *testing.T) {
	t.Setenv("GRU_TEST_KEY", "k-123")
	real, masked, _ := one(t, scopes(), "{{host}}/x?key={{api_key}}&k2={{key}}")
	if real != "https://api.example.com/x?key=s3cr3t&k2=k-123" {
		t.Fatalf("real = %q", real)
	}
	if masked != "https://api.example.com/x?key=***&k2=***" {
		t.Fatalf("masked = %q", masked)
	}
}

func TestSecretWithNoValueInTheFileIsAskedFor(t *testing.T) {
	t.Setenv("PAYMENT_TOKEN", "from-env")
	s := scopes()
	s.Environment["payment_token"] = ""
	s.Secret["payment_token"] = true
	real, masked, _ := one(t, s, "{{payment_token}}")
	if real != "from-env" || masked != "***" {
		t.Fatalf("real %q masked %q", real, masked)
	}
}

func TestDynamicVariable(t *testing.T) {
	plan := model.Plan{URL: "{{$randomInt}}", Scopes: scopes()}
	if _, _, problem := Fill(&plan, Options{}); problem == nil || problem.Class != model.Refused || !strings.Contains(problem.Message, "$randomInt") {
		t.Fatalf("without a generator: %v, want refused naming $randomInt", problem)
	}
	n := 0
	generate := func(name string) (string, bool) {
		n++
		return fmt.Sprintf("%s-%d", name, n), name == "randomInt"
	}
	plan = model.Plan{URL: "{{$randomInt}} {{$randomInt}} {{$nope}}", Scopes: scopes()}
	if _, _, problem := Fill(&plan, Options{Dynamic: generate}); problem != nil || plan.URL != "randomInt-1 randomInt-2 {{$nope}}" {
		t.Fatalf("got %q, %v: want one value per use and an unknown name left as written", plan.URL, problem)
	}
}

func TestEveryFieldOfThePlanIsFilled(t *testing.T) {
	plan := model.Plan{
		URL: "{{host}}/x", Scopes: scopes(),
		Headers: []model.Header{{Name: "x-key", Value: "{{api_key}}"}},
		Params:  []model.Param{{Name: "v", Value: "{{version}}"}},
		Body:    model.Body{Type: "json", Text: `{"n":"{{name}}"}`, Form: []model.Header{{Name: "f", Value: "{{version}}"}}},
		Auth:    model.Auth{Type: "bearer", Token: "{{api_key}}", Username: "{{name}}", Password: "{{api_key}}", Key: "{{name}}", Value: "{{api_key}}"},
	}
	masked, _, problem := Fill(&plan, Options{})
	if problem != nil {
		t.Fatal(problem)
	}
	if plan.Headers[0].Value != "s3cr3t" || masked.Headers[0].Value != "***" {
		t.Errorf("header: real %q masked %q", plan.Headers[0].Value, masked.Headers[0].Value)
	}
	if plan.Params[0].Value != "v1" || plan.Body.Text != `{"n":"request"}` || plan.Body.Form[0].Value != "v1" {
		t.Errorf("params/body not filled: %+v %+v", plan.Params, plan.Body)
	}
	if plan.Auth.Token != "s3cr3t" || masked.Auth.Token != "***" || plan.Auth.Password != "s3cr3t" || plan.Auth.Username != "request" {
		t.Errorf("auth: real %+v masked %+v", plan.Auth, masked.Auth)
	}
}

func TestCostIgnoresUnusedVariables(t *testing.T) {
	s := scopes()
	for i := range 2000 {
		s.Environment[fmt.Sprintf("v%d", i)] = fmt.Sprintf("value {{v%d}}", (i+1)%2000)
	}
	start := time.Now()
	for range 200 {
		plan := model.Plan{URL: "{{host}}/x", Scopes: s}
		Fill(&plan, Options{})
	}
	if took := time.Since(start); took > 50*time.Millisecond {
		t.Fatalf("200 fills with 2,000 unused variables took %v", took)
	}
}
