package journal

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/arpitnath/gru/internal/model"
)

// Line is one exchange in the index: enough to find it again without opening its file.
type Line struct {
	ID          int         `json:"id"`
	Time        time.Time   `json:"time"`
	Run         int         `json:"run"`
	Path        string      `json:"path"`
	Environment string      `json:"environment"`
	Method      string      `json:"method"`
	Host        string      `json:"host"`
	Status      int         `json:"status"`
	State       model.State `json:"state"`
	Size        int         `json:"size"`
	Millis      int64       `json:"millis"`
	BodyHash    string      `json:"body_hash"`
	Passed      bool        `json:"passed"`
	Set         []string    `json:"set,omitempty"`
}

func lineOf(ex model.Exchange) Line {
	host := ""
	if u, err := url.Parse(ex.Sent.URL); err == nil {
		host = u.Host
	}
	return Line{
		ID: ex.ID, Time: ex.Time, Run: ex.Run, Path: ex.Path, Environment: ex.Environment,
		Method: ex.Sent.Method, Host: host, Status: ex.Response.Status, State: ex.State,
		Size: ex.Response.Size, Millis: ex.Millis, BodyHash: ex.Response.BodyHash, Passed: ex.Passed(), Set: ex.Set,
	}
}

func (j *Journal) indexFile() string { return filepath.Join(j.dir, "index.jsonl") }

func (j *Journal) appendLine(l Line) error {
	record, err := json.Marshal(l)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(j.indexFile(), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err = f.Write(append(record, '\n')); err != nil {
		return err
	}
	if j.loaded {
		j.cache = append(j.cache, l)
	}
	return nil
}

// lastIndexed is the id on the last line of the index, read from the end of the file.
func (j *Journal) lastIndexed() int {
	f, err := os.Open(j.indexFile())
	if err != nil {
		return 0
	}
	defer f.Close()
	const tail = 4096
	info, err := f.Stat()
	if err != nil {
		return 0
	}
	buf := make([]byte, min(tail, info.Size()))
	if _, err := f.ReadAt(buf, info.Size()-int64(len(buf))); err != nil {
		return 0
	}
	buf = bytes.TrimRight(buf, "\n")
	var l Line
	if json.Unmarshal(buf[bytes.LastIndexByte(buf, '\n')+1:], &l) != nil {
		return 0
	}
	return l.ID
}

// lines is the index. It is read from disk once per process.
func (j *Journal) lines() ([]Line, error) {
	if j.loaded {
		return j.cache, nil
	}
	raw, err := os.ReadFile(j.indexFile())
	if err != nil && len(j.ids()) == 0 {
		j.loaded = true
		return nil, nil
	}
	var lines []Line
	damaged := err != nil
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var l Line
		if json.Unmarshal(sc.Bytes(), &l) != nil || l.ID == 0 {
			damaged = true
			break
		}
		lines = append(lines, l)
	}
	if !damaged {
		j.cache, j.loaded = lines, true
		return lines, nil
	}
	if err := j.Rebuild(); err != nil {
		return nil, err
	}
	return j.lines()
}

// Rebuild writes the index again from the exchange files.
func (j *Journal) Rebuild() error {
	var out bytes.Buffer
	for _, id := range j.ids() {
		ex, err := j.Exchange(id)
		if err != nil {
			continue
		}
		record, _ := json.Marshal(lineOf(ex))
		out.Write(append(record, '\n'))
	}
	tmp := j.indexFile() + ".tmp"
	if err := os.WriteFile(tmp, out.Bytes(), 0o600); err != nil {
		return err
	}
	j.cache, j.loaded = nil, false
	return os.Rename(tmp, j.indexFile())
}

// Recent returns up to n index lines, newest first, whose path, method, host or status contain match.
func (j *Journal) Recent(n int, match string) ([]Line, error) {
	lines, err := j.lines()
	if err != nil {
		return nil, err
	}
	match = strings.ToLower(match)
	var out []Line
	for i := len(lines) - 1; i >= 0 && len(out) < n; i-- {
		l := lines[i]
		text := strings.ToLower(strings.Join([]string{l.Path, l.Method, l.Host, string(l.State), l.Environment}, " "))
		if strings.Contains(text, match) {
			out = append(out, l)
		}
	}
	return out, nil
}

// LastGood returns the newest exchange of a request in an environment that passed every check.
func (j *Journal) LastGood(path, environment string) (int, bool) {
	lines, _ := j.lines()
	for i := len(lines) - 1; i >= 0; i-- {
		if l := lines[i]; l.Path == path && l.Environment == environment && l.Passed {
			return l.ID, true
		}
	}
	return 0, false
}

// SameBody returns the newest exchange before id, of the same request and environment, whose body was identical.
func (j *Journal) SameBody(path, environment, bodyHash string, id int) (int, bool) {
	lines, _ := j.lines()
	for i := len(lines) - 1; i >= 0; i-- {
		if l := lines[i]; l.ID < id && l.Path == path && l.Environment == environment && l.BodyHash == bodyHash {
			return l.ID, true
		}
	}
	return 0, false
}

// LastRun returns the exchanges of the newest gru call, oldest first.
func (j *Journal) LastRun() []Line {
	lines, _ := j.lines()
	if len(lines) == 0 || lines[len(lines)-1].Run == 0 {
		return nil
	}
	first := len(lines) - 1
	for first > 0 && lines[first-1].Run == lines[first].Run {
		first--
	}
	return lines[first:]
}

// Previous returns the newest exchange of a request in an environment with an id below before.
func (j *Journal) Previous(path, environment string, before int) (Line, bool) {
	lines, _ := j.lines()
	for i := len(lines) - 1; i >= 0; i-- {
		if l := lines[i]; l.ID < before && l.Path == path && l.Environment == environment {
			return l, true
		}
	}
	return Line{}, false
}

// Sets returns, for each request, the variable names it was seen to set.
func (j *Journal) Sets() map[string][]string {
	lines, _ := j.lines()
	seen := map[string][]string{}
	for _, l := range lines {
		for _, name := range l.Set {
			if !slices.Contains(seen[l.Path], name) {
				seen[l.Path] = append(seen[l.Path], name)
			}
		}
	}
	return seen
}
