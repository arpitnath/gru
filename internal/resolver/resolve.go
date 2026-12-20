package resolver

import (
	"encoding/json"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/arpitnath/gru/internal/model"
)

const masked = "***"

// Dynamic generates the value of a {{$name}} variable. It is called once for each use.
type Dynamic func(name string) (value string, known bool)

type Options struct {
	Dynamic Dynamic
	// ExpandRuntime fills references inside values set while running, as Bruno does.
	ExpandRuntime bool
	// Secret finds the value of a secret that a collection file names without a value.
	Secret func(name string) (string, bool)
	// Remember is told every secret value placed into the plan, so it can be hidden wherever text is shown.
	Remember func(value string)
}

// Report is what filling a plan found out, for the caller to show.
type Report struct {
	// Unresolved are the names that had no value. They were left as written.
	Unresolved []string
	// LeftAlone are the variables set while running whose value holds a reference that was not filled.
	LeftAlone []string
	// Secrets are the names of the secrets whose values were placed into the plan.
	Secrets []string
	// Later are the dynamic variables left as written because nothing is being sent.
	Later []string
}

type origin int

const (
	runtime origin = iota
	authored
	process
)

type filler struct {
	scopes  model.Scopes
	options Options
	report  Report
	cycle   []string
	refused *model.Problem
}

