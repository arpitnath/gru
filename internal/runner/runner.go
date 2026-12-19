// Package runner carries one request through its whole life. It is the only place that knows the order.
package runner

import (
	"context"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/arpitnath/gru/internal/box"
	"github.com/arpitnath/gru/internal/journal"
	"github.com/arpitnath/gru/internal/model"
	"github.com/arpitnath/gru/internal/resolver"
	"github.com/arpitnath/gru/internal/transport"
	"github.com/arpitnath/gru/internal/workspace"
)

type Options struct {
	Environment string
	Variables   map[string]any
	Checks      []model.Assertion
	Insecure    bool
	// ExpandRuntime fills references inside values set while running, as Bruno does.
	ExpandRuntime bool
}

type Runner struct {
	ws          *workspace.Workspace
	journal     *journal.Journal
	client      *transport.Client
	collection  model.Item
	environment model.Item
	envName     string
	runtime     map[string]any
	checks      []model.Assertion
	filling     resolver.Options
	boxStarts   int
}

// Result is one exchange with the parts that are not stored in its record.
type Result struct {
	Exchange    model.Exchange
	Body        []byte
	Logs        []string
	Report      resolver.Report
	SameAs      int
	NotRecorded error
}

func New(ws *workspace.Workspace, j *journal.Journal, opt Options) (*Runner, error) {
	r := &Runner{ws: ws, journal: j, client: transport.New(), envName: opt.Environment, runtime: map[string]any{}, checks: opt.Checks,
		filling: resolver.Options{ExpandRuntime: opt.ExpandRuntime}}
	maps.Copy(r.runtime, opt.Variables)
	if opt.Insecure {
		r.client.Insecure()
	}
	var err error
	if r.collection, err = ws.Collection(); err != nil {
		return nil, err
	}
	if opt.Environment != "" {
		if r.environment, err = ws.Environment(opt.Environment); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// work is one request on its way through the steps.
type work struct {
	request model.Item
	folders []model.Item
	plan    model.Plan
	hidden  model.Plan
	engine  *box.Engine
	dry     bool
	result  Result
}

type step func(*Runner, *work) *model.Problem

var life = []step{merge, startBox, beforeScripts, resolve, send, afterResponse}

// Run runs a saved request by its path in the collection.
func (r *Runner) Run(path string) Result {
	request, folders, err := r.ws.Request(path)
	if err != nil {
		return Result{Exchange: model.Exchange{Path: path, State: model.NotSent, Problem: asProblem(err)}}
	}
	return r.execute(&work{request: request, folders: folders})
}

// Send runs a request that is not in the collection. It takes the same steps as a saved one.
func (r *Runner) Send(request model.Item) Result {
	request.Path, request.Kind = "send", model.RequestItem
	return r.execute(&work{request: request})
}

// Explain builds the request exactly as Run would send it, and sends nothing. Scripts do not run.
func (r *Runner) Explain(path string) (model.Sent, resolver.Report, error) {
	request, folders, err := r.ws.Request(path)
	if err != nil {
		return model.Sent{}, resolver.Report{}, err
	}
	w := &work{request: request, folders: folders, dry: true}
	for _, s := range life {
		if p := s(r, w); p != nil {
			return model.Sent{}, w.result.Report, p
		}
	}
	return w.result.Exchange.Sent, w.result.Report, nil
}

func (r *Runner) execute(w *work) Result {
	ex := &w.result.Exchange
	ex.Path, ex.FileHash, ex.Environment, ex.State = w.request.Path, w.request.Hash, r.envName, model.NotSent
	before := slices.Collect(maps.Keys(r.runtime))

	for _, s := range life {
		if ex.Problem = s(r, w); ex.Problem != nil {
			break
		}
	}
	if w.engine != nil {
		w.engine.Close()
	}
	for name := range r.runtime {
		if !slices.Contains(before, name) {
			ex.Set = append(ex.Set, name)
		}
	}
	slices.Sort(ex.Set)
	w.result.NotRecorded = r.journal.Write(ex, w.result.Body)
	if len(w.result.Body) > 0 && w.result.NotRecorded == nil {
		w.result.SameAs, _ = r.journal.SameBody(ex.Path, ex.Environment, ex.Response.BodyHash, ex.ID)
	}
	return w.result
}

func asProblem(err error) *model.Problem {
	if p, ok := err.(*model.Problem); ok {
		return p
	}
	return model.Problemf(model.Refused, "%v", err)
}

func merge(r *Runner, w *work) *model.Problem {
	if t := w.request.Type; t != "" && t != "http" {
		return model.Problemf(model.Refused, "%s is a %s request, which gru does not support yet", w.request.Path, t)
	}
	w.plan = resolver.Merge(r.collection, w.folders, w.request, r.environment, r.runtime)
	w.plan.Assertions = append(slices.Clone(w.plan.Assertions), r.checks...)
	return nil
}

func startBox(r *Runner, w *work) *model.Problem {
	if w.dry || !w.plan.NeedsBox() {
		return nil
	}
	env := map[string]string{}
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(kv, "=")
		env[name] = value
	}
	engine, err := box.Start(box.Context{
		Vars: w.plan.Scopes, Req: boxRequest(w.plan), ProcessEnv: env,
		EnvName: r.envName, CollectionName: r.collection.Name, Cwd: r.ws.Root,
	})
	if err != nil {
		return model.Problemf(model.Refused, "the script engine did not start: %v", err)
	}
	r.boxStarts++
	w.engine = engine
	return nil
}

func boxRequest(p model.Plan) box.Request {
	req := box.Request{Name: p.Name, Method: p.Method, URL: p.URL, Body: p.Body.Text, BodyType: p.Body.Type, Headers: map[string]string{}}
	for _, h := range p.Headers {
		req.Headers[h.Name] = h.Value
	}
	return req
}

// absorb takes what a script produced: its checks and logs, and the variables it set.
func (r *Runner) absorb(w *work, out box.Outcome) {
	w.result.Logs = out.Logs
	w.result.Exchange.Checks = w.result.Exchange.Checks[:0]
	for _, c := range out.Results {
		w.result.Exchange.Checks = append(w.result.Exchange.Checks, model.Check{Kind: c.Kind, Name: c.Name, OK: c.OK, Found: c.Error})
	}
	if out.Runtime != nil {
		clear(r.runtime)
		maps.Copy(r.runtime, model.Values(out.Runtime))
	}
	maps.Copy(w.plan.Scopes.Environment, model.Values(out.Env))
}

func (r *Runner) scripts(w *work, phase string, codes []string) (box.Outcome, *model.Problem) {
	var out box.Outcome
	for _, code := range codes {
		var err error
		out, err = w.engine.Script(code)
		r.absorb(w, out)
		if err != nil {
			return out, model.Problemf(model.Refused, "%s script error in %s: %v", phase, w.plan.Path, err)
		}
	}
	return out, nil
}

func beforeScripts(r *Runner, w *work) *model.Problem {
	if w.engine == nil || len(w.plan.Before) == 0 {
		return nil
	}
	out, problem := r.scripts(w, "before-request", w.plan.Before)
	if problem != nil {
		return problem
	}
	w.plan.Method, w.plan.URL, w.plan.Body.Text = out.Req.Method, out.Req.URL, out.Req.Body
	w.plan.Headers = w.plan.Headers[:0]
	for _, name := range slices.Sorted(maps.Keys(out.Req.Headers)) {
		w.plan.Headers = append(w.plan.Headers, model.Header{Name: name, Value: out.Req.Headers[name]})
	}
	return nil
}

func resolve(r *Runner, w *work) *model.Problem {
	var problem *model.Problem
	w.hidden, w.result.Report, problem = resolver.Fill(&w.plan, r.filling)
	w.result.Exchange.Unresolved = w.result.Report.Unresolved
	if problem != nil {
		problem.Message = w.plan.Path + ": " + problem.Message
	}
	return problem
}

func send(r *Runner, w *work) *model.Problem {
	ctx, cancel := context.WithTimeout(context.Background(), transport.Timeout(w.plan))
	defer cancel()
	req, _, problem := transport.Build(ctx, w.plan)
	if problem != nil {
		return problem
	}
	ex := &w.result.Exchange
	if shown, shownText, problem := transport.Build(ctx, w.hidden); problem == nil {
		ex.Sent = transport.Describe(shown, shownText, w.hidden)
	}
	if w.dry {
		return nil
	}
	reply, left, problem := r.client.Send(req)
	if problem != nil {
		if left {
			ex.State = model.SentNoReply
		}
		problem.Message = w.plan.Path + ": " + problem.Message
		return problem
	}
	ex.State, ex.Millis = model.Completed, reply.Millis
	ex.Response = model.Response{Status: reply.Status, StatusText: reply.StatusText, Headers: reply.Headers, ContentType: contentType(reply.Headers)}
	w.result.Body = reply.Body
	return nil
}

func contentType(headers []model.Header) string {
	for _, h := range headers {
		if h.Name == "content-type" {
			return h.Value
		}
	}
	return ""
}

func afterResponse(r *Runner, w *work) *model.Problem {
	if w.engine == nil {
		return nil
	}
	ex := w.result.Exchange
	headers := map[string]string{}
	for _, h := range ex.Response.Headers {
		headers[h.Name] = h.Value
	}
	err := w.engine.SetResponse(box.Response{
		Status: ex.Response.Status, StatusText: ex.Response.StatusText, Headers: headers,
		BodyText: string(w.result.Body), ResponseTime: ex.Millis, URL: ex.Sent.URL, Size: len(w.result.Body),
	})
	if err != nil {
		return model.Problemf(model.Refused, "the script engine failed: %v", err)
	}
	if _, problem := r.scripts(w, "after-response", w.plan.After); problem != nil {
		return problem
	}
	for _, a := range w.plan.Assertions {
		if a.Disabled {
			continue
		}
		if err := w.engine.Assert(a.Expression, a.Operator, a.Value); err != nil {
			return model.Problemf(model.Refused, "assertion error in %s: %v", w.plan.Path, err)
		}
	}
	if _, problem := r.scripts(w, "tests", w.plan.Tests); problem != nil {
		return problem
	}
	out, err := w.engine.Outcome()
	if err != nil {
		return model.Problemf(model.Refused, "the script engine failed: %v", err)
	}
	r.absorb(w, out)
	return nil
}
