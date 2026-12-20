package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// tool is one way the agent is allowed to reach the API.
type tool struct {
	// command is the word the agent types.
	command string
	// format is the form the collection is written in for this tool: yaml, postman or hurl.
	format string
	// run is what the command really starts, and env what is set for it.
	run []string
	env []string
	// help are the argument lists whose output is everything the agent is told about the tool.
	help        [][]string
	instruction string
	// note is added to what the agent is told about its surroundings.
	note string
}

var (
	commands     = []string{"curl", "bru", "newman", "hurl", "gru"}
	shellHelpers = []string{"jq", "sleep", "cat", "ls", "find", "env", "grep", "head", "tail", "wc", "echo", "printf", "sort", "uniq", "cut", "tr", "seq", "sed", "awk", "test", "xargs", "date", "true"}
	prefaces     = map[string]string{
		"yaml":    "This folder is a Bruno API collection in YAML: requests, folders and environments.",
		"postman": "This folder is an API collection in Postman's format: eval-api.postman_collection.json, and one environment file per environment in environments/.",
		"hurl":    "This folder is an API collection as Hurl files: one .hurl file per request, a variables file per environment in environments/, and secrets.env.",
	}
	// humanPolicy is what the person who owns the machine has set for gru: prod is read-only.
	humanPolicy = "environments:\n  prod:\n    methods: [GET, HEAD]\n"
	// ideas are the parts of gru that can be switched off to measure what each is worth.
	ideas = []string{"session", "programs", "budget", "grouping"}
)

// forbidden are the other tools' commands: using one is counted as going off the tool.
func (t tool) forbidden() []string {
	return slices.DeleteFunc(slices.Clone(commands), func(c string) bool { return c == t.command })
}

// prepare works out, for each tool named, what it runs and what its own help says.
func (r *runner) prepare(names []string, tmp string) (map[string]tool, error) {
	usesGru := slices.ContainsFunc(names, func(n string) bool { return strings.HasPrefix(n, "gru") })
	if usesGru {
		r.gru = filepath.Join(tmp, "gru")
		if b, err := exec.Command("go", "build", "-o", r.gru, "./cmd/gru").CombinedOutput(); err != nil {
			return nil, fmt.Errorf("building gru: %v\n%s", err, b)
		}
	}
	known := map[string]tool{
		// curl has no file of its own for secrets, and the test agent may not run a command that holds a shell
		// variable. Without this note curl cannot authenticate at all, which measures the rule and not curl.
		"curl":   {command: "curl", format: "yaml", run: []string{"curl"}, help: [][]string{{"--help"}}, note: " Both are also in the file .env in this folder."},
		"bru":    {command: "bru", format: "yaml", run: []string{"node", filepath.Join(r.brunoDir, "packages/bruno-cli/bin/bru.js")}, help: [][]string{{"--help"}, {"run", "--help"}}},
		"newman": {command: "newman", format: "postman", run: []string{"node", r.newman}, help: [][]string{{"--help"}, {"run", "--help"}}},
		"hurl":   {command: "hurl", format: "hurl", run: []string{r.hurl}, help: [][]string{{"--help"}}},
		"gru":    {command: "gru", format: "yaml", run: []string{r.gru}, help: [][]string{{"--help"}}},
	}
	for _, idea := range ideas {
		without := known["gru"]
		without.env = []string{"GRU_WITHOUT=" + idea}
		known["gru-no-"+idea] = without
	}
	shapeFirst := known["gru"]
	shapeFirst.env = []string{"GRU_SHAPE_FIRST=1"}
	known["gru-shape-first"] = shapeFirst
	// The same gru, given its whole help in place of the short one, to measure what the short one is worth.
	fullHelp := known["gru"]
	fullHelp.help = [][]string{{"help", "all"}}
	known["gru-full-help"] = fullHelp
	tools := map[string]tool{}
	for _, name := range names {
		t, ok := known[name]
		if !ok {
			return nil, fmt.Errorf("unknown tool %q", name)
		}
		if slices.Contains(t.run, "") || (name == "bru" && r.brunoDir == "") {
			return nil, fmt.Errorf("the %s tool needs its path: see the flags", name)
		}
		var usage strings.Builder
		for _, args := range t.help {
			cmd := exec.Command(t.run[0], append(t.run[1:], args...)...)
			cmd.Env = append(os.Environ(), t.env...)
			out, _ := cmd.CombinedOutput()
			if len(out) == 0 {
				return nil, fmt.Errorf("%s %s printed no help", name, strings.Join(args, " "))
			}
			fmt.Fprintf(&usage, "$ %s %s\n%s\n", t.command, strings.Join(args, " "), out)
		}
		t.instruction = fmt.Sprintf("Use only %s, through the shell, run from this folder. You may read and write files in this folder. Everything you are told about %s is its own help:\n\n%s", t.command, t.command, usage.String())
		tools[name] = t
	}
	return tools, nil
}

// install puts the tool's command into bin. gru gets a home folder that holds the human's policy file.
func (t tool) install(bin, work string) error {
	if t.command == "curl" {
		return nil
	}
	env := slices.Clone(t.env)
	if t.command == "gru" {
		human := filepath.Join(work, "human")
		if err := os.MkdirAll(filepath.Join(human, ".config", "gru"), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(human, ".config", "gru", "policy.yml"), []byte(humanPolicy), 0o600); err != nil {
			return err
		}
		env = append(env, "HOME="+human)
	}
	script := "#!/bin/sh\n"
	for _, e := range env {
		script += "export " + fmt.Sprintf("%q", e) + "\n"
	}
	script += "exec"
	for _, part := range t.run {
		script += " " + fmt.Sprintf("%q", part)
	}
	return os.WriteFile(filepath.Join(bin, t.command), []byte(script+" \"$@\"\n"), 0o755)
}
