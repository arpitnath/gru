package resolver

import (
	"testing"

	"github.com/arpitnath/gru/internal/model"
)

func scopes() model.Scopes {
	return model.Scopes{
		Collection:  map[string]any{"name": "collection", "version": "v1"},
		Environment: map[string]any{"name": "environment", "host": "https://api.example.com", "base": "{{host}}/{{version}}", "key": "{{process.env.GRU_TEST_KEY}}"},
		Folder:      map[string]any{"name": "folder"},
		Request:     map[string]any{"name": "request"},
		Runtime:     map[string]any{},
	}
}

func TestScopeOrder(t *testing.T) {
	s := scopes()
	for _, want := range []string{"request", "folder", "environment", "collection"} {
		if got := fill(s, "{{name}}"); got != want {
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
	if got := fill(s, "{{name}}"); got != "runtime" {
		t.Fatalf("runtime did not win: %q", got)
	}
}

func TestFileValueIsExpanded(t *testing.T) {
	t.Setenv("GRU_TEST_KEY", "k-123")
	s := scopes()
	if got := fill(s, "{{base}}/users"); got != "https://api.example.com/v1/users" {
		t.Fatalf("got %q", got)
	}
	if got := fill(s, "{{key}}"); got != "k-123" {
		t.Fatalf("process env inside a file value: got %q", got)
	}
}

func TestRuntimeValueIsNotExpanded(t *testing.T) {
	s := scopes()
	s.Runtime["from_response"] = "hello {{host}}"
	if got := fill(s, "{{from_response}}"); got != "hello {{host}}" {
		t.Fatalf("a runtime value was expanded: %q", got)
	}
}

func TestCycleEndsAndIsLeftAsWritten(t *testing.T) {
	s := scopes()
	s.Environment["a"], s.Environment["b"] = "{{b}}", "{{a}}"
	if got := fill(s, "x {{a}}"); got != "x {{a}}" {
		t.Fatalf("got %q, want the reference left as written", got)
	}
}

func TestUnresolvedIsLeftAsWritten(t *testing.T) {
	if got := fill(scopes(), "{{missing}}/x"); got != "{{missing}}/x" {
		t.Fatalf("got %q", got)
	}
}

func TestObjectAndNumberValues(t *testing.T) {
	s := scopes()
	s.Request["obj"], s.Request["n"] = map[string]any{"a": 1}, 42
	if got := fill(s, "{{obj}} {{n}}"); got != `{"a":1} 42` {
		t.Fatalf("got %q", got)
	}
}
