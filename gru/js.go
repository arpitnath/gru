package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"modernc.org/quickjs"
)

// bundle.bc is Bruno's own sandbox library bundle (chai, moment, ajv, crypto-js, ...), compiled to QuickJS
// bytecode. Rebuild it from packages/bruno-js/src/sandbox/bundle-browser-rollup.js with vm.Compile whenever
// modernc.org/quickjs is upgraded: bytecode does not load across QuickJS releases.
//
//go:embed bundle.bc
var bundle []byte

//go:embed prelude.js
var prelude string

// ponytail: crypto here is Math.random, enough for the bundle to load. Bridge crypto/rand before trusting it.
const beforeBundle = `var global = globalThis;
globalThis.crypto = {getRandomValues: function (a) { for (var i = 0; i < a.length; i++) a[i] = Math.floor(Math.random() * 256); return a; }};`

type jsResult struct {
	Kind, Name, Error string
	OK                bool `json:"ok"`
}

type jsState struct {
	Req     jsReq          `json:"req"`
	Runtime map[string]any `json:"runtime"`
	Env     map[string]any `json:"env"`
	Results []jsResult     `json:"results"`
	Logs    []string       `json:"logs"`
	Error   *string        `json:"error"`
	Done    bool           `json:"done"`
}

type jsReq struct {
	Name     string            `json:"name"`
	Method   string            `json:"method"`
	URL      string            `json:"url"`
	Headers  map[string]string `json:"headers"`
	Body     string            `json:"body"`
	BodyType string            `json:"bodyType"`
}

type engine struct{ vm *quickjs.VM }

func newEngine(ctx any) (*engine, error) {
	vm, err := quickjs.NewVM()
	if err != nil {
		return nil, err
	}
	vm.SetEvalTimeout(10 * time.Second)
	e := &engine{vm}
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

// call runs a prelude function with JSON arguments, then lets promises settle.
func (e *engine) call(fn string, args ...any) error {
	src := fn + "("
	for i, a := range args {
		b, _ := json.Marshal(a) // JSON is valid JavaScript, so no escaping of our own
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

// script runs user code and reports a thrown error or a promise that never settled.
func (e *engine) script(code string) (*jsState, error) {
	if err := e.call("__run", code); err != nil {
		return nil, err
	}
	st, err := e.state()
	if err != nil {
		return nil, err
	}
	if st.Error != nil {
		return st, errors.New(*st.Error)
	}
	if !st.Done {
		return st, errors.New("script is still waiting on something gru cannot provide (a timer or a request)")
	}
	return st, nil
}

func (e *engine) state() (*jsState, error) {
	v, err := e.vm.Eval("__state()", quickjs.EvalGlobal)
	if err != nil {
		return nil, err
	}
	var st jsState
	if err := json.Unmarshal([]byte(fmt.Sprint(v)), &st); err != nil {
		return nil, err
	}
	return &st, nil
}
