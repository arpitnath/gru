package workspace

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/arpitnath/gru/internal/model"
)

const brunoParse = `
const { parseRequest } = require(process.argv[1] + '/packages/bruno-filestore');
const fs = require('fs');
const out = {};
for (const file of JSON.parse(fs.readFileSync(0, 'utf8'))) {
  try {
    const item = parseRequest(fs.readFileSync(file, 'utf8'), { format: 'yml' });
    const r = item.request || {};
    const body = r.body || {};
    out[file] = {
      type: item.type, method: String(r.method || '').toUpperCase(), url: r.url || '',
      headers: (r.headers || []).map((h) => [h.name, h.value, h.enabled !== false]),
      bodyMode: body.mode || 'none',
      bodyText: typeof body[body.mode] === 'string' ? body[body.mode] : '',
      auth: (r.auth && r.auth.mode) || 'none',
      assertions: (r.assertions || []).map((a) => [a.name, a.value, a.enabled !== false]),
      before: (r.script && r.script.req) || '', after: (r.script && r.script.res) || '', tests: r.tests || '',
    };
  } catch (e) { out[file] = { error: String(e.message || e) }; }
}
process.stdout.write(JSON.stringify(out));
`

type parsed struct {
	Type       string  `json:"type"`
	Method     string  `json:"method"`
	URL        string  `json:"url"`
	Headers    [][]any `json:"headers"`
	BodyMode   string  `json:"bodyMode"`
	BodyText   string  `json:"bodyText"`
	Auth       string  `json:"auth"`
	Assertions [][]any `json:"assertions"`
	Before     string  `json:"before"`
	After      string  `json:"after"`
	Tests      string  `json:"tests"`
	Error      string  `json:"error"`
}

var brunoBodyMode = map[string]string{"": "none", "form-urlencoded": "formUrlEncoded", "multipart-form": "multipartForm"}

func asBrunoSeesIt(item model.Item) parsed {
	p := parsed{Method: item.Method, URL: item.URL, BodyMode: item.Body.Type, Auth: item.Auth.Type, Headers: [][]any{}, Assertions: [][]any{}}
	if mode, ok := brunoBodyMode[item.Body.Type]; ok {
		p.BodyMode = mode
	}
	if p.BodyMode == "json" || p.BodyMode == "text" || p.BodyMode == "xml" || p.BodyMode == "sparql" {
		p.BodyText = item.Body.Text
	}
	for _, h := range item.Headers {
		p.Headers = append(p.Headers, []any{h.Name, h.Value, !h.Disabled})
	}
	for _, a := range item.Assertions {
		p.Assertions = append(p.Assertions, []any{a.Expression, strings.TrimSpace(a.Operator + " " + a.Value), !a.Disabled})
	}
	p.Before, p.After, p.Tests = strings.Join(item.Before, "\n\n"), strings.Join(item.After, "\n\n"), strings.Join(item.Tests, "\n\n")
	return p
}

func TestSameAsBrunosParser(t *testing.T) {
	dir := os.Getenv("BRUNO_DIR")
	if dir == "" {
		t.Skip("SKIPPED, not passed: set BRUNO_DIR to a Bruno checkout to compare with Bruno's own YAML parser")
	}
	// COLLECTIONS names other folders to compare instead of Bruno's own fixtures, such as converted real collections.
	roots := []string{filepath.Join(dir, "packages/bruno-tests"), filepath.Join(dir, "e2e")}
	if other := os.Getenv("COLLECTIONS"); other != "" {
		roots = filepath.SplitList(other)
	}
	var files []string
	for _, root := range roots {
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				if d != nil && d.IsDir() && d.Name() == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			name := d.Name()
			if strings.HasSuffix(name, ".yml") && name != "folder.yml" && name != "opencollection.yml" && !strings.Contains(p, "environments") {
				if raw, err := os.ReadFile(p); err == nil && strings.Contains(string(raw), "\nhttp:") {
					files = append(files, p)
				}
			}
			return nil
		})
	}
	list, _ := json.Marshal(files)
	cmd := exec.Command("node", "-e", brunoParse, dir)
	cmd.Stdin = strings.NewReader(string(list))
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("running Bruno's parser: %v", err)
	}
	var want map[string]parsed
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}

	same, different, brunoFailed := 0, 0, 0
	for _, file := range files {
		b := want[file]
		if b.Error != "" {
			brunoFailed++
			continue
		}
		content, _ := os.ReadFile(file)
		item, err := parse(content, model.RequestItem)
		if err != nil {
			different++
			t.Errorf("%s: gru could not parse it: %v", file, err)
			continue
		}
		g := asBrunoSeesIt(item)
		b.Type = ""
		if len(b.Headers) == 0 {
			b.Headers = [][]any{}
		}
		if len(b.Assertions) == 0 {
			b.Assertions = [][]any{}
		}
		if reflect.DeepEqual(g, b) {
			same++
			continue
		}
		different++
		if different <= 8 {
			t.Errorf("%s differs in: %s", strings.TrimPrefix(file, dir+"/"), strings.Join(fieldsThatDiffer(g, b), "; "))
		}
	}
	t.Logf("%d fixture requests compared with Bruno's parser: %d same, %d different, %d Bruno could not parse", len(files), same, different, brunoFailed)
}

func fieldsThatDiffer(g, b parsed) []string {
	var out []string
	gv, bv := reflect.ValueOf(g), reflect.ValueOf(b)
	for i := range gv.NumField() {
		if !reflect.DeepEqual(gv.Field(i).Interface(), bv.Field(i).Interface()) {
			gj, _ := json.Marshal(gv.Field(i).Interface())
			bj, _ := json.Marshal(bv.Field(i).Interface())
			out = append(out, gv.Type().Field(i).Name+" bruno="+clip(string(bj))+" gru="+clip(string(gj)))
		}
	}
	return out
}

func clip(s string) string {
	if len(s) > 120 {
		return s[:120] + "…"
	}
	return s
}
