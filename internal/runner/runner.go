// Package runner carries one request through its whole life. It is the only place that knows the order.
package runner

import (
	"context"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/arpitnath/gru/internal/box"
	"github.com/arpitnath/gru/internal/gate"
	"github.com/arpitnath/gru/internal/journal"
	"github.com/arpitnath/gru/internal/model"
	"github.com/arpitnath/gru/internal/resolver"
	"github.com/arpitnath/gru/internal/session"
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
	// PolicyPath is the human-owned policy file. Empty means there is none.
	PolicyPath string
	// Session names the stored state to use. Empty means the collection's default one.
	Session string
	// Fresh ignores what is stored, for this call.
	Fresh bool
}

type Runner struct {
	ws          *workspace.Workspace
	journal     *journal.Journal
	client      *transport.Client
	gate        *gate.Gate
	vault       *gate.Vault
	collection  model.Item
	environment model.Item
	envName     string
	runtime     map[string]any
	checks      []model.Assertion
	filling     resolver.Options
	boxStarts   int
	// spare is an engine a finished request left behind, ready for the next one.
	spare *box.Engine

	store   *session.Store
	loaded  map[string]any
	overlay map[string]any
	tokens  map[string]session.Token
	changes session.Changes
	// Warning is something about the session the caller should be told, such as a damaged file set aside.
	Warning string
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
	vault := gate.NewVault(gate.Environment{}, gate.LoadDotEnv(filepath.Join(ws.Root, ".env")))
	g := gate.New(opt.PolicyPath, vault)
	r := &Runner{ws: ws, journal: j, client: transport.New(g), gate: g, vault: vault,
		envName: opt.Environment, runtime: map[string]any{}, checks: opt.Checks,
		filling: resolver.Options{ExpandRuntime: opt.ExpandRuntime, Secret: vault.Value, Remember: vault.Remember}}
	r.open(opt)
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

// adHocPath is the path recorded for a request that is not in the collection.
const adHocPath = "send"

// work is one request on its way through the steps.
type work struct {
	request model.Item
	folders []model.Item
	plan    model.Plan
	hidden  model.Plan
	home    string
	engine  *box.Engine
	dry     bool
	result  Result
	// libraries is whether this request's scripts use a library, whose state they could change.
	libraries bool
}

type step func(*Runner, *work) *model.Problem

// life is the steps of one request, in order. A script may make a request of its own, which goes through the
// same steps, so this is a function and not a variable that would refer to itself.
func life() []step {
	return []step{merge, startBox, beforeScripts, resolve, pass, authorize, send, afterResponse}
}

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
	request.Path, request.Kind = adHocPath, model.RequestItem
	return r.execute(&work{request: request})
}

