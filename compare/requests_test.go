// Package compare runs Bruno's own fixture requests through bru and through gru and compares the results.
package compare

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

const testbench = "127.0.0.1:8081"

type outcome struct {
	Status int
	Checks map[string]bool
	Error  string
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		if d.IsDir() {
			if d.Name() == "node_modules" || d.Name() == ".gru" {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), raw, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func run(dir string, name string, args ...string) ([]byte, int) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		code = -1
	}
	return out, code
}

func withBru(brunoDir, root, request, env string) outcome {
	report := filepath.Join(root, ".bru-report.json")
	os.Remove(report)
	args := []string{filepath.Join(brunoDir, "packages/bruno-cli/bin/bru.js"), "run", request + ".yml", "--reporter-json", report}
	if env != "" {
		args = append(args, "--env", env)
	}
	run(root, "node", args...)
	raw, err := os.ReadFile(report)
	if err != nil {
		return outcome{Error: "bru wrote no report"}
	}
	var iterations []struct {
		Results []struct {
			Response struct {
				Status any `json:"status"`
			} `json:"response"`
			Error            any `json:"error"`
			AssertionResults []struct {
				LHS    string `json:"lhsExpr"`
				RHS    string `json:"rhsExpr"`
				Status string `json:"status"`
			} `json:"assertionResults"`
			TestResults []struct {
				Description string `json:"description"`
				Status      string `json:"status"`
			} `json:"testResults"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &iterations); err != nil || len(iterations) == 0 || len(iterations[0].Results) == 0 {
		return outcome{Error: "bru's report has no result"}
	}
	r := iterations[0].Results[0]
	out := outcome{Checks: map[string]bool{}}
	if status, ok := r.Response.Status.(float64); ok {
		out.Status = int(status)
	}
	for _, a := range r.AssertionResults {
		out.Checks["assert "+strings.TrimSpace(a.LHS+" "+a.RHS)] = a.Status == "pass"
	}
	for _, x := range r.TestResults {
		out.Checks["test "+x.Description] = x.Status == "pass"
	}
	if out.Status == 0 {
		out.Error = fmt.Sprint("bru got no response: ", r.Error)
	}
	return out
}

func withGru(gru, root, request, env string) (outcome, string) {
	args := []string{"run", request, "-o", "json", "--fresh"}
	if env != "" {
		args = append(args, "-e", env)
	}
	raw, code := run(root, gru, args...)
	var result struct {
		Exchanges []struct {
			Status int `json:"status"`
			Checks []struct {
				Kind string `json:"kind"`
				Name string `json:"name"`
				OK   bool   `json:"ok"`
			} `json:"checks"`
			Problem *struct {
				Message string `json:"message"`
			} `json:"problem"`
		} `json:"exchanges"`
	}
	if err := json.Unmarshal(raw, &result); err != nil || len(result.Exchanges) == 0 {
		return outcome{Error: strings.TrimSpace(string(raw))}, ""
	}
	ex := result.Exchanges[0]
	out := outcome{Status: ex.Status, Checks: map[string]bool{}}
	for _, c := range ex.Checks {
		out.Checks[c.Kind+" "+c.Name] = c.OK
	}
	if code == 5 && ex.Problem != nil {
		return out, ex.Problem.Message
	}
	return out, ""
}

// local reports whether gru would send the request to this machine. Nothing is sent to find out.
func local(gru, root, request, env string) bool {
	args := []string{"explain", request, "--fresh"}
	if env != "" {
		args = append(args, "-e", env)
	}
	raw, _ := run(root, gru, args...)
	first, _, _ := strings.Cut(string(raw), "\n")
	_, url, _ := strings.Cut(first, " ")
	return strings.HasPrefix(url, "http://localhost") || strings.HasPrefix(url, "http://127.0.0.1")
}

func difference(b, g outcome) string {
	if b.Status != g.Status {
		return fmt.Sprintf("status: bru %d, gru %d", b.Status, g.Status)
	}
	var names []string
	for name := range b.Checks {
		names = append(names, name)
	}
	for name := range g.Checks {
		if _, both := b.Checks[name]; !both {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		bv, inB := b.Checks[name]
		gv, inG := g.Checks[name]
		switch {
		case !inG:
			return fmt.Sprintf("%q: only bru reports it", name)
		case !inB:
			return fmt.Sprintf("%q: only gru reports it", name)
		case bv != gv:
			return fmt.Sprintf("%q: bru pass=%v, gru pass=%v", name, bv, gv)
		}
	}
	return ""
}

func TestSameResultsAsBru(t *testing.T) {
	brunoDir := os.Getenv("BRUNO_DIR")
	if brunoDir == "" {
		t.Skip("SKIPPED, not passed: set BRUNO_DIR to a Bruno checkout to compare whole requests with bru")
	}
	if conn, err := net.DialTimeout("tcp", testbench, time.Second); err != nil {
		t.Skipf("SKIPPED, not passed: Bruno's test server is not running on %s. Start it with: cd %s/packages/bruno-tests && node .", testbench, brunoDir)
	} else {
		conn.Close()
	}
	gru := filepath.Join(t.TempDir(), "gru")
	if out, err := exec.Command("go", "build", "-o", gru, "../cmd/gru").CombinedOutput(); err != nil {
		t.Fatalf("building gru: %v\n%s", err, out)
	}

	var roots []string
	for _, under := range []string{"packages/bruno-tests", "e2e"} {
		filepath.WalkDir(filepath.Join(brunoDir, under), func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() && d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			if err == nil && d.Name() == "opencollection.yml" {
				roots = append(roots, filepath.Dir(p))
			}
			return nil
		})
	}

	counts := map[string]int{}
	refusals := map[string]int{}
	shown := 0
	for _, root := range roots {
		forBru, forGru := t.TempDir(), t.TempDir()
		copyTree(t, root, forBru)
		copyTree(t, root, forGru)
		env := ""
		if entries, _ := os.ReadDir(filepath.Join(root, "environments")); len(entries) > 0 {
			env = strings.TrimSuffix(entries[0].Name(), ".yml")
		}
		filepath.WalkDir(forGru, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".yml") || d.Name() == "folder.yml" || d.Name() == "opencollection.yml" || strings.Contains(p, "environments") {
				return nil
			}
			if raw, _ := os.ReadFile(p); !strings.Contains(string(raw), "\nhttp:") {
				return nil
			}
			rel, _ := filepath.Rel(forGru, p)
			request := strings.TrimSuffix(filepath.ToSlash(rel), ".yml")
			name := strings.TrimPrefix(root, brunoDir+"/") + " :: " + request

			if !local(gru, forGru, request, env) {
				counts["not comparable (not a request to this machine, or gru refuses it before sending)"]++
				return nil
			}
			g, refused := withGru(gru, forGru, request, env)
			if refused != "" {
				counts["refused by gru"]++
				refusals[reason(refused)]++
				return nil
			}
			b := withBru(brunoDir, forBru, request, env)
			switch diff := difference(b, g); {
			case b.Error != "" && g.Status == 0:
				counts["neither got a response"]++
			case b.Error != "":
				counts["bru failed"]++
			case diff == "":
				counts["same"]++
			default:
				counts["different"]++
				if shown++; shown <= 25 {
					t.Errorf("%s\n   %s", name, diff)
				}
			}
			return nil
		})
	}
	var lines []string
	for what, n := range counts {
		lines = append(lines, fmt.Sprintf("%4d  %s", n, what))
	}
	sort.Sort(sort.Reverse(sort.StringSlice(lines)))
	t.Logf("%d collections\n%s", len(roots), strings.Join(lines, "\n"))
	for why, n := range refusals {
		t.Logf("refused %d times: %s", n, why)
	}
}

// reason is a refusal with the request's own name taken out, so that the same cause is counted once.
func reason(message string) string {
	if _, after, ok := strings.Cut(message, ": "); ok {
		message = after
	}
	if i := strings.Index(message, " in "); i > 0 && strings.Contains(message, "script error") {
		if _, after, ok := strings.Cut(message[i:], ": "); ok {
			return "script error: " + after
		}
	}
	return message
}
