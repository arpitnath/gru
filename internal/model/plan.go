package model

// Scopes are the variable scopes of one request, weakest first.
type Scopes struct {
	Collection  map[string]any `json:"collection"`
	Environment map[string]any `json:"env"`
	Folder      map[string]any `json:"folder"`
	Request     map[string]any `json:"request"`
	Runtime     map[string]any `json:"runtime"`

	// Secret holds the names of variables marked secret in a collection file.
	Secret map[string]bool `json:"-"`
}

// Plan is one request after merging: everything needed to run it.
type Plan struct {
	Path string
	Name string

	Method     string
	URL        string
	Params     []Param
	Headers    []Header
	Body       Body
	Auth       Auth
	Before     []string
	After      []string
	Tests      []string
	Assertions []Assertion
	Scopes     Scopes
	TimeoutMS  int
}

// NeedsBox reports whether running the plan involves any JavaScript.
func (p Plan) NeedsBox() bool {
	return len(p.Before)+len(p.After)+len(p.Tests)+len(p.Assertions) > 0
}
