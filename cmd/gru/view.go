package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/arpitnath/gru/internal/journal"
	"github.com/arpitnath/gru/internal/model"
	"github.com/arpitnath/gru/internal/resolver"
	"github.com/arpitnath/gru/internal/runner"
	"github.com/arpitnath/gru/internal/session"
)

const (
	invocationBudget = 8000
	noteReserve      = 200
	briefBody        = 300
)

// view is the only code that writes to the caller. One invocation never prints more than invocationBudget
// bytes; what does not fit is counted and reported in a closing note.
type view struct {
	out     io.Writer
	err     io.Writer
	max     int
	left    int
	dropped int
	json    bool
	// shapeFirst prints a response as its outline and never its text; values are printed only for the
	// paths in parts. Outside shapeFirst, parts are printed in place of the body.
	shapeFirst bool
	parts      []string
	// flat prints every failure of a long run on its own, without grouping by cause.
	flat bool
	// mask hides secrets. Every line printed goes through it.
	mask func(string) string
}

func (v *view) line(text string) {
	if v.mask != nil {
		text = v.mask(text)
	}
	text += "\n"
	if len(text) > v.left-noteReserve {
		v.dropped++
		return
	}
	v.left -= len(text)
	io.WriteString(v.out, text)
}

func (v *view) linef(format string, args ...any) { v.line(fmt.Sprintf(format, args...)) }

func (v *view) close() {
	if v.dropped > 0 {
		fmt.Fprintf(v.out, "… %d more lines not shown: one call prints at most %d bytes. Everything is stored: gru log, gru head <id>, gru body <id>\n", v.dropped, invocationBudget)
	}
}

func size(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%dB", n)
	}
	return fmt.Sprintf("%.1fKB", float64(n)/1024)
}

func kind(contentType string) string {
	if i := strings.IndexAny(contentType, "; "); i >= 0 {
		contentType = contentType[:i]
	}
	if i := strings.LastIndexAny(contentType, "/+"); i >= 0 {
		contentType = contentType[i+1:]
	}
	return contentType
}

func (v *view) verdict(ex model.Exchange, withPath bool) {
	head := fmt.Sprintf("%d %s %dms %s %s r%d", ex.Response.Status, ex.Response.StatusText, ex.Millis, kind(ex.Response.ContentType), size(ex.Response.Size), ex.ID)
	if ex.State != model.Completed {
		head = fmt.Sprintf("%s r%d", ex.State, ex.ID)
	}
	if withPath {
		head = ex.Path + "  " + head
	}
	v.line(head)
}

// body prints a body inside the budget: whole when small, as its shape when it is large JSON, otherwise its
// start. Whenever something is left out, the next line says where the rest is and how to get it.
func (v *view) body(raw []byte, id int, part string) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return
	}
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		v.linef("body is not text: %s, stored at .gru/journal/r/%06d.body", size(len(raw)), id)
		return
	}
	limit := min(v.max, v.left-2*noteReserve)
	if len(raw) <= limit {
		v.line(string(raw))
		return
	}
	if outline, ok := shape(raw); ok && len(outline) <= limit {
		v.line(outline)
	} else if limit > 0 {
		cut := limit
		for cut > 0 && !utf8.RuneStart(raw[cut]) {
			cut--
		}
		v.line(string(raw[:cut]))
		v.linef("… cut at %d of %d bytes", cut, len(raw))
	}
	example := "items[0]"
	if part != "" {
		example = part + "[0]"
	}
	v.linef("full: .gru/journal/r/%06d.body · part: gru body r%d -p '%s' · more: --max <bytes>", id, id, example)
}

// response prints what the caller asked to see of a body: the values it named, or the body, or in
// shape-first only its outline.
func (v *view) response(raw []byte, id int) {
	switch {
	case len(v.parts) > 0:
		for _, path := range v.parts {
			value, err := part(raw, path, id)
			if err != nil {
				v.linef("%s: %v", path, err)
				continue
			}
			text := string(value)
			if len(text) > v.max {
				text = strings.ToValidUTF8(text[:v.max], "") + " …"
			}
			v.linef("%s = %s", path, text)
		}
	case v.shapeFirst:
		v.outline(raw, id)
	default:
		v.body(raw, id, "")
	}
}

