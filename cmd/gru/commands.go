package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/arpitnath/gru/internal/gate"
	"github.com/arpitnath/gru/internal/journal"
	"github.com/arpitnath/gru/internal/model"
	"github.com/arpitnath/gru/internal/runner"
	"github.com/arpitnath/gru/internal/session"
	"github.com/arpitnath/gru/internal/workspace"
)

// silent ends the command with an exit code after its output has already been printed.
type silent int

func (s silent) Error() string { return "exit " + strconv.Itoa(int(s)) }

type command func(o options, stdin io.Reader, v *view) error

var commands = map[string]command{
	"find": find, "explain": explain, "log": logRecent, "head": head, "body": body, "diff": diff, "state": state,
	"run": runRequests, "send": send, "eval": eval, "reset": reset, "setup": setup,
}

func exchangeID(arg string) (int, error) {
	id, err := strconv.Atoi(strings.TrimPrefix(arg, "r"))
	if err != nil || id <= 0 {
		return 0, model.Problemf(model.Usage, "%q is not an exchange id", arg).WithFix("Ids look like r7. List them with: gru log")
	}
	return id, nil
}

func openJournal(o options, v *view) (*journal.Journal, error) {
	ws, err := workspace.Open(o.dir)
	if err != nil {
		return nil, err
	}
	v.mask = storedSecrets(ws.Root)
	return journal.Open(ws.Root), nil
}

// storedSecrets hides, in exchanges read back later, the values kept in the collection's .env file. A secret
// that exists only in the process environment of an earlier run cannot be known here.
func storedSecrets(root string) func(string) string {
	vault := gate.NewVault()
	for _, value := range gate.LoadDotEnv(filepath.Join(root, ".env")) {
		if len(value) >= 6 {
			vault.Remember(value)
		}
	}
	return vault.Mask
}

func newRunner(o options, needCollection bool) (*runner.Runner, *workspace.Workspace, error) {
	ws, err := workspace.Open(o.dir)
	if err != nil {
		if needCollection {
			return nil, nil, err
		}
		if ws, err = workspace.Detached(o.dir); err != nil {
			return nil, nil, err
		}
	}
	r, err := runner.New(ws, journal.Open(ws.Root), runner.Options{Environment: o.env, Variables: o.variables, Checks: o.checks, Insecure: o.insecure, ExpandRuntime: o.expand, PolicyPath: o.policy, Session: o.session, Fresh: o.fresh})
	return r, ws, err
}

func find(o options, _ io.Reader, v *view) error {
	r, _, err := newRunner(o, true)
	if err != nil {
		return err
	}
	entries, err := r.Map()
	if err != nil {
		return err
	}
	for _, e := range entries {
		line := fmt.Sprintf("%s  %s  %s", e.Path, e.Method, e.URL)
		if len(e.Needs) > 0 {
			line += "  needs: " + strings.Join(e.Needs, ", ")
		}
		if len(e.Sets) > 0 {
			line += "  sets: " + strings.Join(e.Sets, ", ")
		}
		if containsAll(line, o.args) {
			v.line(line)
		}
	}
	return nil
}

func containsAll(line string, words []string) bool {
	line = strings.ToLower(line)
	for _, w := range words {
		if !strings.Contains(line, strings.ToLower(w)) {
			return false
		}
	}
	return true
}

func explain(o options, _ io.Reader, v *view) error {
	if len(o.args) != 1 {
		return model.Problemf(model.Usage, "gru explain needs one request").WithFix("Find one with: gru find")
	}
	r, ws, err := newRunner(o, true)
	if err != nil {
		return err
	}
	v.mask = r.Mask
	sent, report, err := r.Explain(o.args[0])
	if err != nil {
		return err
	}
	v.sent(sent, true)
	v.report(report)
	for _, name := range report.Unresolved {
		if setters := r.SetBy(name); len(setters) > 0 {
			v.linef("%s is set by: %s", name, strings.Join(setters, ", "))
		}
	}
	// What the last good response looked like, so the caller can name the values it wants before sending.
	j := journal.Open(ws.Root)
	if id, ok := j.LastGood(o.args[0], o.env); ok {
		if raw, err := j.Body(id); err == nil {
			if o, isJSON := outline(raw); isJSON {
				v.linef("last response: %s", o)
			}
		}
	}
	return nil
}

