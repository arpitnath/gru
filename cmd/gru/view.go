package main

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"github.com/arpitnath/gru/internal/journal"
	"github.com/arpitnath/gru/internal/model"
	"github.com/arpitnath/gru/internal/runner"
)

// view is the only code that writes to the caller. Everything it prints is bounded.
type view struct {
	out io.Writer
	err io.Writer
	max int
}

func (v *view) line(text string) { fmt.Fprintln(v.out, text) }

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

func (v *view) body(raw []byte, id int, part string) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return
	}
	if len(raw) <= v.max {
		v.line(string(raw))
		return
	}
	if outline, ok := shape(raw); ok && len(outline) <= v.max {
		v.line(outline)
	} else {
		fmt.Fprintf(v.out, "%s\n… cut at %d of %d bytes\n", raw[:v.max], v.max, len(raw))
	}
	example := "items[0]"
	if part != "" {
		example = part + "[0]"
	}
	fmt.Fprintf(v.out, "full: .gru/journal/r/%06d.body · part: gru body r%d -p '%s' · more: --max <bytes>\n", id, id, example)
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

func (v *view) result(res runner.Result, withPath bool) {
	for _, l := range res.Logs {
		fmt.Fprintln(v.err, "log:", l)
	}
	ex := res.Exchange
	if ex.ID == 0 && ex.Problem != nil {
		v.line(ex.Problem.Error())
		return
	}
	v.verdict(ex, withPath)
	v.body(res.Body, ex.ID, "")
	passed := 0
	for _, c := range ex.Checks {
		if c.OK {
			passed++
		}
	}
	if len(ex.Checks) > 0 {
		fmt.Fprintf(v.out, "checks %d/%d\n", passed, len(ex.Checks))
	}
	for _, c := range ex.Checks {
		if !c.OK {
			fmt.Fprintf(v.out, "FAIL %s %s (%s)\n", c.Kind, c.Name, c.Found)
		}
	}
	if ex.Problem != nil {
		v.line(ex.Problem.Error())
	}
	if ex.State == model.Completed && (!ex.Passed() || ex.Response.Status >= 400) {
		fmt.Fprint(v.out, "sent: ")
		v.sent(ex.Sent, false)
	}
	if res.NotRecorded != nil {
		fmt.Fprintf(v.out, "not recorded: %v\n", res.NotRecorded)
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

// results prints one result in full, or for a longer flow the failures and a count.
func (v *view) results(all []runner.Result) error {
	worst, failed, quiet := 0, 0, len(all) > 3
	for _, res := range all {
		c := class(res)
		worst = max(worst, c)
		if c != 0 {
			failed++
		}
		if !quiet || c != 0 {
			v.result(res, len(all) > 1)
		}
	}
	if quiet {
		fmt.Fprintf(v.out, "%d run, %d ok, %d failed\n", len(all), len(all)-failed, failed)
	}
	if worst != 0 {
		return silent(worst)
	}
	return nil
}

func (v *view) logLine(l journal.Line) {
	state := "ok"
	switch {
	case l.State != model.Completed:
		state = string(l.State)
	case !l.Passed:
		state = "FAIL"
	}
	fmt.Fprintf(v.out, "r%d  %d  %s %s  %dms  %s  %s  %s\n", l.ID, l.Status, l.Method, l.Path, l.Millis, size(l.Size), l.Environment, state)
}

func (v *view) diff(older, newer model.Exchange, lines []string) {
	fmt.Fprintf(v.out, "r%d → r%d  %s\n", older.ID, newer.ID, newer.Path)
	if older.Response.Status != newer.Response.Status {
		fmt.Fprintf(v.out, "~ status: %d → %d\n", older.Response.Status, newer.Response.Status)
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
		fmt.Fprintf(v.out, "… %d more differences; see both with: gru body r%d and gru body r%d\n", len(lines)-most, older.ID, newer.ID)
	}
}
