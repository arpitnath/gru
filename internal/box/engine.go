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

//go:embed before.js
var before string

//go:embed prelude.js
var prelude string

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

// Assertion is one assertion in the form Bruno's own runtime takes: the value holds the operator too.
type Assertion struct {
	Name    string `json:"name"`
	Value   string `json:"value"`
	Enabled bool   `json:"enabled"`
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
	Next    string                     `json:"next"`
	Skip    bool                       `json:"skip"`
	Stop    bool                       `json:"stop"`
}

// HostFunc is one function Go offers to JavaScript. Arguments and the result cross as JSON.
type HostFunc func(args []json.RawMessage) (any, error)

// ErrTimeLimit is returned when code runs past its limit.
var ErrTimeLimit = errors.New("the code reached its time limit")

type Engine struct {
	vm       *quickjs.VM
	host     map[string]HostFunc
	deadline time.Time
	timedOut bool
	loaded   Parts
}

// Start loads the parts a request needs and sets up its request and variables. host is the table of
// functions the code may call; sleep, random and url are always there.
func Start(ctx Context, parts Parts, host map[string]HostFunc) (*Engine, error) {
	vm, err := quickjs.NewVM()
	if err != nil {
		return nil, err
	}
	e := &Engine{vm: vm, host: map[string]HostFunc{"sleep": nil, "random": random, "url": parseURL}}
	e.host["sleep"] = e.sleep
	for name, fn := range host {
		e.host[name] = fn
	}
	e.arm(scriptLimit)
	if err := vm.RegisterFunc("__host", e.dispatch, false); err != nil {
		return nil, err
	}
	if _, err := vm.Eval(before, quickjs.EvalGlobal); err != nil {
		return nil, err
	}
	if _, err := vm.EvalBytecode(brunoPart); err != nil {
		return nil, err
	}
	if _, err := vm.Eval(prelude, quickjs.EvalGlobal); err != nil {
		return nil, err
	}
	return e, e.Reuse(ctx, parts)
}

// Reuse readies the engine for another request: it loads any part this request needs that is not loaded
// yet, removes whatever the last request's scripts left on the global object, and sets up the new request.
func (e *Engine) Reuse(ctx Context, parts Parts) error {
	e.arm(scriptLimit)
	for _, part := range parts.missingFrom(e.loaded) {
		if _, err := e.vm.EvalBytecode(part); err != nil {
			return err
		}
	}
	e.loaded = Parts{Libs: e.loaded.Libs || parts.Libs, Dynamic: e.loaded.Dynamic || parts.Dynamic}
	return e.call("__setup", ctx)
}

func (e *Engine) Close() { e.vm.Close() }

func (e *Engine) arm(limit time.Duration) {
	e.deadline, e.timedOut = time.Now().Add(limit), false
	e.vm.SetEvalTimeout(limit)
}

type hostReply struct {
	Value any    `json:"value,omitempty"`
	Error string `json:"error,omitempty"`
}

// dispatch is the one function JavaScript can call. It looks the name up in the host table.
func (e *Engine) dispatch(name, argsJSON string) string {
	var args []json.RawMessage
	json.Unmarshal([]byte(argsJSON), &args)
	var reply hostReply
	switch fn, known := e.host[name]; {
	case !known:
		reply.Error = "gru: " + name + " is not available here"
	case time.Now().After(e.deadline):
		reply.Error = ErrTimeLimit.Error()
	default:
		value, err := fn(args)
		if err != nil {
			reply.Error = err.Error()
		}
		reply.Value = value
	}
	if reply.Error == ErrTimeLimit.Error() {
		e.timedOut = true
	}
	out, _ := json.Marshal(reply)
	return string(out)
}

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
	e.arm(scriptLimit)
	err := e.call("__run", code)
	if e.timedOut || time.Now().After(e.deadline) {
		return Outcome{}, ErrTimeLimit
	}
	if err != nil {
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
		return out, errors.New("the script is still waiting on something that never finished")
	}
	return out, nil
}

func (e *Engine) SetResponse(r Response) error { return e.call("__setRes", r) }

// Assert runs the request's assertions through Bruno's own assertion runtime.
func (e *Engine) Assert(assertions []Assertion) error {
	e.arm(scriptLimit)
	return e.call("__assert", assertions)
}

// Dynamic generates one {{$name}} value from Bruno's table. The dynamic part must have been loaded.
func (e *Engine) Dynamic(name string) (string, bool) {
	quoted, _ := json.Marshal(name)
	v, err := e.vm.Eval("__dynamic("+string(quoted)+")", quickjs.EvalGlobal)
	if err != nil {
		return "", false
	}
	var generated struct {
		Known bool   `json:"known"`
		Value string `json:"value"`
	}
	json.Unmarshal([]byte(fmt.Sprint(v)), &generated)
	return generated.Value, generated.Known
}

// Clean reports whether the scripts left everything they share with later requests as it was.
func (e *Engine) Clean() bool {
	v, err := e.vm.Eval("__clean()", quickjs.EvalGlobal)
	return err == nil && fmt.Sprint(v) == "true"
}

func (e *Engine) Outcome() (Outcome, error) {
	var out Outcome
	v, err := e.vm.Eval("__state()", quickjs.EvalGlobal)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal([]byte(fmt.Sprint(v)), &out)
}
