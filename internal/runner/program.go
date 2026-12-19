package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/arpitnath/gru/internal/box"
	"github.com/arpitnath/gru/internal/model"
)

// ProgramResult is what a program returned and the exchanges it made on the way.
type ProgramResult struct {
	Value     json.RawMessage
	Exchanges []int
	Logs      []string
	Problem   *model.Problem
}

// seen is one exchange as a program sees it.
type seen struct {
	ID         string            `json:"id"`
	State      model.State       `json:"state"`
	Status     int               `json:"status"`
	StatusText string            `json:"statusText"`
	Headers    map[string]string `json:"headers"`
	BodyText   string            `json:"bodyText"`
	Millis     int64             `json:"ms"`
	Passed     bool              `json:"passed"`
	Checks     []model.Check     `json:"checks"`
}

func see(ex model.Exchange, body []byte) seen {
	s := seen{
		ID: "r" + strconv.Itoa(ex.ID), State: ex.State, Status: ex.Response.Status, StatusText: ex.Response.StatusText,
		Headers: map[string]string{}, BodyText: string(body), Millis: ex.Millis, Passed: ex.Passed(), Checks: ex.Checks,
	}
	for _, h := range ex.Response.Headers {
		s.Headers[h.Name] = h.Value
	}
	return s
}

// Program runs code the agent wrote. Each request it makes takes the same steps as a typed one and is recorded.
func (r *Runner) Program(code string, limit time.Duration) ProgramResult {
	var result ProgramResult
	var blocked *model.Problem
	finished := func(res Result) (any, error) {
		ex := res.Exchange
		if ex.ID != 0 {
			result.Exchanges = append(result.Exchanges, ex.ID)
		}
		if ex.State == model.Blocked {
			blocked = ex.Problem
		}
		if ex.State != model.Completed {
			return nil, ex.Problem
		}
		return see(ex, res.Body), nil
	}
	host := map[string]box.HostFunc{
		"run": func(args []json.RawMessage) (any, error) {
			var path string
			var variables map[string]json.RawMessage
			if err := decode(args, &path, &variables); err != nil {
				return nil, err
			}
			for name, value := range model.Values(variables) {
				r.runtime[name] = value
			}
			return finished(r.Run(path))
		},
		"send": r.hostSend(finished),
		"exchange": func(args []json.RawMessage) (any, error) {
			var id string
			if err := decode(args, &id); err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(strings.TrimPrefix(id, "r"))
			if err != nil {
				return nil, fmt.Errorf("%q is not an exchange id", id)
			}
			ex, err := r.journal.Exchange(n)
			if err != nil {
				return nil, err
			}
			body, err := r.journal.Body(n)
			return see(ex, body), err
		},
	}

	engine, err := box.Start(box.Context{Vars: model.Scopes{Runtime: map[string]any{}, Environment: map[string]any{}}, Req: box.Request{Headers: map[string]string{}}}, box.Parts{}, host)
	if err != nil {
		result.Problem = model.Problemf(model.Refused, "the script engine did not start: %v", err)
		return result
	}
	defer engine.Close()
	r.boxStarts++

	var failed box.Failed
	result.Value, result.Logs, err = engine.Program(code, limit)
	for i, l := range result.Logs {
		result.Logs[i] = r.vault.Mask(l)
	}
	switch {
	case errors.Is(err, box.ErrTimeLimit):
		result.Problem = model.Problemf(model.Refused, "the program reached its time limit of %v and was stopped", limit)
	case errors.As(err, &failed):
		result.Problem = model.Problemf(model.Failed, "program failed: %s", failed.Message)
	case err != nil && blocked != nil && strings.Contains(err.Error(), blocked.Message):
		result.Problem = blocked
	case err != nil:
		result.Problem = model.Problemf(model.Refused, "program error: %v", err)
	}
	return result
}

func decode(args []json.RawMessage, into ...any) error {
	for i, target := range into {
		if i >= len(args) {
			return nil
		}
		if err := json.Unmarshal(args[i], target); err != nil {
			return fmt.Errorf("argument %d is not what was expected: %v", i+1, err)
		}
	}
	return nil
}

// adHoc is a request that is not in the collection. A body that is not text is sent as JSON.
func adHoc(method, url string, headers map[string]string, body json.RawMessage) model.Item {
	item := model.Item{Name: "ad hoc", Method: strings.ToUpper(method), URL: url, Auth: model.Auth{Type: "none"}}
	for name, value := range headers {
		item.Headers = append(item.Headers, model.Header{Name: name, Value: value})
	}
	var text string
	switch {
	case len(body) == 0 || string(body) == "null":
	case json.Unmarshal(body, &text) == nil:
		item.Body = model.Body{Type: "text", Text: text}
		if json.Valid([]byte(text)) {
			item.Body.Type = "json"
		}
	default:
		item.Body = model.Body{Type: "json", Text: string(body)}
	}
	return item
}

// hostSend is the function behind send() in a program and bru.sendRequest in a script: an ad hoc request
// that takes the same steps as any other, so the Gate sees it and it is recorded.
func (r *Runner) hostSend(finished func(Result) (any, error)) box.HostFunc {
	if finished == nil {
		finished = func(res Result) (any, error) {
			if res.Exchange.State != model.Completed {
				return nil, res.Exchange.Problem
			}
			return see(res.Exchange, res.Body), nil
		}
	}
	return func(args []json.RawMessage) (any, error) {
		var method, url string
		var options struct {
			Headers map[string]string `json:"headers"`
			Body    json.RawMessage   `json:"body"`
		}
		if err := decode(args, &method, &url, &options); err != nil {
			return nil, err
		}
		return finished(r.Send(adHoc(method, url, options.Headers, options.Body)))
	}
}
