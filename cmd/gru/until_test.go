package main

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestUntilSendsAgainUntilTheCheckHolds(t *testing.T) {
	var hits atomic.Int32
	c, _ := newCollection(t, func(w http.ResponseWriter, r *http.Request) {
		status := "pending"
		if hits.Add(1) >= 3 {
			status = "done"
		}
		fmt.Fprintf(w, `{"status":%q}`, status)
	})
	out, code := c.run("run", "users/get", "-e", "local", "--until", "res.body.status eq done", "--every", "10ms")
	if code != 0 || hits.Load() != 3 || !strings.Contains(out, "tried 3 times") || !strings.Contains(out, `"status":"done"`) {
		t.Fatalf("exit %d after %d requests:\n%s", code, hits.Load(), out)
	}
}

func TestUntilGivesUpAtTheLimit(t *testing.T) {
	var hits atomic.Int32
	c, _ := newCollection(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, `{"status":"pending"}`)
	})
	out, code := c.run("run", "users/get", "-e", "local", "--until", "res.body.status eq done", "--every", "20ms", "--limit", "100ms")
	if code != 1 || hits.Load() < 2 || hits.Load() > 7 || !strings.Contains(out, "still not true after") {
		t.Fatalf("exit %d after %d requests:\n%s", code, hits.Load(), out)
	}
}

// paged answers three pages of three orders each; the third has no next page.
func paged(hits *atomic.Int32) http.HandlerFunc {
	pages := map[string]string{
		"1": `{"items":[{"id":1,"status":"shipped","total":900},{"id":2,"status":"pending","total":800},{"id":3,"status":"shipped","total":100}],"next":2}`,
		"2": `{"items":[{"id":4,"status":"shipped","total":501},{"id":5,"status":"shipped","total":500},{"id":6,"status":"cancelled","total":999}],"next":3}`,
		"3": `{"items":[{"id":7,"status":"shipped","total":700},{"id":8,"status":"pending","total":10},{"id":9,"status":"pending","total":20}],"next":null}`,
	}
	return func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, pages[r.URL.Query().Get("page")])
	}
}

func TestFollowCountsAcrossPages(t *testing.T) {
	var hits atomic.Int32
	c, _ := newCollection(t, paged(&hits))
	addRequest(t, c, "orders", getRequest("/orders?page={{page}}"))
	out, code := c.run("run", "orders", "-e", "local", "-v", "page=1", "--follow", "page=res.body.next",
		"--count", "items", "--where", "status eq shipped", "--where", "total gt 500")
	if code != 0 || hits.Load() != 3 || !strings.Contains(out, "3 pages") || !strings.Contains(out, "3 of 9 items match") {
		t.Fatalf("exit %d after %d requests:\n%s", code, hits.Load(), out)
	}
	hits.Store(0)
	out, code = c.run("run", "orders", "-e", "local", "-v", "page=1", "--follow", "page=res.body.next", "--count", "items", "--fresh")
	if code != 0 || !strings.Contains(out, "9 items") {
		t.Fatalf("a count with no condition: exit %d\n%s", code, out)
	}
}

func TestConditionThatNeedsAProgramSaysSo(t *testing.T) {
	var hits atomic.Int32
	c, _ := newCollection(t, paged(&hits))
	addRequest(t, c, "orders", getRequest("/orders?page={{page}}"))
	out, code := c.run("run", "orders", "-e", "local", "-v", "page=1", "--count", "items", "--where", "status contains ship")
	if code != 2 || !strings.Contains(out, "gru eval") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}
