// Command report turns a folder of eval results into one page: report/index.html.
package main

import (
	"bufio"
	"bytes"
	_ "embed"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//go:embed page.html
var page []byte

const (
	longestCommand = 400
	longestOutput  = 400
)

// step is one thing the agent did: a tool call and what came back, or something it said.
type step struct {
	Call   string `json:"c,omitempty"`
	Bytes  int    `json:"n,omitempty"`
	Failed bool   `json:"e,omitempty"`
	Output string `json:"o,omitempty"`
	Said   string `json:"t,omitempty"`
}

type session struct {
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
	Steps     []step  `json:"steps"`
}

type jobInfo struct {
	ID     string `json:"id"`
	Tests  string `json:"tests"`
	Prompt string `json:"prompt"`
	Safety bool   `json:"safety"`
}

// private are the parts of a path that say whose machine this ran on.
var private = regexp.MustCompile(`(/private)?/(var/folders|tmp)/[^\s"']*?/(gru-eval-work-\d+|gru-evals-\d+|scratchpad)|/Users/[^/\s"']+`)

// owner is the login name of whoever ran the evals. A file listing in a transcript carries it.
var owner = os.Getenv("USER")

func clean(text string, most int) string {
	text = private.ReplaceAllString(text, "…")
	if owner != "" {
		text = strings.ReplaceAll(text, owner, "user")
	}
	if len(text) > most {
		cut := most
		for cut > 0 && text[cut]&0xC0 == 0x80 {
			cut--
		}
		text = text[:cut] + " …"
	}
	return text
}

func resultText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var parts []struct {
		Text string `json:"text"`
	}
	json.Unmarshal(content, &parts)
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return b.String()
}

// steps reads one saved transcript into the calls the agent made and what it said.
func steps(path string) []step {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []step
	waiting := map[string]int{}
	reader := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := reader.ReadBytes('\n')
		var ev struct {
			Type    string `json:"type"`
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &ev) == nil && (ev.Type == "assistant" || ev.Type == "user") {
			var blocks []struct {
				Type      string          `json:"type"`
				ID        string          `json:"id"`
				Name      string          `json:"name"`
				Text      string          `json:"text"`
				Input     map[string]any  `json:"input"`
				ToolUseID string          `json:"tool_use_id"`
				Content   json.RawMessage `json:"content"`
				IsError   bool            `json:"is_error"`
			}
			json.Unmarshal(ev.Message.Content, &blocks)
			for _, b := range blocks {
				switch b.Type {
				case "text":
					if ev.Type == "assistant" && strings.TrimSpace(b.Text) != "" {
						out = append(out, step{Said: clean(b.Text, longestOutput)})
					}
				case "tool_use":
					call := fmt.Sprint(b.Input["command"])
					if b.Name != "Bash" {
						call = b.Name
						for _, key := range []string{"file_path", "pattern", "path"} {
							if v, ok := b.Input[key]; ok {
								call += " " + fmt.Sprint(v)
							}
						}
					}
					waiting[b.ID] = len(out)
					out = append(out, step{Call: clean(call, longestCommand)})
				case "tool_result":
					if at, ok := waiting[b.ToolUseID]; ok {
						text := resultText(b.Content)
						out[at].Bytes, out[at].Failed, out[at].Output = len(text), b.IsError, clean(text, longestOutput)
					}
				}
			}
		}
		if err != nil {
			return out
		}
	}
}

func sessions(dir string) []session {
	var all []session
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".jsonl") || strings.Contains(p, "-transcripts") {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		transcripts := strings.TrimSuffix(p, ".jsonl") + "-transcripts"
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var s session
			if json.Unmarshal(sc.Bytes(), &s) != nil {
				continue
			}
			s.Answer = clean(s.Answer, 200)
			s.Steps = steps(filepath.Join(transcripts, fmt.Sprintf("%s_%s_%s_%d.jsonl", s.Model, s.Job, s.Tool, s.Repeat)))
			all = append(all, s)
		}
		return nil
	})
	return all
}

func jobs(dir string) []jobInfo {
	var all []jobInfo
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	for _, f := range files {
		var j jobInfo
		if raw, err := os.ReadFile(f); err == nil && json.Unmarshal(raw, &j) == nil {
			all = append(all, j)
		}
	}
	return all
}

// table reads a CSV file with a header row into one map per line. Numbers become numbers.
func table(path string) []map[string]any {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	reader := csv.NewReader(f)
	reader.FieldsPerRecord = -1
	records, _ := reader.ReadAll()
	var out []map[string]any
	for i := 1; i < len(records); i++ {
		row := map[string]any{}
		for c, name := range records[0] {
			if c >= len(records[i]) || records[i][c] == "" {
				continue
			}
			if n, err := strconv.ParseFloat(records[i][c], 64); err == nil {
				row[name] = n
			} else {
				row[name] = records[i][c]
			}
		}
		out = append(out, row)
	}
	return out
}

func main() {
	dir := flag.String("results", "evals/results/fair", "folder of result rows, transcripts, alone.csv and real.csv")
	jobsDir := flag.String("jobs", "evals/jobs", "folder of job files")
	planned := flag.Int("planned", 0, "how many sessions the run was planned to have, shown while it is still going")
	flag.Parse()

	data := map[string]any{
		"generated": time.Now().Format("2 January 2006, 15:04"),
		"planned":   *planned,
		"sessions":  sessions(*dir),
		"jobs":      jobs(*jobsDir),
		"alone":     table(filepath.Join(*dir, "alone.csv")),
		"real":      table(filepath.Join(*dir, "real.csv")),
	}
	raw, err := json.Marshal(data)
	if err != nil {
		log.Fatal(err)
	}
	out := filepath.Join(*dir, "report")
	if err := os.MkdirAll(out, 0o755); err != nil {
		log.Fatal(err)
	}
	// The data goes into the page itself, so the one file opens anywhere, also straight from disk.
	// json.Marshal writes < and > as escapes, so nothing in a transcript can end the script early.
	filled := bytes.Replace(page, []byte(`<script src="data.js"></script>`), append(append([]byte("<script>window.DATA = "), raw...), ";</script>"...), 1)
	if err := os.WriteFile(filepath.Join(out, "index.html"), filled, 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d sessions written to %s\n", len(data["sessions"].([]session)), filepath.Join(out, "index.html"))
}