func runRequests(o options, _ io.Reader, v *view) error {
	if o.failed {
		j, err := openJournal(o, v)
		if err != nil {
			return err
		}
		for _, l := range j.LastRun() {
			if !l.Passed && l.Path != "send" {
				o.args = append(o.args, l.Path)
				if o.env == "" {
					o.env = l.Environment
				}
			}
		}
		if len(o.args) == 0 {
			v.line("nothing failed in the last call")
			return nil
		}
	}
	if len(o.args) == 0 {
		return model.Problemf(model.Usage, "gru run needs a request or a folder").WithFix("Find one with: gru find")
	}
	r, ws, err := newRunner(o, true)
	if err != nil {
		return err
	}
	var paths []string
	for _, arg := range o.args {
		if ws.IsFolder(arg) {
			under, err := ws.Requests(arg)
			if err != nil {
				return err
			}
			paths = append(paths, under...)
			continue
		}
		paths = append(paths, arg)
	}
	if o.until != nil || o.follow != "" || o.count != "" {
		return repeated(o, r, paths, v)
	}
	results := r.RunAll(paths, o.parallel)
	v.mask, v.parts = r.Mask, o.parts
	v.saved(r)
	return v.results(results, r)
}

func send(o options, stdin io.Reader, v *view) error {
	if len(o.args) != 2 {
		return model.Problemf(model.Usage, "gru send needs a method and a url").WithFix("Example: gru send GET https://example.com/health")
	}
	request := model.Item{Name: "ad hoc", Method: strings.ToUpper(o.args[0]), URL: o.args[1], Auth: model.Auth{Type: "none"}}
	for _, h := range o.headers {
		name, value, ok := strings.Cut(h, ":")
		if !ok {
			return model.Problemf(model.Usage, "-H needs 'name: value', got %q", h)
		}
		request.Headers = append(request.Headers, model.Header{Name: strings.TrimSpace(name), Value: strings.TrimSpace(value)})
	}
	if o.data != "" {
		raw, err := bodyArgument(o.data, stdin)
		if err != nil {
			return err
		}
		request.Body = model.Body{Type: "text", Text: string(raw)}
		if json.Valid(raw) {
			request.Body.Type = "json"
		}
	}
	r, _, err := newRunner(o, false)
	if err != nil {
		return err
	}
	result := r.Send(request)
	v.mask, v.parts = r.Mask, o.parts
	v.saved(r)
	return v.results([]runner.Result{result}, r)
}

func bodyArgument(data string, stdin io.Reader) ([]byte, error) {
	var raw []byte
	var err error
	switch {
	case data == "-":
		raw, err = io.ReadAll(stdin)
	case strings.HasPrefix(data, "@"):
		raw, err = os.ReadFile(data[1:])
	default:
		return []byte(data), nil
	}
	if err != nil {
		return nil, model.Problemf(model.NotFound, "the body could not be read: %v", err)
	}
	return raw, nil
}

func logRecent(o options, _ io.Reader, v *view) error {
	j, err := openJournal(o, v)
	if err != nil {
		return err
	}
	lines, err := j.Recent(20, strings.Join(o.args, " "))
	if err != nil {
		return err
	}
	if len(lines) == 0 {
		v.line("no exchanges recorded")
	}
	for _, l := range lines {
		v.logLine(l)
	}
	return nil
}

func storedExchange(o options, v *view) (*journal.Journal, model.Exchange, error) {
	j, err := openJournal(o, v)
	if err != nil {
		return nil, model.Exchange{}, err
	}
	id := j.LastID()
	if len(o.args) > 0 {
		if id, err = exchangeID(o.args[0]); err != nil {
			return nil, model.Exchange{}, err
		}
	}
	ex, err := j.Exchange(id)
	return j, ex, err
}

