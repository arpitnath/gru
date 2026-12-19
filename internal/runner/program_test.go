package runner

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/arpitnath/gru/internal/model"
)

func usersAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/users":
		fmt.Fprint(w, `{"items":[{"id":1,"role":"admin"},{"id":2,"role":"dev"},{"id":3,"role":"admin"}]}`)
	case strings.HasPrefix(r.URL.Path, "/users/"):
		fmt.Fprintf(w, `{"id":%s,"active":true}`, strings.TrimPrefix(r.URL.Path, "/users/"))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func programFixture(t *testing.T) fixture {
	return setup(t, map[string]string{
		"users/list.yml": request("GET", "/users", ""),
		"users/get.yml":  request("GET", "/users/{{id}}", ""),
	}, usersAPI)
}

const limit = 5 * time.Second

func TestProgramReturnsOneValueAndRecordsEveryRequest(t *testing.T) {
	f := programFixture(t)
	res := f.runner.Program(`
		const users = await run('users/list');
		const admins = users.body.items.filter(u => u.role === 'admin');
		for (const u of admins) {
			const one = await run('users/get', {id: u.id});
			expect(one.status).to.equal(200);
			expect(one.body.active).to.equal(true);
		}
		return {admins: admins.map(u => u.id)};
	`, limit)
	if res.Problem != nil {
		t.Fatal(res.Problem)
	}
	if string(res.Value) != `{"admins":[1,3]}` {
		t.Fatalf("value = %s", res.Value)
	}
	if len(res.Exchanges) != 3 || f.hits.Load() != 3 {
		t.Fatalf("%d exchanges, %d requests reached the server, want 3 of each", len(res.Exchanges), f.hits.Load())
	}
	lines, _ := f.journal.Recent(10, "")
	if len(lines) != 3 {
		t.Fatalf("journal has %d exchanges, want 3", len(lines))
	}
}

func TestProgramExpectationFailureIsAFailedCheck(t *testing.T) {
	f := programFixture(t)
	res := f.runner.Program(`
		const one = await run('users/get', {id: 2});
		expect(one.body.active).to.equal(false);
		return 'unreachable';
	`, limit)
	if res.Problem == nil || res.Problem.Class != model.Failed || !strings.Contains(res.Problem.Message, "expected true to equal false") {
		t.Fatalf("problem = %+v", res.Problem)
	}
	if len(res.Exchanges) != 1 {
		t.Fatalf("exchanges = %v, want the one made before the failure", res.Exchanges)
	}
}

func TestProgramSendAndReadBack(t *testing.T) {
	f := programFixture(t)
	res := f.runner.Program(`
		const sent = await send('GET', '{{host}}/users/9');
		const again = exchange(sent.id);
		return [sent.status, again.body.id, again.id === sent.id];
	`, limit)
	if res.Problem != nil || string(res.Value) != `[200,9,true]` {
		t.Fatalf("value = %s, problem = %v", res.Value, res.Problem)
	}
	if f.hits.Load() != 1 {
		t.Fatalf("reading an exchange back sent %d requests, want 1", f.hits.Load())
	}
}

func TestProgramMissingRequestCanBeCaught(t *testing.T) {
	f := programFixture(t)
	res := f.runner.Program(`
		try { await run('users/nope'); return 'no error'; }
		catch (e) { return e.message.includes('not found'); }
	`, limit)
	if res.Problem != nil || string(res.Value) != "true" {
		t.Fatalf("value = %s, problem = %v", res.Value, res.Problem)
	}
}

func TestProgramSleepWaitsRealTime(t *testing.T) {
	f := programFixture(t)
	start := time.Now()
	res := f.runner.Program(`await sleep(120); return 'done';`, limit)
	if res.Problem != nil || time.Since(start) < 120*time.Millisecond {
		t.Fatalf("took %v, problem = %v", time.Since(start), res.Problem)
	}
}

func TestProgramTimeLimit(t *testing.T) {
	f := programFixture(t)
	for name, code := range map[string]string{
		"a sleep past the limit": `await sleep(60000); return 1;`,
		"a loop that never ends": `while (true) {}`,
		"polling forever":        `while (true) { await sleep(20); }`,
	} {
		start := time.Now()
		res := f.runner.Program(code, 300*time.Millisecond)
		took := time.Since(start)
		if res.Problem == nil || res.Problem.Class != model.Refused || !strings.Contains(res.Problem.Message, "time limit") {
			t.Errorf("%s: problem = %+v", name, res.Problem)
		}
		if took > 3*time.Second {
			t.Errorf("%s: took %v to stop with a limit of 300ms", name, took)
		}
	}
}

func TestProgramHasNoAmbientPowers(t *testing.T) {
	f := programFixture(t)
	res := f.runner.Program(`return [typeof require, typeof process, typeof fetch, typeof XMLHttpRequest, typeof Deno, typeof __host];`, limit)
	if res.Problem != nil || string(res.Value) != `["undefined","undefined","undefined","undefined","undefined","undefined"]` {
		t.Fatalf("value = %s, problem = %v", res.Value, res.Problem)
	}
}

func TestProgramSyntaxErrorIsRefused(t *testing.T) {
	f := programFixture(t)
	res := f.runner.Program(`return (;`, limit)
	if res.Problem == nil || res.Problem.Class != model.Refused || f.hits.Load() != 0 {
		t.Fatalf("problem = %+v, hits = %d", res.Problem, f.hits.Load())
	}
}