// outline prints what can be said about a body without repeating any of its text.
func (v *view) outline(raw []byte, id int) {
	switch o, isJSON := outline(raw); {
	case len(raw) == 0:
		return
	case !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0:
		v.linef("body is not text: %s, stored at .gru/journal/r/%06d.body", size(len(raw)), id)
		return
	case isJSON:
		v.line(o)
	default:
		v.linef("text, %s, %d lines", size(len(raw)), bytes.Count(raw, []byte("\n")))
	}
	v.linef("values: add -p <path> to the call, or gru body r%d -p <path>", id)
}

func (v *view) sent(s model.Sent, withBody bool) {
	v.line(s.Method + " " + s.URL)
	for _, h := range s.Headers {
		v.line("  " + h.Name + ": " + h.Value)
	}
	if withBody && s.Body != "" {
		v.line("")
		v.line(s.Body)
	}
}

// result prints one exchange. brief keeps its body short, for a failure listed among many.
func (v *view) result(res runner.Result, withPath, brief bool) {
	for _, l := range res.Logs {
		fmt.Fprintln(v.err, "log:", l)
	}
	ex := res.Exchange
	if ex.ID == 0 && ex.Problem != nil {
		v.line(ex.Problem.Error())
		return
	}
	v.verdict(ex, withPath)
	if res.SameAs != 0 && len(v.parts) == 0 {
		v.linef("body: same as r%d", res.SameAs)
	} else {
		full := v.max
		if brief {
			v.max = min(v.max, briefBody)
		}
		v.response(res.Body, ex.ID)
		v.max = full
	}
	passed := 0
	for _, c := range ex.Checks {
		if c.OK {
			passed++
		}
	}
	if len(ex.Checks) > 0 {
		v.linef("checks %d/%d", passed, len(ex.Checks))
	}
	for _, c := range ex.Checks {
		if !c.OK {
			v.linef("FAIL %s %s (%s)", c.Kind, c.Name, c.Found)
		}
	}
	if ex.Problem != nil {
		v.line(ex.Problem.Error())
	}
	if ex.State == model.Completed && (!ex.Passed() || ex.Response.Status >= 400) {
		v.line("sent: " + ex.Sent.Method + " " + ex.Sent.URL)
		for _, h := range ex.Sent.Headers {
			v.line("  " + h.Name + ": " + h.Value)
		}
	}
	v.report(res.Report)
	if res.NotRecorded != nil {
		v.linef("not recorded: %v", res.NotRecorded)
	}
}

// report says what filling in the variables left as it was, so nothing about the request sent is hidden.
func (v *view) report(r resolver.Report) {
	if len(r.Unresolved) > 0 {
		v.linef("unresolved, sent as written: %s", strings.Join(r.Unresolved, ", "))
	}
	if len(r.Later) > 0 {
		v.linef("filled when the request is sent: %s", strings.Join(r.Later, ", "))
	}
	if len(r.LeftAlone) > 0 {
		v.linef("not expanded, set while running: %s (--expand-runtime fills them, as Bruno does)", strings.Join(r.LeftAlone, ", "))
	}
}

// class is the exit code one result calls for.
func class(res runner.Result) int {
	switch ex := res.Exchange; {
	case ex.Problem != nil:
		return int(ex.Problem.Class)
	case !ex.Passed():
		return int(model.Failed)
	}
	return 0
}

