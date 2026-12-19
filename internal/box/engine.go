// Package box runs JavaScript that gru did not write, with no power except what Go hands it.
package box

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"modernc.org/quickjs"

	"github.com/arpitnath/gru/internal/model"
)

// bundle.bc is Bruno's sandbox library bundle compiled to QuickJS bytecode. Bytecode does not load across
// QuickJS releases, so it is rebuilt whenever modernc.org/quickjs is upgraded.
//
//go:embed bundle.bc
var bundle []byte

//go:embed prelude.js
var prelude string

// ponytail: crypto is Math.random, enough for the bundle to load. Step 5 bridges the operating system's.
const beforeBundle = `var global = globalThis;
globalThis.crypto = {getRandomValues: function (a) { for (var i = 0; i < a.length; i++) a[i] = Math.floor(Math.random() * 256); return a; }};`

const scriptLimit = 10 * time.Second

type Request struct {
	Name     string            `json:"name"`
	Method   string            `json:"method"`
	URL      string            `json:"url"`
	Headers  map[string]string `json:"headers"`
	Body     string            `json:"body"`
	BodyType string            `json:"bodyType"`
}

type Response struct {
	Status       int               `json:"status"`
	StatusText   string            `json:"statusText"`
	Headers      map[string]string `json:"headers"`
	BodyText     string            `json:"bodyText"`
	ResponseTime int64             `json:"responseTime"`
	URL          string            `json:"url"`
	Size         int               `json:"size"`
}

type Context struct {
	Vars           model.Scopes      `json:"vars"`
	Req            Request           `json:"req"`
	ProcessEnv     map[string]string `json:"processEnv"`
	EnvName        string            `json:"envName"`
	CollectionName string            `json:"collectionName"`
	Cwd            string            `json:"cwd"`
}

type Result struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

// Outcome is everything a script changed or produced, read back from the engine as JSON.
type Outcome struct {
	Req     Request                    `json:"req"`
	Runtime map[string]json.RawMessage `json:"runtime"`
	Env     map[string]json.RawMessage `json:"env"`
	Results []Result                   `json:"results"`
	Logs    []string                   `json:"logs"`
	Error   *string                    `json:"error"`
	Failed  bool                       `json:"failed"`
	Done    bool                       `json:"done"`
	Out     json.RawMessage            `json:"out"`
}

type Engine struct{ vm *quickjs.VM }

func Start(ctx Context) (*Engine, error) {
	vm, err := quickjs.NewVM()
	if err != nil {
		return nil, err
	}
	vm.SetEvalTimeout(scriptLimit)
	e := &Engine{vm}
	if _, err := vm.Eval(beforeBundle, quickjs.EvalGlobal); err != nil {
		return nil, err
	}
	if _, err := vm.EvalBytecode(bundle); err != nil {
		return nil, err
	}
	if _, err := vm.Eval(prelude, quickjs.EvalGlobal); err != nil {
		return nil, err
	}
	return e, e.call("__setup", ctx)
}

func (e *Engine) Close() { e.vm.Close() }

// call runs a prelude function with JSON arguments, then lets promises settle. JSON is valid JavaScript,
// so arguments need no escaping of their own.
func (e *Engine) call(fn string, args ...any) error {
	src := fn + "("
	for i, a := range args {
		b, err := json.Marshal(a)
		if err != nil {
			return err
		}
		if i > 0 {
			src += ","
		}
		src += string(b)
	}
	if _, err := e.vm.Eval(src+")", quickjs.EvalGlobal); err != nil {
		return err
	}
	for {
		n, err := e.vm.ExecutePendingJobs()
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
	}
}

// Script runs user code. A thrown error, or a promise that never settles, is returned as an error
// together with whatever the script produced before it.
func (e *Engine) Script(code string) (Outcome, error) {
	if err := e.call("__run", code); err != nil {
		return Outcome{}, err
	}
	out, err := e.Outcome()
	if err != nil {
		return out, err
	}
	if out.Error != nil {
		return out, errors.New(*out.Error)
	}
	if !out.Done {
		return out, errors.New("script is still waiting on something gru cannot provide (a timer or a request)")
	}
	return out, nil
}

func (e *Engine) SetResponse(r Response) error { return e.call("__setRes", r) }

func (e *Engine) Assert(expression, operator, value string) error {
	return e.call("__assert", expression, operator, value)
}

func (e *Engine) Outcome() (Outcome, error) {
	var out Outcome
	v, err := e.vm.Eval("__state()", quickjs.EvalGlobal)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal([]byte(fmt.Sprint(v)), &out)
}
