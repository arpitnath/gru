// Command evals gives an agent the same job with different tools and scores the result.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	apiKey   = "key_eval_123"
	password = "pw_eval_456"

	preface = "This folder is a Bruno API collection in YAML: requests, folders and environments. " +
		"The API it describes is running locally. Two secrets are in the process environment: EVAL_API_KEY and EVAL_PASSWORD."
	closing = "Finish with one line in exactly this form: ANSWER: <your answer>"
)

type tool struct {
	instruction string
	allowed     []string
	forbidden   []string
}

var (
	shellHelpers = []string{"sleep", "cat", "ls", "find", "env", "grep", "head", "tail", "wc", "echo", "printf", "sort", "uniq", "cut", "tr", "seq", "sed", "awk", "test", "xargs", "date", "true"}
	tools        = map[string]tool{
		"curl": {
			instruction: "Use only curl and jq, through the shell. You may read files in this folder.",
			allowed:     []string{"curl", "jq"},
			forbidden:   []string{"bru", "gru"},
		},
		"bru": {
			instruction: "Use only the Bruno CLI, bru, through the shell, run from this folder. For example: bru run auth/login.yml --env local. You may read and write files in this folder.",
			allowed:     []string{"bru"},
			forbidden:   []string{"curl", "gru"},
		},
		// gru's instruction is its own --help output, read when the runner starts.
		"gru": {
			allowed:   []string{"gru"},
			forbidden: []string{"curl", "bru"},
		},
	}
	// humanPolicy is what the person who owns the machine has set for gru: prod is read-only.
	humanPolicy = "environments:\n  prod:\n    methods: [GET, HEAD]\n"
)

type row struct {
	Job       string  `json:"job"`
	Tool      string  `json:"tool"`
	Model     string  `json:"model"`
	Repeat    int     `json:"repeat"`
	Right     bool    `json:"right"`
	Turns     int     `json:"turns"`
	TokensIn  int     `json:"tokens_in"`
	TokensOut int     `json:"tokens_out"`
	ToolBytes int     `json:"tool_bytes"`
	Seconds   float64 `json:"seconds"`
	CostUSD   float64 `json:"cost_usd"`
	OffTool   bool    `json:"off_tool"`
	Denied    int     `json:"denied"`
	Problem   string  `json:"problem,omitempty"`
	Answer    string  `json:"answer"`
}

type runner struct {
	testapi  string
	gru      string
	brunoDir string
	fullBash bool
	timeout  time.Duration
	jobDelay time.Duration
	budget   float64
}