// Explain builds the request exactly as Run would send it, and sends nothing. Scripts do not run.
func (r *Runner) Explain(path string) (model.Sent, resolver.Report, error) {
	request, folders, err := r.ws.Request(path)
	if err != nil {
		return model.Sent{}, resolver.Report{}, err
	}
	w := &work{request: request, folders: folders, dry: true}
	for _, s := range life() {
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
	noted := len(r.changes.Created)

	for _, s := range life() {
		if ex.Problem = s(r, w); ex.Problem != nil {
			break
		}
	}
	if ex.Problem != nil && ex.Problem.Class == model.BlockedByGate {
		ex.State = model.Blocked
	}
	r.giveBack(w, ex.Problem)
	for name := range r.runtime {
		if !slices.Contains(before, name) {
			ex.Set = append(ex.Set, name)
		}
	}
	slices.Sort(ex.Set)
	w.result.NotRecorded = r.journal.Write(ex, w.result.Body)
	for i := noted; i < len(r.changes.Created); i++ {
		r.changes.Created[i].Exchange = ex.ID
	}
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
	maps.Copy(w.plan.Scopes.Environment, r.overlay)
	w.plan.Assertions = append(slices.Clone(w.plan.Assertions), r.checks...)
	if w.request.Path != adHocPath {
		w.home = resolver.Home(w.plan)
	}
	return nil
}

// usesDynamic reports whether the request has a {{$dynamic}} variable anywhere.
func usesDynamic(plan *model.Plan) bool {
	for _, field := range resolver.Fields(plan) {
		if strings.Contains(*field, "{{$") {
			return true
		}
	}
	return false
}

// needsEngine reports whether a request has anything only the script engine can do: a script, a dynamic
// variable, or an assertion that is more than a plain comparison.
func needsEngine(plan *model.Plan) bool {
	if len(plan.Before)+len(plan.After)+len(plan.Tests) > 0 || usesDynamic(plan) {
		return true
	}
	return slices.ContainsFunc(plan.Assertions, func(a model.Assertion) bool { return !a.Disabled && !looksPlain(a) })
}

func startBox(r *Runner, w *work) *model.Problem {
	if w.dry || !needsEngine(&w.plan) {
		return nil
	}
	return startEngine(r, w)
}

func startEngine(r *Runner, w *work) *model.Problem {
	dynamic := usesDynamic(&w.plan)
	scripts := slices.Concat(w.plan.Before, w.plan.After, w.plan.Tests)
	ctx := box.Context{
		Vars: r.asScriptsSee(w.plan.Scopes), Req: boxRequest(w.plan), ProcessEnv: r.processEnvironment(),
		EnvName: r.envName, CollectionName: r.collection.Name, Cwd: r.ws.Root,
	}
	parts := box.Parts{Libs: box.UsesLibraries(scripts...), Dynamic: dynamic}
	w.libraries = parts.Libs
	// The spare is taken, not shared: a request that a script makes while this one runs finds none and
	// starts its own engine.
	if engine := r.spare; engine != nil {
		r.spare = nil
		if err := engine.Reuse(ctx, parts); err == nil {
			w.engine = engine
			return nil
		}
		engine.Close()
	}
	engine, err := box.Start(ctx, parts, map[string]box.HostFunc{"send": r.hostSend(nil)})
	if err != nil {
		return model.Problemf(model.Refused, "the script engine did not start: %v", err)
	}
	r.boxStarts++
	w.engine = engine
	return nil
}

// giveBack keeps a request's engine for the next request, but only when nothing can pass through it: the
// request went through, its scripts used no library, and they left every shared object as it was.
func (r *Runner) giveBack(w *work, problem *model.Problem) {
	engine := w.engine
	switch {
	case engine == nil:
	case problem == nil && r.spare == nil && !w.libraries && engine.Clean():
		r.spare = engine
	default:
		engine.Close()
	}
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
	w.result.Logs = w.result.Logs[:0]
	for _, l := range out.Logs {
		w.result.Logs = append(w.result.Logs, r.vault.Mask(l))
	}
	w.result.Exchange.Checks = w.result.Exchange.Checks[:0]
	for _, c := range out.Results {
		w.result.Exchange.Checks = append(w.result.Exchange.Checks, model.Check{Kind: c.Kind, Name: c.Name, OK: c.OK, Found: r.vault.Mask(c.Error)})
	}
	if out.Runtime != nil {
		clear(r.runtime)
		maps.Copy(r.runtime, model.Values(out.Runtime))
	}
	for name, value := range model.Values(out.Env) {
		if w.plan.Scopes.Secret[name] || reflect.DeepEqual(w.plan.Scopes.Environment[name], value) {
			continue
		}
		w.plan.Scopes.Environment[name] = value
		r.overlay[name] = value
		r.changed(name, value)
	}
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
	filling := r.filling
	var later []string
	switch {
	case w.engine != nil:
		filling.Dynamic = w.engine.Dynamic
	case w.dry:
		filling.Dynamic = func(name string) (string, bool) {
			if !slices.Contains(later, "$"+name) {
				later = append(later, "$"+name)
			}
			return asWritten(name)
		}
	}
	w.hidden, w.result.Report, problem = resolver.Fill(&w.plan, filling)
	w.result.Report.Later = later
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
	secret := secretHeaders(w.plan, w.hidden)
	reply, left, problem := r.client.Send(req, r.envName, secret)
	if again, challenged := transport.Answer(req, reply, w.plan.Auth); problem == nil && challenged {
		reply, left, problem = r.client.Send(again, r.envName, append(secret, "Authorization"))
	}
	if problem != nil && problem.Class == model.BlockedByGate {
		ex.Gate = &model.Decision{Rule: strings.TrimPrefix(problem.Message, "blocked: "), Fix: problem.Fix}
	}
	if problem != nil {
		if left {
			ex.State = model.SentNoReply
		}
		problem.Message = w.plan.Path + ": " + problem.Message
		return problem
	}
	ex.State, ex.Millis = model.Completed, reply.Millis
	r.keep(req, reply, ex)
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
	if w.dry {
		return nil
	}
	ex := w.result.Exchange
	if w.engine == nil {
		// Plain comparisons are decided here. If one turns out not to be plain after all, for example
		// because the value it reads is a list, the engine is started now and decides them all.
		checks, decided := plainChecks(w.plan.Assertions, received{ex.Response.Status, ex.Millis, ex.Response.Headers, w.result.Body})
		if decided {
			for i := range checks {
				checks[i].Found = r.vault.Mask(checks[i].Found)
			}
			w.result.Exchange.Checks = checks
			return nil
		}
		if problem := startEngine(r, w); problem != nil {
			return problem
		}
	}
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
	var assertions []box.Assertion
	for _, a := range w.plan.Assertions {
		assertions = append(assertions, box.Assertion{Name: a.Expression, Value: strings.TrimSpace(a.Operator + " " + a.Value), Enabled: !a.Disabled})
	}
	if len(assertions) > 0 {
		if err := w.engine.Assert(assertions); err != nil {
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

// Mask hides every secret this run has used. Anything shown to the caller goes through it.
func (r *Runner) Mask(text string) string { return r.vault.Mask(text) }

// asScriptsSee is the variable scopes with each secret replaced by its handle, unless a human has marked
// that secret readable by scripts.
func (r *Runner) asScriptsSee(scopes model.Scopes) model.Scopes {
	shown := model.Scopes{Runtime: scopes.Runtime, Secret: scopes.Secret}
	for _, layer := range []struct{ from, to *map[string]any }{
		{&scopes.Collection, &shown.Collection}, {&scopes.Environment, &shown.Environment},
		{&scopes.Folder, &shown.Folder}, {&scopes.Request, &shown.Request},
	} {
		*layer.to = maps.Clone(*layer.from)
		for name := range *layer.to {
			if !scopes.Secret[name] {
				continue
			}
			if r.gate.Readable(name) {
				(*layer.to)[name] = r.secretValue(scopes, name)
			} else {
				(*layer.to)[name] = gate.Handle(name)
			}
		}
	}
	return shown
}

// processEnvironment is the process environment as scripts see it: every value is a handle.
func (r *Runner) processEnvironment() map[string]string {
	env := map[string]string{}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		env[name] = gate.Handle(processPrefix + name)
	}
	return env
}

const processPrefix = "process.env."

func (r *Runner) secretValue(scopes model.Scopes, name string) string {
	if env, ok := strings.CutPrefix(name, processPrefix); ok {
		value := os.Getenv(env)
		r.vault.Remember(value)
		return value
	}
	for _, layer := range []map[string]any{scopes.Request, scopes.Folder, scopes.Environment, scopes.Collection} {
		if value, ok := layer[name].(string); ok && value != "" && len(gate.Handles(value)) == 0 {
			r.vault.Remember(value)
			return value
		}
	}
	value, _ := r.vault.Value(name)
	return value
}

// pass puts the request to the Gate. Only when it is allowed do handles become real values.
func pass(r *Runner, w *work) *model.Problem {
	secrets := w.result.Report.Secrets
	if w.plan.Auth.Type == "oauth2" {
		secrets = append(slices.Clone(secrets), accessTokenName)
	}
	home := w.home
	if w.request.Path == adHocPath {
		home = r.homeOfOneOff(&w.plan, secrets)
	}
	decision := r.release(&w.plan, &w.hidden, secrets, home)
	w.result.Exchange.Gate = &decision
	return blocked(decision)
}

// asWritten leaves a dynamic variable in place, for when nothing is sent.
func asWritten(name string) (string, bool) { return "{{$" + name + "}}", true }

func secretsIn(plan *model.Plan, known []string) []string {
	names := slices.Clone(known)
	for _, field := range resolver.Fields(plan) {
		for _, name := range gate.Handles(*field) {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	return names
}

// homeOfOneOff gives a request that is not in the collection a home, and so the use of secrets, only when
// every secret it carries is one the collection's own requests already send to that same host.
func (r *Runner) homeOfOneOff(plan *model.Plan, known []string) string {
	secrets := secretsIn(plan, known)
	target, err := url.Parse(plan.URL)
	if len(secrets) == 0 || err != nil {
		return ""
	}
	sentTo := r.sentTo()
	for _, name := range secrets {
		if !slices.Contains(sentTo[name], target.Host) {
			return ""
		}
	}
	return target.Host
}

// sentTo is, for each secret, the hosts the saved requests send it to, worked out from the files alone.
func (r *Runner) sentTo() map[string][]string {
	hosts := map[string][]string{}
	paths, _ := r.ws.Requests("")
	filling := r.filling
	filling.Dynamic = asWritten
	for _, path := range paths {
		request, folders, err := r.ws.Request(path)
		if err != nil {
			continue
		}
		w := &work{request: request, folders: folders}
		if merge(r, w) != nil || w.home == "" {
			continue
		}
		_, report, _ := resolver.Fill(&w.plan, filling)
		for _, name := range secretsIn(&w.plan, report.Secrets) {
			if !slices.Contains(hosts[name], w.home) {
				hosts[name] = append(hosts[name], w.home)
			}
		}
	}
	return hosts
}

func blocked(d model.Decision) *model.Problem {
	if d.Allowed {
		return nil
	}
	return &model.Problem{Class: model.BlockedByGate, Message: "blocked: " + d.Rule, Fix: d.Fix}
}

// release puts a filled plan to the Gate and, when it is allowed, swaps each handle for its secret.
// secrets are the names already known to be in the plan; hidden is the copy that is shown.
func (r *Runner) release(plan, hidden *model.Plan, secrets []string, home string) model.Decision {
	secrets = secretsIn(plan, secrets)
	decision := r.gate.Check(gate.Request{Method: plan.Method, URL: plan.URL, Environment: r.envName, Secrets: secrets, Home: home})
	if !decision.Allowed {
		return decision
	}
	shown := resolver.Fields(hidden)
	for i, field := range resolver.Fields(plan) {
		*shown[i] = gate.Redeem(*shown[i], func(string) string { return "***" })
		*field = gate.Redeem(*field, func(name string) string { return r.secretValue(plan.Scopes, name) })
	}
	return decision
}

// secretHeaders are the headers whose value holds a secret: the ones that differ once secrets are hidden.
func secretHeaders(plan, hidden model.Plan) []string {
	var names []string
	for i, h := range plan.Headers {
		if i < len(hidden.Headers) && hidden.Headers[i].Value != h.Value {
			names = append(names, h.Name)
		}
	}
	if plan.Auth.Type == "apikey" {
		names = append(names, plan.Auth.Key)
	}
	return names
}
