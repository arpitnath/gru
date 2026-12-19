package runner

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Cause is what a group of failures has in common.
type Cause struct {
	What  string
	First int
	Paths []string
}

// Downstream is a failure that only lacked a variable which an earlier failed request sets.
type Downstream struct {
	Path, Needed, From string
}

type Triage struct {
	Causes     []Cause
	Downstream []Downstream
	// New are the failed requests whose last exchange before this call passed.
	New []string
}

var numbers = regexp.MustCompile(`\d+`)

func failed(res Result) bool { return res.Exchange.Problem != nil || !res.Exchange.Passed() }

// cause names why a result failed, with the request's own name and numbers taken out so that the same
// fault in many requests reads the same.
func cause(res Result) string {
	ex := res.Exchange
	switch {
	case ex.Problem != nil:
		return numbers.ReplaceAllString(strings.ReplaceAll(ex.Problem.Message, ex.Path, "the request"), "#")
	case ex.Response.Status >= 400:
		return fmt.Sprintf("HTTP %d", ex.Response.Status)
	}
	for _, c := range ex.Checks {
		if !c.OK {
			return numbers.ReplaceAllString(fmt.Sprintf("%s %s (%s)", c.Kind, c.Name, c.Found), "#")
		}
	}
	return string(ex.State)
}

// Triage sorts the failures of one call into causes, failures that follow from another, and new ones.
func (r *Runner) Triage(results []Result) Triage {
	var t Triage
	var earlier []string
	for _, res := range results {
		if !failed(res) {
			continue
		}
		ex := res.Exchange
		if last, ok := r.journal.Previous(ex.Path, ex.Environment, ex.Run); ok && last.Passed {
			t.New = append(t.New, ex.Path)
		}
		if d, ok := r.downstream(res, earlier); ok {
			t.Downstream = append(t.Downstream, d)
			continue
		}
		earlier = append(earlier, ex.Path)
		what := cause(res)
		at := slices.IndexFunc(t.Causes, func(c Cause) bool { return c.What == what })
		if at < 0 {
			t.Causes, at = append(t.Causes, Cause{What: what, First: ex.ID}), len(t.Causes)
		}
		t.Causes[at].Paths = append(t.Causes[at].Paths, ex.Path)
	}
	return t
}

func (r *Runner) downstream(res Result, earlier []string) (Downstream, bool) {
	for _, name := range res.Report.Unresolved {
		for _, setter := range r.SetBy(name) {
			if slices.Contains(earlier, setter) {
				return Downstream{Path: res.Exchange.Path, Needed: name, From: setter}, true
			}
		}
	}
	return Downstream{}, false
}
