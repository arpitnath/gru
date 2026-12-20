package journal

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/arpitnath/gru/internal/model"
)

func exchange(path string, status int, ok bool) *model.Exchange {
	ex := &model.Exchange{Path: path, Environment: "local", State: model.Completed}
	ex.Sent.Method, ex.Sent.URL = "GET", "http://127.0.0.1/"+path
	ex.Response.Status = status
	ex.Checks = []model.Check{{Kind: "assert", Name: "res.status eq 200", OK: ok}}
	return ex
}

func TestEveryStateIsRecorded(t *testing.T) {
	j := Open(t.TempDir())
	for _, state := range []model.State{model.Blocked, model.NotSent, model.SentNoReply, model.Completed} {
		ex := exchange("a", 0, true)
		ex.State = state
		if err := j.Write(ex, nil); err != nil {
			t.Fatal(err)
		}
		back, err := j.Exchange(ex.ID)
		if err != nil || back.State != state {
			t.Errorf("state %s: read back %q, %v", state, back.State, err)
		}
	}
}

func TestBodyIsByteIdentical(t *testing.T) {
	j := Open(t.TempDir())
	body := []byte{0, 1, 2, 255, '\n', '{', 0xe2, 0x82, 0xac}
	ex := exchange("a", 200, true)
	if err := j.Write(ex, body); err != nil {
		t.Fatal(err)
	}
	back, err := j.Body(ex.ID)
	if err != nil || !bytes.Equal(back, body) {
		t.Fatalf("body changed: %v %v", back, err)
	}
}

func TestExchangeIsNeverRewritten(t *testing.T) {
	root := t.TempDir()
	j := Open(root)
	first := exchange("a", 200, true)
	j.Write(first, []byte("one"))
	again := exchange("b", 500, false)
	again.ID = first.ID
	j.Write(again, []byte("two"))
	back, _ := j.Exchange(first.ID)
	if back.Path != "a" || again.ID == first.ID {
		t.Fatalf("exchange %d was overwritten (now %q); second write got id %d", first.ID, back.Path, again.ID)
	}
}

func TestParallelWritesGetDistinctIds(t *testing.T) {
	root := t.TempDir()
	ids := make([]int, 20)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ex := exchange("a", 200, true)
			if err := Open(root).Write(ex, []byte("x")); err != nil {
				t.Error(err)
			}
			ids[i] = ex.ID
		}()
	}
	wg.Wait()
	seen := map[int]bool{}
	for _, id := range ids {
		if id == 0 || seen[id] {
			t.Fatalf("ids are not distinct: %v", ids)
		}
		seen[id] = true
	}
	lines, err := Open(root).Recent(100, "")
	if err != nil || len(lines) != 20 {
		t.Fatalf("index has %d lines, want 20 (%v)", len(lines), err)
	}
}

func TestRecentIsNewestFirstAndFilters(t *testing.T) {
	j := Open(t.TempDir())
	for _, p := range []string{"users/login", "orders/get", "users/me"} {
		j.Write(exchange(p, 200, true), nil)
	}
	all, _ := j.Recent(10, "")
	if len(all) != 3 || all[0].Path != "users/me" {
		t.Fatalf("recent = %+v", all)
	}
	users, _ := j.Recent(10, "USERS")
	if len(users) != 2 {
		t.Fatalf("filter matched %d, want 2", len(users))
	}
	one, _ := j.Recent(1, "")
	if len(one) != 1 {
		t.Fatalf("limit ignored: %d", len(one))
	}
}

func TestIndexRebuildsFromExchanges(t *testing.T) {
	root := t.TempDir()
	j := Open(root)
	for _, p := range []string{"a", "b", "c"} {
		j.Write(exchange(p, 200, true), nil)
	}
	before, _ := j.Recent(10, "")
	os.WriteFile(filepath.Join(root, ".gru", "journal", "index.jsonl"), []byte("not json\n"), 0o600)
	after, err := Open(root).Recent(10, "")
	if err != nil || len(after) != len(before) || after[0].ID != before[0].ID {
		t.Fatalf("rebuilt index = %+v (%v), want %+v", after, err, before)
	}
}

func TestMissingExchangeNamesTheNewest(t *testing.T) {
	j := Open(t.TempDir())
	ex := exchange("a", 200, true)
	j.Write(ex, nil)
	_, err := j.Exchange(999)
	if err == nil || !strings.Contains(err.Error(), "r1") {
		t.Fatalf("got %v, want not found naming r1", err)
	}
}

