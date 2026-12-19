package resolver

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/arpitnath/gru/internal/model"
)

var reference = regexp.MustCompile(`\{\{([^}]+)\}\}`)

// lookup finds a name in the scopes, strongest first. authored reports whether the value was written in a
// collection file, as opposed to set while running.
func lookup(s model.Scopes, name string) (value any, authored, found bool) {
	if v, ok := s.Runtime[name]; ok {
		return v, false, true
	}
	for _, scope := range []map[string]any{s.Request, s.Folder, s.Environment, s.Collection} {
		if v, ok := scope[name]; ok {
			return v, true, true
		}
	}
	if env, ok := strings.CutPrefix(name, "process.env."); ok {
		return os.Getenv(env), false, true
	}
	return nil, false, false
}

func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// fill replaces each {{reference}} in a text. A value written in a collection file may itself hold
// references, and they are filled too. A value set while running is data: it is never filled again,
// because it may be text that came from a response.
func fill(s model.Scopes, in string) string {
	out, _ := fillWithin(s, in, nil)
	return out
}

// fillWithin also reports a cycle: a reference that leads back to a name already being filled. The
// reference that started a cycle is left exactly as written.
func fillWithin(s model.Scopes, in string, inside []string) (string, bool) {
	cycle := false
	out := reference.ReplaceAllStringFunc(in, func(match string) string {
		name := strings.TrimSpace(match[2 : len(match)-2])
		if slices.Contains(inside, name) {
			cycle = true
			return match
		}
		value, authored, found := lookup(s, name)
		if !found {
			return match
		}
		out := text(value)
		if !authored || !strings.Contains(out, "{{") {
			return out
		}
		filled, loops := fillWithin(s, out, append(inside, name))
		if loops {
			cycle = len(inside) > 0
			return match
		}
		return filled
	})
	return out, cycle
}

// Fill replaces every {{reference}} in the plan with its value. A name with no value is left as written.
func Fill(plan *model.Plan) {
	f := func(in string) string { return fill(plan.Scopes, in) }
	plan.URL = f(plan.URL)
	plan.Body.Text = f(plan.Body.Text)
	for i := range plan.Headers {
		plan.Headers[i].Value = f(plan.Headers[i].Value)
	}
	for i := range plan.Params {
		plan.Params[i].Value = f(plan.Params[i].Value)
	}
	for i := range plan.Body.Form {
		plan.Body.Form[i].Value = f(plan.Body.Form[i].Value)
	}
	a := &plan.Auth
	a.Username, a.Password, a.Token, a.Key, a.Value = f(a.Username), f(a.Password), f(a.Token), f(a.Key), f(a.Value)
}