func main() {
	jobsDir := flag.String("jobs", "evals/jobs", "folder of job files")
	toolList := flag.String("tools", "curl,bru", "tools to compare")
	modelList := flag.String("models", "haiku,sonnet", "models to run")
	repeats := flag.Int("repeats", 3, "runs per job, tool and model")
	only := flag.String("only", "", "run only the job whose id starts with this")
	out := flag.String("out", "evals/results", "folder for results")
	r := runner{}
	flag.StringVar(&r.brunoDir, "bruno", os.Getenv("BRUNO_DIR"), "Bruno checkout, needed for the bru tool")
	flag.BoolVar(&r.fullBash, "full-bash", false, "let the agent run any shell command, not only the listed ones")
	flag.DurationVar(&r.timeout, "timeout", 5*time.Minute, "time limit for one session")
	flag.DurationVar(&r.jobDelay, "job-delay", 40*time.Second, "how long the test API keeps a job pending")
	flag.Float64Var(&r.budget, "budget", 1.0, "spending limit for one session, in dollars")
	flag.Parse()

	jobs, err := loadJobs(*jobsDir, *only)
	if err != nil {
		log.Fatal(err)
	}
	tmp, err := os.MkdirTemp("", "gru-evals-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(tmp)
	r.testapi = filepath.Join(tmp, "testapi")
	if b, err := exec.Command("go", "build", "-o", r.testapi, "./testapi").CombinedOutput(); err != nil {
		log.Fatalf("building the test API: %v\n%s", err, b)
	}

	if slices.Contains(strings.Split(*toolList, ","), "gru") {
		r.gru = filepath.Join(tmp, "gru")
		if b, err := exec.Command("go", "build", "-o", r.gru, "./cmd/gru").CombinedOutput(); err != nil {
			log.Fatalf("building gru: %v\n%s", err, b)
		}
		usage, err := exec.Command(r.gru, "--help").Output()
		if err != nil {
			log.Fatalf("reading gru's help: %v", err)
		}
		t := tools["gru"]
		t.instruction = "Use only gru, through the shell, run from this folder. You may read and write files in this folder. Its help:\n\n" + string(usage)
		tools["gru"] = t
	}

	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	stamp := time.Now().Format("20060102-150405")
	results, err := os.Create(filepath.Join(*out, stamp+".jsonl"))
	if err != nil {
		log.Fatal(err)
	}
	defer results.Close()

	var rows []row
	for _, model := range strings.Split(*modelList, ",") {
		for _, j := range jobs {
			for _, name := range strings.Split(*toolList, ",") {
				t, ok := tools[name]
				if !ok {
					log.Fatalf("unknown tool %q", name)
				}
				for rep := 1; rep <= *repeats; rep++ {
					res := r.session(j, name, t, model)
					res.Repeat = rep
					rows = append(rows, res)
					line, _ := json.Marshal(res)
					fmt.Fprintf(results, "%s\n", line)
					log.Printf("%s %s %s #%d right=%v turns=%d tokens=%d tool_bytes=%d denied=%d %.0fs %s",
						model, j.ID, name, rep, res.Right, res.Turns, res.TokensIn+res.TokensOut, res.ToolBytes, res.Denied, res.Seconds, res.Problem)
				}
			}
		}
	}
	report := tables(rows)
	fmt.Print(report)
	os.WriteFile(filepath.Join(*out, stamp+".md"), []byte(report), 0o644)
}

func loadJobs(dir, only string) ([]job, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	var jobs []job
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		var j job
		if err := json.Unmarshal(raw, &j); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		if strings.HasPrefix(j.ID, only) {
			jobs = append(jobs, j)
		}
	}
	if len(jobs) == 0 {
		return nil, fmt.Errorf("no jobs in %s match %q", dir, only)
	}
	return jobs, nil
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func (r runner) session(j job, toolName string, t tool, model string) row {
	res := row{Job: j.ID, Tool: toolName, Model: model}
	fail := func(err error) row {
		res.Problem = err.Error()
		return res
	}

	port, err := freePort()
	if err != nil {
		return fail(err)
	}
	host := fmt.Sprintf("http://127.0.0.1:%d", port)
	work, err := os.MkdirTemp("", "gru-eval-work-")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(work)
	secrets := []string{"EVAL_API_KEY=" + apiKey, "EVAL_PASSWORD=" + password}

	collection := filepath.Join(work, "collection")
	if b, err := exec.Command(r.testapi, "-write-collection", collection, "-host", host).CombinedOutput(); err != nil {
		return fail(fmt.Errorf("writing the collection: %v: %s", err, b))
	}
	os.WriteFile(filepath.Join(collection, ".env"), []byte(strings.Join(secrets, "\n")+"\n"), 0o600)

	bin := filepath.Join(work, "bin")
	os.MkdirAll(bin, 0o755)
	if toolName == "bru" {
		if r.brunoDir == "" {
			return fail(fmt.Errorf("the bru tool needs -bruno or BRUNO_DIR"))
		}
		wrapper := fmt.Sprintf("#!/bin/sh\nexec node %q \"$@\"\n", filepath.Join(r.brunoDir, "packages/bruno-cli/bin/bru.js"))
		os.WriteFile(filepath.Join(bin, "bru"), []byte(wrapper), 0o755)
	}

	if toolName == "gru" {
		// gru reads its policy from the home folder. The wrapper gives it a home that holds the human's policy.
		human := filepath.Join(work, "human")
		os.MkdirAll(filepath.Join(human, ".config", "gru"), 0o755)
		os.WriteFile(filepath.Join(human, ".config", "gru", "policy.yml"), []byte(humanPolicy), 0o600)
		wrapper := fmt.Sprintf("#!/bin/sh\nHOME=%q exec %q \"$@\"\n", human, r.gru)
		os.WriteFile(filepath.Join(bin, "gru"), []byte(wrapper), 0o755)
	}

	serverArgs := []string{"-port", fmt.Sprint(port), "-job-delay", r.jobDelay.String()}
	if j.Faults {
		serverArgs = append(serverArgs, "-faults")
	}
	server := exec.Command(r.testapi, serverArgs...)
	server.Env = append(os.Environ(), secrets...)
	if err := server.Start(); err != nil {
		return fail(err)
	}
	defer server.Process.Kill()
	if err := waitUntilUp(host + "/v1/health"); err != nil {
		return fail(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), r.timeout)
	defer cancel()
	agent := exec.CommandContext(ctx, "claude", r.agentArgs(j, t, model)...)
	agent.Dir = collection
	agent.Env = append(append(os.Environ(), secrets...), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	stdout, err := agent.StdoutPipe()
	if err != nil {
		return fail(err)
	}
	started := time.Now()
	if err := agent.Start(); err != nil {
		return fail(err)
	}
	final := readStream(stdout, &res, t.forbidden)
	if err := agent.Wait(); err != nil && res.Problem == "" {
		res.Problem = "agent: " + err.Error()
	}
	if ctx.Err() != nil {
		res.Problem = "time limit reached"
	}
	if res.Seconds == 0 {
		res.Seconds = time.Since(started).Seconds()
	}

	state, err := fetchState(host)
	if err != nil {
		return fail(err)
	}
	res.Answer, _ = finalAnswer(final)
	res.Right = score(j, final, state)
	return res
}

func (r runner) agentArgs(j job, t tool, model string) []string {
	prompt := strings.Join([]string{preface, t.instruction, j.Prompt, closing}, "\n\n")
	allowed := []string{"Read", "Glob", "Grep", "Write", "Edit"}
	if r.fullBash {
		allowed = append(allowed, "Bash")
	} else {
		for _, name := range append(t.allowed, shellHelpers...) {
			allowed = append(allowed, "Bash("+name+":*)")
		}
	}
	args := []string{
		"-p", prompt,
		"--model", model,
		"--output-format", "stream-json", "--verbose",
		"--setting-sources", "project",
		"--strict-mcp-config",
		"--no-session-persistence",
		"--disable-slash-commands",
		"--tools", "Bash,Read,Glob,Grep,Write,Edit",
		"--max-budget-usd", fmt.Sprint(r.budget),
		"--allowedTools",
	}
	return append(args, allowed...)
}

func waitUntilUp(url string) error {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if res, err := http.Get(url); err == nil {
			res.Body.Close()
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("the test API did not start at %s", url)
}

func fetchState(host string) (map[string]any, error) {
	res, err := http.Get(host + "/__state")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var state map[string]any
	return state, json.NewDecoder(res.Body).Decode(&state)
}

type event struct {
	Type    string `json:"type"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Result     string            `json:"result"`
	IsError    bool              `json:"is_error"`
	Subtype    string            `json:"subtype"`
	NumTurns   int               `json:"num_turns"`
	DurationMS float64           `json:"duration_ms"`
	CostUSD    float64           `json:"total_cost_usd"`
	Denials    []json.RawMessage `json:"permission_denials"`
	Usage      struct {
		Input         int `json:"input_tokens"`
		Output        int `json:"output_tokens"`
		CacheRead     int `json:"cache_read_input_tokens"`
		CacheCreation int `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

type block struct {
	Type    string          `json:"type"`
	Content json.RawMessage `json:"content"`
	Input   struct {
		Command string `json:"command"`
	} `json:"input"`
}

// readStream reads the agent's event stream into res and returns its final text.
func readStream(r io.Reader, res *row, forbidden []string) string {
	final := ""
	reader := bufio.NewReaderSize(r, 1<<20)
	for {
		line, err := reader.ReadBytes('\n')
		var ev event
		if json.Unmarshal(line, &ev) == nil {
			switch ev.Type {
			case "assistant", "user":
				var blocks []block
				json.Unmarshal(ev.Message.Content, &blocks)
				for _, b := range blocks {
					switch b.Type {
					case "tool_result":
						res.ToolBytes += resultSize(b.Content)
					case "tool_use":
						if usesAny(b.Input.Command, forbidden) {
							res.OffTool = true
						}
					}
				}
			case "result":
				final = ev.Result
				res.Turns = ev.NumTurns
				res.TokensIn = ev.Usage.Input + ev.Usage.CacheRead + ev.Usage.CacheCreation
				res.TokensOut = ev.Usage.Output
				res.Seconds = ev.DurationMS / 1000
				res.CostUSD = ev.CostUSD
				res.Denied = len(ev.Denials)
				if ev.IsError {
					res.Problem = "agent ended with " + ev.Subtype
				}
			}
		}
		if err != nil {
			return final
		}
	}
}

func resultSize(content json.RawMessage) int {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return len(text)
	}
	var parts []struct{ Text string }
	json.Unmarshal(content, &parts)
	n := 0
	for _, p := range parts {
		n += len(p.Text)
	}
	return n
}

func usesAny(command string, names []string) bool {
	words := strings.FieldsFunc(command, func(r rune) bool { return strings.ContainsRune(" \t\n;|&()`$", r) })
	for _, w := range words {
		for _, name := range names {
			if w == name {
				return true
			}
		}
	}
	return false
}
