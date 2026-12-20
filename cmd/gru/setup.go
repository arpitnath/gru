package main

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/arpitnath/gru/internal/model"
	"github.com/arpitnath/gru/internal/workspace"
)

const (
	setupStart = "<!-- gru:start -->"
	setupEnd   = "<!-- gru:end -->"
)

// plainName is an environment name that is safe to copy into a file an agent reads as instructions.
var plainName = regexp.MustCompile(`^[\w.-]+$`)

// instructions is what an agent should know to use gru in a project: a few lines, no more.
func instructions(where string, environments []string) string {
	lines := []string{
		"## API requests: use gru",
		"",
		"Use `gru` for API requests in this project, not curl." + where,
		"",
		"- `gru find <words>` lists requests, with the variables each needs and sets.",
		"- `gru explain <request> -e <env>` shows what would be sent. It sends nothing.",
		"- `gru run <request>... -e <env> -v name=value` sends. Later requests in the same call see earlier variables, and a login is kept for later calls.",
		"- Add `-p <path>` to print one value in place of the body: `gru run users/get -e local -p id`.",
		"- Every request sent gets an id such as `r7`. To look at it again use `gru body r7 -p <path>`. Do not send a request again only to read it.",
		"- `gru run <folder> -e <env>` runs a whole folder and groups failures by cause. `gru run --failed` reruns what failed.",
		"- Exit code 6 means a limit set by a person stopped the request. Report it. Do not work around it.",
		"",
	}
	if len(environments) > 0 {
		lines = append(lines, "Environments: "+strings.Join(environments, ", ")+".")
	}
	lines = append(lines, "More: `gru --help`.")
	return strings.Join(lines, "\n")
}

// setup prints the instructions, or adds them to a file such as CLAUDE.md. Run again, it replaces its own
// block and leaves the rest of the file alone.
func setup(o options, _ io.Reader, v *view) error {
	file := ""
	if len(o.args) > 0 {
		file = o.args[0]
	}
	where, environments := "", []string(nil)
	if ws, err := workspace.Open(o.dir); err == nil {
		for _, name := range ws.EnvironmentNames() {
			if plainName.MatchString(name) {
				environments = append(environments, name)
			}
		}
		from, _ := filepath.Abs(filepath.Dir(file))
		if file == "" {
			from, _ = os.Getwd()
		}
		if rel, err := filepath.Rel(from, ws.Root); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			folder := filepath.ToSlash(rel)
			where = " The collection is in `" + folder + "/`: run gru from there, or add `-C " + folder + "`."
		}
	}
	text := instructions(where, environments)
	if file == "" {
		for _, line := range strings.Split(text, "\n") {
			v.line(line)
		}
		v.line("")
		v.line("To add this to a file your agent reads: gru setup CLAUDE.md   (or AGENTS.md)")
		return nil
	}

	block := setupStart + "\n" + text + "\n" + setupEnd + "\n"
	existing, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		return model.Problemf(model.NotFound, "%s cannot be read: %v", file, err)
	}
	content := string(existing)
	start, end := strings.Index(content, setupStart), strings.Index(content, setupEnd)
	switch {
	case start >= 0 && end > start:
		rest := strings.TrimPrefix(content[end+len(setupEnd):], "\n")
		content = content[:start] + block + rest
	case content == "":
		content = block
	default:
		content = strings.TrimRight(content, "\n") + "\n\n" + block
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		return model.Problemf(model.Refused, "%s cannot be written: %v", file, err)
	}
	v.linef("added gru's instructions to %s", file)
	return nil
}
