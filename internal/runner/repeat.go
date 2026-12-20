package runner

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/arpitnath/gru/internal/model"
)

func checkName(a model.Assertion) string {
	return strings.TrimSpace(a.Expression + " " + strings.TrimSpace(a.Operator+" "+a.Value))
}

// Until sends a request again and again until the check holds, a problem stops it, or the time is up.
// Every try is recorded. It returns the last result and how many tries were made.
func (r *Runner) Until(path string, check model.Assertion, every, limit time.Duration) (Result, int) {
	saved := r.checks
	r.checks = append(slices.Clone(saved), check)
	defer func() { r.checks = saved }()
	deadline := time.Now().Add(limit)
	for tries := 1; ; tries++ {
		res := r.Run(path)
		held := slices.ContainsFunc(res.Exchange.Checks, func(c model.Check) bool { return c.Name == checkName(check) && c.OK })
		if held || res.Exchange.Problem != nil || time.Now().Add(every).After(deadline) {
			return res, tries
		}
		time.Sleep(every)
	}
}

// Follow sends a request, and then again for each further page: after every response the variable is set to
// the value read at from, and it stops when there is none, when the value repeats, or after most pages.
func (r *Runner) Follow(path, variable, from string, most int) ([]Result, *model.Problem) {
	if !plainLeft.MatchString(from) {
		return nil, model.Problemf(model.Usage, "--follow can read the next page only from a place in the response, got %q", from).WithFix("Example: --follow page=res.body.next")
	}
	var pages []Result
	var last any
	for len(pages) < most {
		res := r.Run(path)
		pages = append(pages, res)
		ex := res.Exchange
		if ex.State != model.Completed {
			break
		}
		next, readable := found(from, received{ex.Response.Status, ex.Millis, ex.Response.Headers, res.Body})
		if !readable || next == nil || next == (undefined{}) || next == "" || next == false || next == last {
			break
		}
		r.runtime[variable], last = next, next
	}
	return pages, nil
}

// PlainCondition reports whether a condition on an item is one Matches can decide.
func PlainCondition(c model.Assertion) bool {
	c.Expression = "res.body." + c.Expression
	return looksPlain(c)
}

// Matches reports whether one item of a list meets every condition. A condition names a field of the item
// and compares it as a plain check does. decided is false when a comparison is not a plain one after all.
func Matches(item json.RawMessage, conditions []model.Assertion) (matches, decided bool) {
	for _, c := range conditions {
		c.Expression = "res.body." + c.Expression
		holds, _, _, ok := compare(c, received{body: item})
		if !ok {
			return false, false
		}
		if !holds {
			return false, true
		}
	}
	return true, true
}