func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case json.RawMessage:
		return string(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// walk follows a path such as name.tags[0] into objects and lists, the way Bruno's lookup does:
// a list or a text also answers to "length".
func walk(value any, path string) (any, bool) {
	for _, step := range strings.FieldsFunc(path, func(r rune) bool { return r == '.' || r == '[' || r == ']' }) {
		switch x := value.(type) {
		case json.RawMessage:
			next, ok := child(x, step)
			if !ok {
				return nil, false
			}
			value = next
		case string:
			if step != "length" {
				return nil, false
			}
			value = len(utf16.Encode([]rune(x)))
		default:
			return nil, false
		}
	}
	return value, true
}

func child(composite json.RawMessage, step string) (any, bool) {
	if composite[0] == '{' {
		var fields map[string]json.RawMessage
		json.Unmarshal(composite, &fields)
		raw, ok := fields[step]
		if !ok {
			return nil, false
		}
		return model.Value(raw)
	}
	var items []json.RawMessage
	json.Unmarshal(composite, &items)
	if step == "length" {
		return len(items), true
	}
	i, err := strconv.Atoi(step)
	if err != nil || i < 0 || i >= len(items) {
		return nil, false
	}
	return model.Value(items[i])
}

func (f *filler) lookup(name string) (value any, from origin, secret, found bool) {
	if env, ok := strings.CutPrefix(name, "process.env."); ok {
		return os.Getenv(env), process, true, true
	}
	root := name
	if i := strings.IndexAny(name, ".["); i > 0 {
		root = name[:i]
	}
	layers := []map[string]any{f.scopes.Runtime, f.scopes.Request, f.scopes.Folder, f.scopes.Environment, f.scopes.Collection}
	for _, key := range []string{name, root} {
		for i, layer := range layers {
			v, ok := layer[key]
			if !ok {
				continue
			}
			from = authored
			if i == 0 {
				from = runtime
			}
			secret = f.scopes.Secret[key]
			if key != name {
				if v, ok = walk(v, name[len(root):]); !ok {
					return nil, from, secret, false
				}
			}
			if secret && v == "" && f.options.Secret != nil {
				v, _ = f.options.Secret(key)
			}
			return v, from, secret, true
		}
		if root == name {
			break
		}
	}
	return nil, 0, false, false
}

func (f *filler) note(list *[]string, name string) {
	if !slices.Contains(*list, name) {
		*list = append(*list, name)
	}
}

// fill returns a text with its references filled, twice: as it goes on the wire, and with secrets hidden.
func (f *filler) fill(in string, inside []string) (real, hidden string) {
	var r, h strings.Builder
	for _, p := range split(in) {
		pr, ph := f.piece(p, inside)
		r.WriteString(pr)
		h.WriteString(ph)
	}
	return r.String(), h.String()
}

func (f *filler) piece(p piece, inside []string) (real, hidden string) {
	switch p.kind {
	case literal:
		return p.text, p.text
	case dynamic:
		if f.options.Dynamic == nil {
			if f.refused == nil {
				f.refused = model.Problemf(model.Refused, "the request uses the dynamic variable {{$%s}}, which gru does not support yet", p.name)
			}
			return p.text, p.text
		}
		if v, known := f.options.Dynamic(p.name); known {
			return v, v
		}
		f.note(&f.report.Unresolved, "$"+p.name)
		return p.text, p.text
	}

	if slices.Contains(inside, p.name) {
		if f.cycle == nil {
			f.cycle = append(slices.Clone(inside[slices.Index(inside, p.name):]), p.name)
		}
		return p.text, p.text
	}
	value, from, secret, found := f.lookup(p.name)
	if !found {
		f.note(&f.report.Unresolved, p.name)
		return p.text, p.text
	}
	out := text(value)
	holdsReference := strings.Contains(out, "{{")
	switch {
	case holdsReference && (from == authored || (from == runtime && f.options.ExpandRuntime)):
		real, hidden = f.fill(out, append(inside, p.name))
	case holdsReference && from == runtime:
		f.note(&f.report.LeftAlone, p.name)
		real, hidden = out, out
	default:
		real, hidden = out, out
	}
	if secret {
		hidden = masked
		f.note(&f.report.Secrets, p.name)
		if f.options.Remember != nil {
			f.options.Remember(real)
		}
	}
	return real, hidden
}

// Fill replaces every reference in the plan with its value, in place. It returns the same plan with secrets
// hidden, for anything that is shown or stored.
//
// A value written in a collection file may hold references, and they are filled too. A value set while
// running is data and is left alone, because it may be text that came from a response.
func Fill(plan *model.Plan, options Options) (model.Plan, Report, *model.Problem) {
	f := &filler{scopes: plan.Scopes, options: options}
	hidden := *plan
	hidden.Headers, hidden.Params, hidden.Body.Form = slices.Clone(plan.Headers), slices.Clone(plan.Params), slices.Clone(plan.Body.Form)

	shown := Fields(&hidden)
	for i, field := range Fields(plan) {
		*field, *shown[i] = f.fill(*field, nil)
	}

	switch {
	case f.cycle != nil:
		return hidden, f.report, model.Problemf(model.Refused, "variables refer to each other: %s", strings.Join(f.cycle, " → ")).
			WithFix("Nothing was sent")
	case f.refused != nil:
		return hidden, f.report, f.refused
	}
	slices.Sort(f.report.Unresolved)
	return hidden, f.report, nil
}

// Fields are the texts of a plan that can hold a reference, in a fixed order.
func Fields(plan *model.Plan) []*string {
	fields := []*string{&plan.URL, &plan.Body.Text, &plan.Auth.Username, &plan.Auth.Password, &plan.Auth.Token, &plan.Auth.Key, &plan.Auth.Value}
	for i := range plan.Headers {
		fields = append(fields, &plan.Headers[i].Value)
	}
	for i := range plan.Params {
		fields = append(fields, &plan.Params[i].Value)
	}
	for i := range plan.Body.Form {
		fields = append(fields, &plan.Body.Form[i].Value)
	}
	return fields
}

// Home is the host, with its port, of the request's URL as the collection's files define it: nothing set
// while running is used. It is empty when the host cannot be known that way.
func Home(plan model.Plan) string {
	scopes := plan.Scopes
	scopes.Runtime = nil
	f := &filler{scopes: scopes}
	written, _ := f.fill(plan.URL, nil)
	u, err := url.Parse(written)
	if err != nil || strings.Contains(u.Host, "{") {
		return ""
	}
	return u.Host
}

// References lists the variable names a plan refers to, sorted, each once.
func References(plan *model.Plan) []string {
	var names []string
	for _, field := range Fields(plan) {
		for _, p := range split(*field) {
			if name := strings.TrimSpace(p.name); p.kind == reference && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return names
}
