package runner

import (
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/arpitnath/gru/internal/model"
)

// traffic records how requests reached the server: the order they arrived in, and how many were being
// answered at the same moment.
type traffic struct {
	mu       sync.Mutex
	arrived  []string
	inFlight int
	most     int
	alone    map[string]bool
}

func (tr *traffic) handler(delay time.Duration) http.HandlerFunc {
	tr.alone = map[string]bool{}
	return func(w http.ResponseWriter, r *http.Request) {
		tr.mu.Lock()
		tr.arrived = append(tr.arrived, r.URL.Path)
		tr.alone[r.URL.Path] = tr.inFlight == 0
		tr.inFlight++
		tr.most = max(tr.most, tr.inFlight)
		tr.mu.Unlock()
		time.Sleep(delay)
		tr.mu.Lock()
		tr.inFlight--
		tr.mu.Unlock()
		ok(w, r)
	}
}

func TestIndependentReadsGoOutTogether(t *testing.T) {
	files := map[string]string{}
	var paths []string
	for i := range 8 {
		files[fmt.Sprintf("r%d.yml", i)] = request("GET", fmt.Sprintf("/r%d", i), passing)
		paths = append(paths, fmt.Sprintf("r%d", i))
	}
	tr := &traffic{}
	f := setup(t, files, tr.handler(60*time.Millisecond))
	started := time.Now()
	results := f.runner.RunAll(paths, 4)
	took := time.Since(started)
	if len(results) != 8 || tr.most < 2 || tr.most > 4 || took > 400*time.Millisecond {
		t.Fatalf("%d results, at most %d at once (want 2 to 4), took %v (one at a time would take 480ms)", len(results), tr.most, took)
	}
	for i, res := range results {
		if res.Exchange.Path != paths[i] || res.Exchange.ID != i+1 || !res.Exchange.Passed() || len(res.Exchange.Checks) != 1 {
			t.Fatalf("result %d is out of order or wrong: %+v", i, res.Exchange)
		}
	}
}

func TestWritesAndScriptedRequestsKeepTheirPlace(t *testing.T) {
	tr := &traffic{}
	f := setup(t, map[string]string{
		"1-read.yml":   request("GET", "/read-1", ""),
		"2-read.yml":   request("GET", "/read-2", ""),
		"3-write.yml":  request("POST", "/write", ""),
		"4-script.yml": request("GET", "/script", script("after-response", `bru.setVar("seen", "yes");`)),
		"5-needs.yml":  request("GET", "/needs?seen={{seen}}", ""),
		"6-read.yml":   request("GET", "/read-6", ""),
	}, tr.handler(30*time.Millisecond))
	paths := []string{"1-read", "2-read", "3-write", "4-script", "5-needs", "6-read"}
	results := f.runner.RunAll(paths, 8)
	at := func(path string) int { return slices.Index(tr.arrived, path) }
	if at("/write") != 2 || at("/script") != 3 || at("/needs") < 4 {
		t.Fatalf("the write or the scripted request did not keep its place: arrived %v", tr.arrived)
	}
	if !tr.alone["/write"] || !tr.alone["/script"] {
		t.Fatalf("a write or a scripted request went out while another was still being answered: %v", tr.alone)
	}
	if results[4].Exchange.Sent.URL == "" || len(results[4].Report.Unresolved) != 0 {
		t.Fatalf("the request after the script did not get the variable it set: %+v", results[4].Report)
	}
}

func TestRunningTogetherGivesTheSameResults(t *testing.T) {
	files := map[string]string{}
	var paths []string
	for i := range 12 {
		extra := passing
		if i%3 == 0 {
			extra = failing
		}
		files[fmt.Sprintf("r%02d.yml", i)] = request("GET", fmt.Sprintf("/r%d", i), extra)
		paths = append(paths, fmt.Sprintf("r%02d", i))
	}
	brief := func(results []Result) (out []string) {
		for _, res := range results {
			out = append(out, fmt.Sprint(res.Exchange.Path, res.Exchange.State, res.Exchange.Response.Status, res.Exchange.Checks))
		}
		return out
	}
	one := setup(t, files, ok)
	many := setup(t, files, ok)
	if a, b := brief(one.runner.RunAll(paths, 1)), brief(many.runner.RunAll(paths, 6)); !slices.Equal(a, b) {
		t.Fatalf("one at a time:\n%v\nsix at a time:\n%v", a, b)
	}
}

func TestBlockedRequestInABatchIsNotSent(t *testing.T) {
	g := guardedSetup(t, "", map[string]string{
		"a.yml": request("GET", "/a", ""),
		"b.yml": "info:\n  name: r\n  type: http\n\nhttp:\n  method: GET\n  url: \"{{target}}/b?k={{api_key}}\"\n",
		"c.yml": request("GET", "/c", ""),
	}, nil)
	// The host of b comes from a variable set while running, so its secret may not go there.
	results := g.again(t, Options{Variables: map[string]any{"target": g.other.URL}}).RunAll([]string{"a", "b", "c"}, 4)
	if results[0].Exchange.State != model.Completed || results[1].Exchange.State != model.Blocked || results[2].Exchange.State != model.Completed || g.otherHits.Load() != 0 {
		t.Fatalf("states %q %q %q, other host hit %d times", results[0].Exchange.State, results[1].Exchange.State, results[2].Exchange.State, g.otherHits.Load())
	}
}