func TestPruneKeepsCurrentRun(t *testing.T) {
	root := t.TempDir()
	old := Open(root)
	old.keep = 5
	for range 5 {
		old.Write(exchange("old", 200, true), nil)
	}
	cur := Open(root)
	cur.keep = 5
	var mine []int
	for range 8 {
		ex := exchange("new", 200, true)
		cur.Write(ex, nil)
		mine = append(mine, ex.ID)
	}
	for _, id := range mine {
		if _, err := cur.Exchange(id); err != nil {
			t.Fatalf("exchange r%d of the current run was pruned", id)
		}
	}
	if _, err := cur.Exchange(1); err == nil {
		t.Fatal("r1 from an earlier run was kept beyond the limit")
	}
}

func TestLastGoodPerRequestAndEnvironment(t *testing.T) {
	j := Open(t.TempDir())
	good := exchange("orders/get", 200, true)
	j.Write(good, nil)
	j.Write(exchange("orders/get", 500, false), nil)
	other := exchange("orders/get", 200, true)
	other.Environment = "staging"
	j.Write(other, nil)

	id, ok := j.LastGood("orders/get", "local")
	if !ok || id != good.ID {
		t.Fatalf("last good = r%d %v, want r%d", id, ok, good.ID)
	}
	if _, ok := j.LastGood("orders/list", "local"); ok {
		t.Fatal("found a last good exchange for a request that never ran")
	}
}

func TestUnwritableFolderIsAnErrorNotAPanic(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, ".gru"), []byte("a file where the folder should be"), 0o600)
	if err := Open(root).Write(exchange("a", 200, true), nil); err == nil {
		t.Fatal("want an error when the journal folder cannot be made")
	}
}

func TestExchangesOfOneCallShareARun(t *testing.T) {
	dir := t.TempDir()
	first := Open(dir)
	a, b := exchange("a", 200, true), exchange("b", 500, false)
	first.Write(a, nil)
	first.Write(b, nil)
	second := Open(dir)
	c, d := exchange("a", 200, true), exchange("c", 500, false)
	second.Write(c, nil)
	second.Write(d, nil)
	if a.Run == 0 || a.Run != b.Run || c.Run != d.Run || a.Run == c.Run {
		t.Fatalf("runs = %d %d %d %d", a.Run, b.Run, c.Run, d.Run)
	}
	last := Open(dir).LastRun()
	if len(last) != 2 || last[0].Path != "a" || last[1].Path != "c" || last[1].Passed {
		t.Fatalf("last run = %+v", last)
	}
	if prev, ok := Open(dir).Previous("a", "local", c.ID); !ok || prev.ID != a.ID {
		t.Fatalf("previous of a = %+v, %v", prev, ok)
	}
	if _, ok := Open(dir).Previous("c", "local", d.ID); ok {
		t.Fatal("c had no earlier exchange")
	}
}

func TestNextIDSurvivesALostIndex(t *testing.T) {
	dir := t.TempDir()
	first := Open(dir)
	for range 3 {
		first.Write(exchange("a", 200, true), nil)
	}
	os.Remove(first.indexFile())
	next := exchange("a", 200, true)
	if err := Open(dir).Write(next, nil); err != nil || next.ID != 4 {
		t.Fatalf("after the index was lost the next id was r%d, %v; want r4", next.ID, err)
	}
}

func TestSameBodyIsFoundFromThisCallAndAnEarlierOne(t *testing.T) {
	dir := t.TempDir()
	earlier := exchange("a", 200, true)
	Open(dir).Write(earlier, []byte("same"))
	j := Open(dir)
	one, two := exchange("a", 200, true), exchange("a", 200, true)
	j.Write(one, []byte("different"))
	j.Write(two, []byte("same"))
	if id, ok := j.SameBody("a", "local", two.Response.BodyHash, two.ID); !ok || id != earlier.ID {
		t.Fatalf("same body as r%d, %v; want r%d from the earlier call", id, ok, earlier.ID)
	}
	three := exchange("a", 200, true)
	j.Write(three, []byte("different"))
	if id, ok := j.SameBody("a", "local", three.Response.BodyHash, three.ID); !ok || id != one.ID {
		t.Fatalf("same body as r%d, %v; want r%d from this call", id, ok, one.ID)
	}
}