func head(o options, _ io.Reader, v *view) error {
	_, ex, err := storedExchange(o, v)
	if err != nil {
		return err
	}
	v.verdict(ex, false)
	for _, h := range ex.Response.Headers {
		v.line(h.Name + ": " + h.Value)
	}
	return nil
}

func body(o options, _ io.Reader, v *view) error {
	j, ex, err := storedExchange(o, v)
	if err != nil {
		return err
	}
	raw, err := j.Body(ex.ID)
	if err != nil {
		return err
	}
	if len(o.parts) == 1 && !v.shapeFirst {
		if raw, err = part(raw, o.parts[0], ex.ID); err != nil {
			return err
		}
		v.body(raw, ex.ID, o.parts[0])
		return nil
	}
	v.parts = o.parts
	v.response(raw, ex.ID)
	return nil
}

func part(raw []byte, path string, id int) ([]byte, error) {
	var value any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&value) != nil {
		return nil, model.Problemf(model.Usage, "r%d is not JSON, so -p cannot be used on it", id)
	}
	value, err := pick(value, path)
	if err != nil {
		return nil, err
	}
	if text, ok := value.(string); ok {
		return []byte(text), nil
	}
	return json.Marshal(value)
}

func diff(o options, _ io.Reader, v *view) error {
	if len(o.args) == 0 || len(o.args) > 2 {
		return model.Problemf(model.Usage, "gru diff needs one or two exchange ids").WithFix("Example: gru diff r7 r9")
	}
	j, err := openJournal(o, v)
	if err != nil {
		return err
	}
	newer, err := exchangeID(o.args[0])
	if err != nil {
		return err
	}
	newEx, err := j.Exchange(newer)
	if err != nil {
		return err
	}
	var older int
	if len(o.args) == 2 {
		if older, err = exchangeID(o.args[1]); err != nil {
			return err
		}
		older, newer = newer, older
		newEx, err = j.Exchange(newer)
		if err != nil {
			return err
		}
	} else {
		good, ok := j.LastGood(newEx.Path, newEx.Environment)
		if !ok || good == newer {
			return model.Problemf(model.NotFound, "no earlier passing exchange of %s to compare r%d with", newEx.Path, newer).
				WithFix("Give a second id: gru diff r%d <id>", newer)
		}
		older = good
	}
	oldEx, err := j.Exchange(older)
	if err != nil {
		return err
	}
	oldBody, _ := j.Body(older)
	newBody, _ := j.Body(newer)
	v.diff(oldEx, newEx, differences(oldBody, newBody))
	return nil
}

func eval(o options, stdin io.Reader, v *view) error {
	if len(o.args) != 1 {
		return model.Problemf(model.Usage, "gru eval needs a file, or - to read the program from standard input")
	}
	code, err := bodyArgument(strings.Replace("@"+o.args[0], "@-", "-", 1), stdin)
	if err != nil {
		return err
	}
	r, _, err := newRunner(o, true)
	if err != nil {
		return err
	}
	result := r.Program(string(code), o.limit)
	v.mask = r.Mask
	v.saved(r)
	return v.program(result)
}

func sessionName(o options) string {
	if o.session != "" {
		return o.session
	}
	return "default"
}

func state(o options, _ io.Reader, v *view) error {
	ws, err := workspace.Open(o.dir)
	if err != nil {
		return err
	}
	v.mask = storedSecrets(ws.Root)
	stored, err := session.Open(ws.Root, sessionName(o)).Load()
	if err != nil {
		v.line(err.Error())
	}
	v.state(sessionName(o), stored, time.Now())
	return nil
}

func reset(o options, _ io.Reader, v *view) error {
	ws, err := workspace.Open(o.dir)
	if err != nil {
		return err
	}
	if err := session.Open(ws.Root, sessionName(o)).Reset(); err != nil {
		return model.Problemf(model.Refused, "the session could not be cleared: %v", err)
	}
	v.linef("session %s cleared", sessionName(o))
	return nil
}

