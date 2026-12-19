package box

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// HostFunc is one function Go offers to a program. Arguments and the result cross as JSON.
type HostFunc func(args []json.RawMessage) (any, error)

// ErrTimeLimit is returned when a program runs past its limit.
var ErrTimeLimit = errors.New("the program reached its time limit")

// Failed is the error of a program whose own expectation did not hold.
type Failed struct{ Message string }

func (f Failed) Error() string { return f.Message }

type hostReply struct {
	Value any    `json:"value,omitempty"`
	Error string `json:"error,omitempty"`
}

// Program runs code written by the agent. It can reach the outside only through host, plus sleep, which
// waits real time. Whatever the program returns is the result.
func (e *Engine) Program(code string, host map[string]HostFunc, limit time.Duration) (json.RawMessage, []string, error) {
	deadline := time.Now().Add(limit)
	e.vm.SetEvalTimeout(limit)
	sleep := func(args []json.RawMessage) (any, error) {
		var ms float64
		if len(args) > 0 {
			json.Unmarshal(args[0], &ms)
		}
		wait := time.Duration(ms) * time.Millisecond
		if left := time.Until(deadline); wait > left {
			time.Sleep(max(left, 0))
			return nil, ErrTimeLimit
		}
		time.Sleep(wait)
		return nil, nil
	}

	timedOut := false
	dispatch := func(name, argsJSON string) string {
		var args []json.RawMessage
		json.Unmarshal([]byte(argsJSON), &args)
		fn, known := host[name]
		if name == "sleep" {
			fn, known = sleep, true
		}
		var reply hostReply
		switch {
		case !known:
			reply.Error = "gru: " + name + " is not available to programs"
		case time.Now().After(deadline):
			reply.Error = ErrTimeLimit.Error()
		default:
			value, err := fn(args)
			if err != nil {
				reply.Error = err.Error()
			}
			reply.Value = value
		}
		if reply.Error == ErrTimeLimit.Error() {
			timedOut = true
		}
		out, _ := json.Marshal(reply)
		return string(out)
	}
	if err := e.vm.RegisterFunc("__host", dispatch, false); err != nil {
		return nil, nil, err
	}

	err := e.call("__program", code)
	if timedOut || time.Now().After(deadline) {
		return nil, nil, ErrTimeLimit
	}
	if err != nil {
		return nil, nil, err
	}
	out, err := e.Outcome()
	switch {
	case err != nil:
		return nil, out.Logs, err
	case out.Error != nil && out.Failed:
		return nil, out.Logs, Failed{*out.Error}
	case out.Error != nil:
		return nil, out.Logs, errors.New(*out.Error)
	case !out.Done:
		return nil, out.Logs, fmt.Errorf("the program is still waiting on something that never finished")
	}
	return out.Out, out.Logs, nil
}
