package resolver

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/arpitnath/gru/internal/model"
)

const brunoInterpolate = `
const { interpolate } = require(process.argv[1] + '/packages/bruno-common');
const { vars, templates } = JSON.parse(require('fs').readFileSync(0, 'utf8'));
process.stdout.write(JSON.stringify(templates.map((t) => interpolate(t, vars))));
`

const compareVars = `{
  "host": "https://api.example.com", "base": "{{host}}/v1", "deep": "{{base}}/users", "n": 42, "f": 1.5,
  "t": true, "no": false, "nothing": null, "empty": "", "obj": {"a": 1, "b": [1, 2]}, "list": [1, "two", {"k": "v"}],
  "user": {"name": "arpit", "tags": ["x", "y"], "address": {"city": "Pune"}}, "dotted.key": "exact",
  "quote": "he said \"hi\"", "newline": "a\nb", "partly": "{{missing}} and {{n}}", "spaced": " padded ",
  "unicode": "naïve ☕", "braces": "} {", "zero": 0
}`

func compareTemplates() []string {
	single := []string{
		"{{host}}", "{{base}}", "{{deep}}", "{{n}}", "{{f}}", "{{t}}", "{{no}}", "{{nothing}}", "{{empty}}", "{{obj}}",
		"{{list}}", "{{list[0]}}", "{{list[1]}}", "{{list[2]}}", "{{list[2].k}}", "{{list[9]}}", "{{user}}", "{{user.name}}",
		"{{user.tags}}", "{{user.tags[1]}}", "{{user.address.city}}", "{{user.missing}}", "{{dotted.key}}", "{{quote}}",
		"{{newline}}", "{{partly}}", "{{spaced}}", "{{unicode}}", "{{braces}}", "{{zero}}", "{{missing}}", "{{ host }}",
		"{{host }}", "{{ host}}", "{{}}", "{{ }}", "{{", "}}", "{ {host} }", "{{{host}}}", "{{host}", "{host}}",
		"{{obj.a}}", "{{obj.b[1]}}", "{{obj.b.length}}", "{{list.length}}", "{{user.tags.0}}", "{{HOST}}", "{{n.x}}",
	}
	out := append([]string{}, single...)
	for _, s := range single[:24] {
		out = append(out, "before "+s+" after", s+s, `{"k": "`+s+`", "n": `+s+`}`, s+"/path?q="+s+"&x={{n}}")
	}
	return out
}

func TestSameAsBrunosInterpolation(t *testing.T) {
	dir := os.Getenv("BRUNO_DIR")
	if dir == "" {
		t.Skip("SKIPPED, not passed: set BRUNO_DIR to a Bruno checkout to compare with Bruno's own interpolation")
	}
	templates := compareTemplates()
	input, _ := json.Marshal(map[string]any{"vars": json.RawMessage(compareVars), "templates": templates})
	cmd := exec.Command("node", "-e", brunoInterpolate, dir)
	cmd.Stdin = strings.NewReader(string(input))
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("running Bruno's interpolation: %v", err)
	}
	var want []string
	if err := json.Unmarshal(output, &want); err != nil {
		t.Fatal(err)
	}

	var raw map[string]json.RawMessage
	json.Unmarshal([]byte(compareVars), &raw)
	vars := model.Values(raw)

	different := 0
	for i, template := range templates {
		plan := model.Plan{URL: template, Scopes: model.Scopes{Environment: vars}}
		if _, _, problem := Fill(&plan, Options{}); problem != nil {
			t.Errorf("%q: gru refused: %v", template, problem)
			continue
		}
		if plan.URL != want[i] {
			different++
			t.Errorf("%q\n   bruno: %q\n   gru:   %q", template, want[i], plan.URL)
		}
	}
	t.Logf("%d templates compared with Bruno's interpolation, %d different", len(templates), different)
}
