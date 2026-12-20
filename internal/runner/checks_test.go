package runner

import (
	"fmt"
	"testing"

	"github.com/arpitnath/gru/internal/box"
	"github.com/arpitnath/gru/internal/model"
)

const checkedBody = `{"total":199,"ratio":0.5,"name":"Customer 7","ok":true,"none":null,"items":[{"id":1},{"id":2}],"nested":{"deep":{"n":3}},"text":"it's \"quoted\""}`

var checkedHeaders = []model.Header{{Name: "content-type", Value: "application/json"}, {Name: "x-request-id", Value: "req_7"}}

// byBruno runs one assertion through Bruno's own assertion code in the engine.
func byBruno(t *testing.T, a model.Assertion, status int) model.Check {
	t.Helper()
	e, err := box.Start(box.Context{Vars: model.Scopes{Collection: map[string]any{}, Environment: map[string]any{}, Folder: map[string]any{}, Request: map[string]any{}, Runtime: map[string]any{}},
		Req: box.Request{Method: "GET", URL: "http://127.0.0.1/x", Headers: map[string]string{}}}, box.Parts{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	headers := map[string]string{}
	for _, h := range checkedHeaders {
		headers[h.Name] = h.Value
	}
	e.SetResponse(box.Response{Status: status, StatusText: "OK", Headers: headers, BodyText: checkedBody, ResponseTime: 12, URL: "http://127.0.0.1/x"})
	if err := e.Assert([]box.Assertion{{Name: a.Expression, Value: a.Operator + " " + a.Value, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	out, err := e.Outcome()
	if err != nil || len(out.Results) != 1 {
		t.Fatalf("%+v: %v, %d results", a, err, len(out.Results))
	}
	r := out.Results[0]
	return model.Check{Kind: r.Kind, Name: r.Name, OK: r.OK, Found: r.Error}
}

func TestPlainChecksAgreeWithBrunosOwn(t *testing.T) {
	cases := []model.Assertion{
		{Expression: "res.status", Operator: "eq", Value: "200"}, {Expression: "res.status", Operator: "eq", Value: "404"},
		{Expression: "res.status", Operator: "neq", Value: "200"}, {Expression: "res.status", Operator: "neq", Value: "500"},
		{Expression: "res.status", Operator: "eq", Value: "\"200\""}, {Expression: "res.status", Operator: "eq", Value: ""},
		{Expression: "res.body.total", Operator: "eq", Value: "199"}, {Expression: "res.body.total", Operator: "eq", Value: "200"},
		{Expression: "res.body.total", Operator: "gt", Value: "100"}, {Expression: "res.body.total", Operator: "gt", Value: "199"},
		{Expression: "res.body.total", Operator: "gte", Value: "199"}, {Expression: "res.body.total", Operator: "gte", Value: "200"},
		{Expression: "res.body.total", Operator: "lt", Value: "200"}, {Expression: "res.body.total", Operator: "lt", Value: "5"},
		{Expression: "res.body.total", Operator: "lte", Value: "199"}, {Expression: "res.body.total", Operator: "lte", Value: "1"},
		{Expression: "res.body.ratio", Operator: "eq", Value: "0.5"}, {Expression: "res.body.ratio", Operator: "lt", Value: "0.25"},
		{Expression: "res.body.name", Operator: "eq", Value: "Customer 7"}, {Expression: "res.body.name", Operator: "eq", Value: "Customer 8"},
		{Expression: "res.body.name", Operator: "eq", Value: "'Customer 7'"}, {Expression: "res.body.name", Operator: "neq", Value: "Customer 7"},
		{Expression: "res.body.ok", Operator: "eq", Value: "true"}, {Expression: "res.body.ok", Operator: "eq", Value: "false"},
		{Expression: "res.body.none", Operator: "eq", Value: "null"}, {Expression: "res.body.none", Operator: "eq", Value: "0"},
		{Expression: "res.body.missing", Operator: "eq", Value: "undefined"}, {Expression: "res.body.missing", Operator: "eq", Value: "1"},
		{Expression: "res.body.items[1].id", Operator: "eq", Value: "2"}, {Expression: "res.body.items[5]", Operator: "eq", Value: "undefined"},
		{Expression: "res.body.items.length", Operator: "eq", Value: "2"}, {Expression: "res.body.items.length", Operator: "eq", Value: "3"},
		{Expression: "res.body.name.length", Operator: "eq", Value: "10"},
		{Expression: "res.body.nested.deep.n", Operator: "eq", Value: "3"}, {Expression: "res.body.nested.deep.n", Operator: "gte", Value: "4"},
		{Expression: "res.headers['x-request-id']", Operator: "eq", Value: "req_7"}, {Expression: "res.headers['x-request-id']", Operator: "eq", Value: "req_8"},
		{Expression: "res.headers.etag", Operator: "eq", Value: "undefined"},
		{Expression: "res.responseTime", Operator: "lt", Value: "500"}, {Expression: "res.responseTime", Operator: "lt", Value: "5"},
		{Expression: "res.body.total", Operator: "eq", Value: "true"}, {Expression: "res.body.ok", Operator: "eq", Value: "1"},
		{Expression: "res.body.total", Operator: "gt", Value: "0"}, {Expression: "res.body.total", Operator: "lt", Value: "0"}, {Expression: "res.body.total", Operator: "eq", Value: "-3"},
		{Expression: "res.body.total", Operator: "eq", Value: "007"}, {Expression: "res.body.ratio", Operator: "gte", Value: "0.75"}, {Expression: "res.body.name", Operator: "eq", Value: "  Customer 7  "},
		{Expression: "res.body.items[0].id", Operator: "neq", Value: "1"}, {Expression: "res.body.none", Operator: "neq", Value: "null"},
	}
	res := received{status: 200, millis: 12, headers: checkedHeaders, body: []byte(checkedBody)}
	for _, a := range cases {
		got, handled := plainChecks([]model.Assertion{a}, res)
		if !handled {
			t.Errorf("%s %s %q: not handled in Go, expected it to be", a.Expression, a.Operator, a.Value)
			continue
		}
		if want := byBruno(t, a, 200); got[0] != want {
			t.Errorf("%s %s %q:\n  Go:    %+v\n  Bruno: %+v", a.Expression, a.Operator, a.Value, got[0], want)
		}
	}
}

func TestChecksTheEngineMustDecideAreLeftToIt(t *testing.T) {
	res := received{status: 200, millis: 12, headers: checkedHeaders, body: []byte(checkedBody)}
	for _, a := range []model.Assertion{
		{Expression: "res.body.total + 1", Operator: "eq", Value: "200"},
		{Expression: "res.body.items", Operator: "eq", Value: "x"},
		{Expression: "res.body.nested", Operator: "neq", Value: "x"},
		{Expression: "res.body.none.x", Operator: "eq", Value: "1"},
		{Expression: "res.body.toString", Operator: "eq", Value: "1"},
		{Expression: "res.body.total", Operator: "eq", Value: "{{expected}}"},
		{Expression: "res.body.total", Operator: "eq", Value: "${1+1}"},
		{Expression: "res.body.total", Operator: "eq", Value: "1e2"},
		{Expression: "res.body.total", Operator: "gt", Value: "abc"},
		{Expression: "res.body.name", Operator: "gt", Value: "5"},
		{Expression: "res.body.text", Operator: "eq", Value: "x"},
		{Expression: "res.body.total", Operator: "contains", Value: "1"},
		{Expression: "res.body.total", Operator: "isNumber", Value: ""},
		{Expression: "res.getStatus()", Operator: "eq", Value: "200"},
	} {
		if _, handled := plainChecks([]model.Assertion{a}, res); handled {
			t.Errorf("%s %s %q was decided in Go; it needs the engine", a.Expression, a.Operator, a.Value)
		}
	}
}

func TestRequestWithOnlyPlainChecksStartsNoEngine(t *testing.T) {
	f := setup(t, map[string]string{"good.yml": request("GET", "/x", passing), "bad.yml": request("GET", "/x", failing)}, ok)
	good, bad := f.runner.Run("good"), f.runner.Run("bad")
	if !good.Exchange.Passed() || len(good.Exchange.Checks) != 1 || good.Exchange.Checks[0].Name != "res.status eq 200" {
		t.Fatalf("passing request: %+v", good.Exchange.Checks)
	}
	if bad.Exchange.Passed() || fmt.Sprint(bad.Exchange.Checks) != "[{assert res.body.n eq 8 false expected 7 to equal 8}]" {
		t.Fatalf("failing request: %+v", bad.Exchange.Checks)
	}
	if f.runner.boxStarts != 0 {
		t.Fatalf("plain checks started the engine %d times", f.runner.boxStarts)
	}
}

func TestCheckThatNeedsTheEngineStillGetsIt(t *testing.T) {
	late := "\nruntime:\n  assertions:\n    - expression: res.body\n      operator: neq\n      value: \"x\"\n"
	f := setup(t, map[string]string{"computed.yml": request("GET", "/x", computed), "late.yml": request("GET", "/x", late)}, ok)
	for _, path := range []string{"computed", "late"} {
		if res := f.runner.Run(path); !res.Exchange.Passed() || len(res.Exchange.Checks) != 1 {
			t.Fatalf("%s: %+v, problem %v", path, res.Exchange.Checks, res.Exchange.Problem)
		}
	}
	if f.runner.boxStarts == 0 {
		t.Fatal("checks that need the engine were decided without it")
	}
}
