package runner

import (
	"fmt"
	"testing"

	"github.com/arpitnath/gru/internal/model"
)

func script(kind, code string) string {
	return fmt.Sprintf("\nruntime:\n  scripts:\n    - type: %s\n      code: |-\n        %s\n", kind, code)
}

func TestOneEngineServesAWholeRun(t *testing.T) {
	files := map[string]string{}
	for i := range 8 {
		files[fmt.Sprintf("r%d.yml", i)] = request("GET", "/x", computed)
	}
	f := setup(t, files, ok)
	for i := range 8 {
		if res := f.runner.Run(fmt.Sprintf("r%d", i)); !res.Exchange.Passed() || len(res.Exchange.Checks) != 1 {
			t.Fatalf("request %d: %+v", i, res.Exchange)
		}
	}
	if f.runner.boxStarts != 1 {
		t.Fatalf("eight requests started the engine %d times, want once", f.runner.boxStarts)
	}
}

func TestNothingAScriptSetsReachesTheNextRequest(t *testing.T) {
	f := setup(t, map[string]string{
		"a.yml": request("GET", "/x", script("after-response", `leaked = "from a"; globalThis.alsoLeaked = 1; bru.setVar("kept", "yes");`)),
		"b.yml": request("GET", "/x", script("tests", `test("clean", function () { expect(typeof leaked).to.equal("undefined"); expect(typeof alsoLeaked).to.equal("undefined"); expect(bru.getVar("kept")).to.equal("yes"); });`)),
	}, ok)
	f.runner.Run("a")
	res := f.runner.Run("b")
	if !res.Exchange.Passed() || len(res.Exchange.Checks) != 1 {
		t.Fatalf("a global set by one request's script was still there in the next: %+v", res.Exchange.Checks)
	}
	if f.runner.boxStarts != 1 {
		t.Fatalf("the engine was started %d times", f.runner.boxStarts)
	}
}

func TestEngineIsNotKeptAfterAScriptFails(t *testing.T) {
	f := setup(t, map[string]string{"bad.yml": request("GET", "/x", throws), "good.yml": request("GET", "/x", computed)}, ok)
	if res := f.runner.Run("bad"); res.Exchange.Problem == nil {
		t.Fatal("the failing script reported no problem")
	}
	if res := f.runner.Run("good"); !res.Exchange.Passed() {
		t.Fatalf("the request after a failed script: %+v", res.Exchange)
	}
	if f.runner.boxStarts != 2 {
		t.Fatalf("the engine was started %d times, want a fresh one after the failure", f.runner.boxStarts)
	}
}

func TestRequestMadeByAScriptGetsItsOwnEngine(t *testing.T) {
	f := setup(t, map[string]string{
		"outer.yml": request("GET", "/x", script("after-response", `const inner = await bru.sendRequest({ url: bru.getEnvVar("host") + "/inner", method: "GET" }); bru.setVar("inner_status", inner.status); bru.setVar("outer_status", res.status);`)),
	}, ok)
	res := f.runner.Run("outer")
	if res.Exchange.State != model.Completed || res.Exchange.Problem != nil {
		t.Fatalf("outer request: %+v", res.Exchange)
	}
	if fmt.Sprint(f.runner.runtime["inner_status"]) != "200" || fmt.Sprint(f.runner.runtime["outer_status"]) != "200" {
		t.Fatalf("the script lost its own response or the inner one: %v", f.runner.runtime)
	}
}

func TestScriptThatChangesABuiltInDoesNotAffectTheNextRequest(t *testing.T) {
	f := setup(t, map[string]string{
		"a.yml": request("GET", "/x", script("after-response", `Array.prototype.first = function () { return this[0]; }; String.prototype.trim = function () { return "changed"; };`)),
		"b.yml": request("GET", "/x", script("tests", `test("built-ins are as they came", function () { expect([].first).to.equal(undefined); expect(" a ".trim()).to.equal("a"); });`)),
	}, ok)
	f.runner.Run("a")
	if res := f.runner.Run("b"); !res.Exchange.Passed() || len(res.Exchange.Checks) != 1 {
		t.Fatalf("a built-in changed by one request's script was still changed in the next: %+v", res.Exchange.Checks)
	}
}

func TestScriptThatUsesALibraryDoesNotShareItWithTheNextRequest(t *testing.T) {
	f := setup(t, map[string]string{
		"a.yml": request("GET", "/x", script("after-response", `const moment = require("moment"); moment.marked = "by a";`)),
		"b.yml": request("GET", "/x", script("tests", `test("the library is as it came", function () { expect(require("moment").marked).to.equal(undefined); });`)),
	}, ok)
	f.runner.Run("a")
	if res := f.runner.Run("b"); !res.Exchange.Passed() || len(res.Exchange.Checks) != 1 {
		t.Fatalf("a library changed by one request's script was still changed in the next: %+v", res.Exchange.Checks)
	}
}
