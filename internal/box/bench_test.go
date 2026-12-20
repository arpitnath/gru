package box

import (
	"testing"

	"github.com/arpitnath/gru/internal/model"
)

func benchContext() Context {
	return Context{Vars: model.Scopes{Collection: map[string]any{}, Environment: map[string]any{}, Folder: map[string]any{}, Request: map[string]any{}, Runtime: map[string]any{}},
		Req: Request{Method: "GET", URL: "http://127.0.0.1/x", Headers: map[string]string{}}}
}

var benchAssertions = []Assertion{{Name: "res.status", Value: "eq 200", Enabled: true}}

func oneRequest(b *testing.B, e *Engine) {
	if err := e.SetResponse(Response{Status: 200, StatusText: "OK", Headers: map[string]string{}, BodyText: `{"total":2}`, URL: "http://127.0.0.1/x"}); err != nil {
		b.Fatal(err)
	}
	if err := e.Assert(benchAssertions); err != nil {
		b.Fatal(err)
	}
	if _, err := e.Outcome(); err != nil {
		b.Fatal(err)
	}
}

// A new engine for every request: what a folder run does today.
func BenchmarkEnginePerRequest(b *testing.B) {
	for b.Loop() {
		e, err := Start(benchContext(), Parts{}, nil)
		if err != nil {
			b.Fatal(err)
		}
		oneRequest(b, e)
		e.Close()
	}
}

// Starting the engine alone, with nothing run in it.
func BenchmarkEngineStart(b *testing.B) {
	for b.Loop() {
		e, err := Start(benchContext(), Parts{}, nil)
		if err != nil {
			b.Fatal(err)
		}
		e.Close()
	}
}

// One engine for every request: what a folder run does now, with the check that nothing shared was changed.
func BenchmarkEngineReused(b *testing.B) {
	e, err := Start(benchContext(), Parts{}, nil)
	if err != nil {
		b.Fatal(err)
	}
	defer e.Close()
	for b.Loop() {
		if err := e.Reuse(benchContext(), Parts{}); err != nil {
			b.Fatal(err)
		}
		oneRequest(b, e)
		if !e.Clean() {
			b.Fatal("the engine was reported as changed")
		}
	}
}
