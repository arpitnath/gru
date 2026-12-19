// Package model holds the nouns the rest of gru shares. It has no behaviour of its own.
package model

type Kind int

const (
	RequestItem Kind = iota
	FolderItem
	CollectionItem
	EnvironmentItem
)

// Item is one parsed file, exactly as written: nothing is merged or resolved.
type Item struct {
	Kind   Kind
	Path   string
	Source string
	Hash   string

	Name string
	Type string
	Seq  float64

	Method     string
	URL        string
	Params     []Param
	Headers    []Header
	Body       Body
	Auth       Auth
	Variables  []Variable
	Before     []string
	After      []string
	Tests      []string
	Assertions []Assertion
	TimeoutMS  int

	// ScriptFlow is the collection's setting for the order of after-response scripts and tests.
	ScriptFlow string
}

type Header struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Disabled bool   `json:"-"`
}

type Param struct {
	Name     string
	Value    string
	Type     string
	Disabled bool
}

type Body struct {
	Type string
	Text string
	Form []Header
}

type Auth struct {
	Type      string
	Username  string
	Password  string
	Token     string
	Key       string
	Value     string
	Placement string

	// OAuth2, as Bruno's files name it.
	Flow            string
	TokenURL        string
	ClientID        string
	ClientSecret    string
	ClientPlacement string
	Scope           string
	TokenPrefix     string
	TokenQuery      string
}

type Variable struct {
	Name     string
	Value    any
	Secret   bool
	Disabled bool
}

type Assertion struct {
	Expression string
	Operator   string
	Value      string
	Disabled   bool
}