// mostPages stops a --follow that never runs out of pages.
const mostPages = 100

// repeated runs the last request named more than once: until a check holds, or once for each page. The
// requests named before it run once, first.
func repeated(o options, r *runner.Runner, paths []string, v *view) error {
	for _, c := range o.where {
		if !runner.PlainCondition(c) {
			return model.Problemf(model.Usage, "--where can compare a field with eq, neq, gt, gte, lt or lte, got %q", c.Expression+" "+c.Operator+" "+c.Value).
				WithFix("For anything else, write a program: gru eval")
		}
	}
	variable, from, isPair := strings.Cut(o.follow, "=")
	if o.follow != "" && !isPair {
		return model.Problemf(model.Usage, "--follow needs variable=place, got %q", o.follow).WithFix("Example: --follow page=res.body.next")
	}
	last := paths[len(paths)-1]
	results := r.RunAll(paths[:len(paths)-1], o.parallel)
	var notes []string
	var pages []runner.Result
	started := time.Now()
	switch {
	case o.until != nil:
		limit := o.limit
		if !o.limitSet {
			limit = 2 * time.Minute
		}
		res, tries := r.Until(last, *o.until, o.every, limit)
		pages = []runner.Result{res}
		note := fmt.Sprintf("tried %d times over %s", tries, time.Since(started).Round(100*time.Millisecond))
		if !res.Exchange.Passed() {
			note = fmt.Sprintf("still not true after %d tries in %s: %s %s %s", tries, time.Since(started).Round(100*time.Millisecond), o.until.Expression, o.until.Operator, o.until.Value)
		}
		notes = append(notes, note)
	case o.follow != "":
		var problem *model.Problem
		if pages, problem = r.Follow(last, variable, from, mostPages); problem != nil {
			return problem
		}
		notes = append(notes, fmt.Sprintf("%d pages, r%d to r%d", len(pages), pages[0].Exchange.ID, pages[len(pages)-1].Exchange.ID))
	default:
		pages = []runner.Result{r.Run(last)}
	}
	results = append(results, pages...)
	v.mask, v.parts = r.Mask, o.parts
	v.saved(r)

	quiet := false
	if o.count != "" {
		note, problem := counted(o, pages)
		if problem != nil {
			return problem
		}
		notes = append(notes, note)
		// A count is the answer, so pages that all went through are not printed one by one.
		quiet = !slices.ContainsFunc(results, func(res runner.Result) bool { return class(res) != 0 })
	}
	var err error
	if !quiet {
		err = v.results(results, r)
	}
	for _, note := range notes {
		v.line(note)
	}
	return err
}

// counted counts the items of a list across pages, and how many meet the conditions.
func counted(o options, pages []runner.Result) (string, *model.Problem) {
	total, matching := 0, 0
	for _, page := range pages {
		raw, err := part(page.Body, o.count, page.Exchange.ID)
		var items []json.RawMessage
		if err != nil || json.Unmarshal(raw, &items) != nil {
			return "", model.Problemf(model.Usage, "--count needs a list, and %q in r%d is not one", o.count, page.Exchange.ID)
		}
		total += len(items)
		for _, item := range items {
			matches, decided := runner.Matches(item, o.where)
			if !decided {
				return "", model.Problemf(model.Usage, "a --where condition met a value it cannot compare in r%d", page.Exchange.ID).WithFix("Write a program for this: gru eval")
			}
			if matches {
				matching++
			}
		}
	}
	if len(o.where) == 0 {
		return fmt.Sprintf("%d items", total), nil
	}
	var conditions []string
	for _, c := range o.where {
		conditions = append(conditions, strings.TrimSpace(c.Expression+" "+c.Operator+" "+c.Value))
	}
	return fmt.Sprintf("%d of %d items match: %s", matching, total, strings.Join(conditions, ", ")), nil
}