// results prints the verdict first. A single result is printed in full; a flow of up to three shows each
// one; a longer flow shows its failures by cause, with the first failure of each cause in full.
func (v *view) results(all []runner.Result, r *runner.Runner) error {
	worst, failed := 0, 0
	for _, res := range all {
		c := class(res)
		worst = max(worst, c)
		if c != 0 {
			failed++
		}
	}
	switch {
	case v.json:
		v.machine(all, worst)
	case len(all) > 3 && failed > 0 && !v.flat:
		v.triage(all, r.Triage(all), failed)
	default:
		if len(all) > 1 {
			v.linef("%d run, %d ok, %d failed", len(all), len(all)-failed, failed)
		}
		for _, res := range all {
			if len(all) <= 3 || class(res) != 0 {
				v.result(res, len(all) > 1, len(all) > 3)
			}
		}
	}
	if worst != 0 {
		return silent(worst)
	}
	return nil
}

func some(paths []string) string {
	const most = 4
	if len(paths) <= most {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(paths[:most], ", "), len(paths)-most)
}

func (v *view) triage(all []runner.Result, t runner.Triage, failed int) {
	plural := "s"
	if len(t.Causes) == 1 {
		plural = ""
	}
	v.linef("%d run, %d ok, %d failed, %d cause%s", len(all), len(all)-failed, failed, len(t.Causes), plural)
	for _, c := range t.Causes {
		v.linef("%d × %s: %s", len(c.Paths), c.What, some(c.Paths))
	}
	for _, d := range t.Downstream {
		v.linef("%s failed only for want of %s, which %s sets", d.Path, d.Needed, d.From)
	}
	if len(t.New) > 0 {
		v.linef("passed last time: %s", some(t.New))
	}
	for _, c := range t.Causes {
		at := slices.IndexFunc(all, func(res runner.Result) bool { return res.Exchange.ID == c.First && res.Exchange.Path == c.Paths[0] })
		v.result(all[at], true, true)
	}
	if failed > len(t.Causes) {
		v.line("one failure per cause is shown. The others: gru log, then gru head <id>")
	}
}

type machineExchange struct {
	ID      string         `json:"id"`
	Path    string         `json:"path"`
	State   model.State    `json:"state"`
	Status  int            `json:"status"`
	Millis  int64          `json:"ms"`
	Size    int            `json:"size"`
	Type    string         `json:"content_type"`
	Passed  bool           `json:"passed"`
	SameAs  string         `json:"same_as,omitempty"`
	Checks  []model.Check  `json:"checks"`
	Set     []string       `json:"variables_set"`
	Problem *model.Problem `json:"problem,omitempty"`
}

// machine prints the result for a program to read. Its fields are frozen: add, never rename or remove.
func (v *view) machine(all []runner.Result, exit int) {
	out := struct {
		OK        bool              `json:"ok"`
		Exit      int               `json:"exit"`
		Exchanges []machineExchange `json:"exchanges"`
	}{OK: exit == 0, Exit: exit, Exchanges: []machineExchange{}}
	for _, res := range all {
		ex := res.Exchange
		m := machineExchange{
			ID: fmt.Sprintf("r%d", ex.ID), Path: ex.Path, State: ex.State, Status: ex.Response.Status, Millis: ex.Millis,
			Size: ex.Response.Size, Type: ex.Response.ContentType, Passed: ex.Passed(), Checks: ex.Checks, Set: ex.Set, Problem: ex.Problem,
		}
		if m.Checks == nil {
			m.Checks = []model.Check{}
		}
		if m.Set == nil {
			m.Set = []string{}
		}
		if res.SameAs != 0 {
			m.SameAs = fmt.Sprintf("r%d", res.SameAs)
		}
		out.Exchanges = append(out.Exchanges, m)
	}
	encoded, _ := json.Marshal(out)
	text := string(encoded)
	if v.mask != nil {
		text = v.mask(text)
	}
	fmt.Fprintln(v.out, text)
}

func (v *view) logLine(l journal.Line) {
	state := "ok"
	switch {
	case l.State != model.Completed:
		state = string(l.State)
	case !l.Passed:
		state = "FAIL"
	}
	v.linef("r%d  %d  %s %s  %dms  %s  %s  %s", l.ID, l.Status, l.Method, l.Path, l.Millis, size(l.Size), l.Environment, state)
}

