package box

import (
	"encoding/json"
	"errors"
	"time"
)

// Failed is the error of a program whose own expectation did not hold.
type Failed struct{ Message string }

func (f Failed) Error() string { return f.Message }

// Program runs code written by the agent. It can reach the outside only through the engine's host table.
// Whatever the program returns is the result.
func (e *Engine) Program(code string, limit time.Duration) (json.RawMessage, []string, error) {
	e.arm(limit)
	err := e.call("__program", code)
	if e.timedOut || time.Now().After(e.deadline) {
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
		return nil, out.Logs, errors.New("the program is still waiting on something that never finished")
	}
	return out.Out, out.Logs, nil
}