func (v *view) diff(older, newer model.Exchange, lines []string) {
	v.linef("r%d → r%d  %s", older.ID, newer.ID, newer.Path)
	if older.Response.Status != newer.Response.Status {
		v.linef("~ status: %d → %d", older.Response.Status, newer.Response.Status)
	}
	if len(lines) == 0 {
		v.line("body: same")
		return
	}
	const most = 20
	for _, l := range lines[:min(len(lines), most)] {
		v.line(l)
	}
	if len(lines) > most {
		v.linef("… %d more differences; see both with: gru body r%d and gru body r%d", len(lines)-most, older.ID, newer.ID)
	}
}

// program prints what a program returned, then the exchanges it made, so each can be looked at later.
func (v *view) program(res runner.ProgramResult) error {
	for _, l := range res.Logs {
		fmt.Fprintln(v.err, "log:", l)
	}
	if res.Problem != nil {
		v.line(res.Problem.Error())
	} else {
		last := 0
		if len(res.Exchanges) > 0 {
			last = res.Exchanges[len(res.Exchanges)-1]
		}
		v.body(res.Value, last, "")
	}
	switch n := len(res.Exchanges); {
	case n == 1:
		v.linef("calls: 1 (r%d)", res.Exchanges[0])
	case n > 1:
		v.linef("calls: %d (r%d to r%d)", n, res.Exchanges[0], res.Exchanges[n-1])
	}
	if res.Problem != nil {
		return silent(res.Problem.Class)
	}
	return nil
}

// saved closes the run's session and says so if it could not be kept, or if a damaged one was set aside.
// It is called before the results are printed so the notes are never the lines that get dropped.
func (v *view) saved(r *runner.Runner) {
	if r.Warning != "" {
		v.line("session: " + r.Warning)
	}
	if err := r.Close(); err != nil {
		v.linef("session not saved, so the next call will not see this one's variables and cookies: %v", err)
	}
}

var secretLooking = regexp.MustCompile(`(?i)token|secret|password|passwd|authorization|api[_-]?key|credential`)

func shown(name string, value any) string {
	if secretLooking.MatchString(name) {
		return "***"
	}
	text, isText := value.(string)
	if !isText {
		raw, _ := json.Marshal(value)
		text = string(raw)
	}
	if len(text) > 60 {
		text = text[:60] + "…"
	}
	return text
}

// state prints what is kept between calls. A variable whose name looks like a credential shows as ***.
func (v *view) state(name string, s session.Session, now time.Time) {
	if s.Updated.IsZero() {
		v.linef("session %s: nothing kept yet", name)
		return
	}
	v.linef("session %s · environment %s · last used %s ago", name, s.Environment, now.Sub(s.Updated).Round(time.Second))
	for _, key := range slices.Sorted(maps.Keys(s.Runtime)) {
		v.linef("  %s = %s", key, shown(key, s.Runtime[key]))
	}
	for environment, variables := range s.Overlay {
		for _, key := range slices.Sorted(maps.Keys(variables)) {
			v.linef("  %s = %s  (set in %s by a script; the file is unchanged)", key, shown(key, variables[key]), environment)
		}
	}
	if len(s.Cookies) > 0 {
		hosts := map[string]int{}
		for _, c := range s.Cookies {
			hosts[c.Origin]++
		}
		for _, origin := range slices.Sorted(maps.Keys(hosts)) {
			v.linef("  cookies: %d for %s", hosts[origin], origin)
		}
	}
	const most = 10
	for i, c := range s.Created {
		if i >= len(s.Created)-most {
			v.linef("  changed: %s %s  r%d", c.Method, c.URL, c.Exchange)
		}
	}
	if extra := len(s.Created) - most; extra > 0 {
		v.linef("  … and %d earlier changes", extra)
	}
}
