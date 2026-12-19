// gru runs Bruno YAML collections for coding agents: small bounded output, full responses stored.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const help = `gru — run Bruno API collections (YAML). Output is bounded; full responses are stored.

  gru ls [dir] [-g text]       list requests (all levels): path, method, url. -g matches path or url
  gru show <req>               print the request as it would be sent. Nothing is sent
  gru run <req|dir>...         send in order. Later requests see earlier variables and cookies
  gru send <METHOD> <url>      send an ad hoc request
  gru body [id] [-p path]      print a stored response body, or one part of it (default: the last one)

  <req> is a path from the collection root, without extension: users/login

Flags
  -e <env>        environment, for every request in the call
  -v k=v          set a variable for this call (repeatable)
  -p <path>       part of the body: items[0].id
  -H 'k: v'       header (send)
  -d <text> | -d @file | -d -   body: inline, file or stdin (send). JSON bodies get the JSON content type
  --max <bytes>   body bytes to print (default 2000)
  -C <dir>        collection directory (default: nearest parent that is a collection)

Examples
  gru run users/login users/me -e staging
  gru send POST https://api.example.com/orders -d - <<'EOF'
  {"note": "it's a \"gift\""}
  EOF
  gru body r7 -p 'items[2].email'

Exit: 0 ok · 1 assertion or test failed · 2 usage · 3 not found (request, env, variable) · 4 network
      · 5 refused: unsupported feature, or script error
`

func die(code int, format string, a ...any) {
	fmt.Printf(format+"\n", a...)
	os.Exit(code)
}

func main() {
	var pos, headers, sets []string
	env, part, data, grep, dir, max := "", "", "", "", ".", 2000
	args := os.Args[1:]
	for i := 0; i < len(args); i++ {
		a := args[i]
		val := func() string {
			if i+1 >= len(args) {
				die(exitUsage, "%s needs a value. See gru --help", a)
			}
			i++
			return args[i]
		}
		switch a {
		case "-h", "--help":
			fmt.Print(help)
			return
		case "-e":
			env = val()
		case "-v":
			sets = append(sets, val())
		case "-p":
			part = val()
		case "-H":
			headers = append(headers, val())
		case "-d":
			data = val()
		case "-g":
			grep = val()
		case "-C":
			dir = val()
		case "--max":
			n, err := strconv.Atoi(val())
			if err != nil {
				die(exitUsage, "--max needs a number of bytes")
			}
			max = n
		default:
			if strings.HasPrefix(a, "-") && a != "-" {
				die(exitUsage, "unknown flag %s. See gru --help", a)
			}
			pos = append(pos, a)
		}
	}
	if len(pos) == 0 {
		fmt.Print(help)
		os.Exit(exitUsage)
	}
	cmd, pos := pos[0], pos[1:]

	root, rootErr := findRoot(dir)
	if rootErr != nil {
		if cmd != "send" {
			die(exitNotFound, "%v", rootErr)
		}
		root, _ = filepath.Abs(dir) // an ad hoc request needs no collection; its response is stored here
	}

	switch cmd {
	case "ls":
		sub := ""
		if len(pos) > 0 {
			sub = pos[0]
		}
		for _, rel := range requests(root, sub) {
			f, err := load(filepath.Join(root, rel+".yml"))
			if err != nil || f.HTTP.URL == "" {
				continue
			}
			line := fmt.Sprintf("%s  %s  %s", rel, strings.ToUpper(f.HTTP.Method), f.HTTP.URL)
			if strings.Contains(strings.ToLower(line), strings.ToLower(grep)) {
				fmt.Println(line)
			}
		}
	case "body":
		id := lastID(root)
		if len(pos) > 0 {
			id, _ = strconv.Atoi(strings.TrimPrefix(pos[0], "r"))
		}
		b, err := os.ReadFile(filepath.Join(root, ".gru", "r", strconv.Itoa(id)+".body"))
		if err != nil {
			die(exitNotFound, "no stored response r%d. The last one is r%d", id, lastID(root))
		}
		if part != "" {
			var v any
			d := json.NewDecoder(bytes.NewReader(b))
			d.UseNumber()
			if d.Decode(&v) != nil {
				die(exitUsage, "r%d is not JSON, so -p cannot be used on it", id)
			}
			v, err := pick(v, part)
			if err != nil {
				die(exitNotFound, "%v", err)
			}
			if s, ok := v.(string); ok {
				b = []byte(s)
			} else {
				b, _ = json.Marshal(v)
			}
		}
		printBody(b, max, id, part)
	case "run", "show", "send":
		st, err := newState(root, env)
		if err != nil {
			die(exitNotFound, "%v", err)
		}
		st.dry = cmd == "show"
		for _, kv := range sets {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				die(exitUsage, "-v needs k=v, got %q", kv)
			}
			st.runtime[k] = v
		}
		var targets []*Resolved
		if cmd == "send" {
			targets = []*Resolved{adhoc(pos, headers, data)}
		} else {
			if len(pos) == 0 {
				die(exitUsage, "gru %s needs a request. Try: gru ls", cmd)
			}
			all := requests(root, "")
			for _, p := range pos {
				p = strings.TrimSuffix(strings.Trim(filepath.ToSlash(p), "/"), ".yml")
				if fi, err := os.Stat(filepath.Join(root, p)); err == nil && fi.IsDir() {
					for _, rel := range requests(root, p) {
						if r, err := resolve(root, rel); err == nil && r.File.HTTP.URL != "" {
							targets = append(targets, r)
						}
					}
					continue
				}
				r, err := resolve(root, p)
				if err != nil {
					var near []string
					for _, rel := range all {
						if strings.Contains(strings.ToLower(rel), strings.ToLower(filepath.Base(p))) && len(near) < 5 {
							near = append(near, rel)
						}
					}
					if os.IsNotExist(err) {
						die(exitNotFound, "request %q not found. Close matches: %s. List all: gru ls", p, strings.Join(near, ", "))
					}
					die(exitUsage, "%v", err)
				}
				targets = append(targets, r)
			}
		}
		exit, fails, quiet := 0, 0, len(targets) > 3
		for _, t := range targets {
			res := st.runOne(t)
			if res.Exit > exit {
				exit = res.Exit
			}
			bad := res.Exit != 0
			if bad {
				fails++
			}
			if !quiet || bad {
				render(st, res, len(targets) > 1, max)
			}
		}
		if quiet {
			fmt.Printf("%d run, %d ok, %d failed\n", len(targets), len(targets)-fails, fails)
		}
		os.Exit(exit)
	default:
		die(exitUsage, "unknown command %q. See gru --help", cmd)
	}
}

// adhoc builds an in-memory request for `gru send`, so it takes the same path as a saved one.
func adhoc(pos, headers []string, data string) *Resolved {
	if len(pos) != 2 {
		die(exitUsage, "usage: gru send <METHOD> <url> [-H 'k: v'] [-d body]")
	}
	f := &File{}
	f.Info.Name, f.HTTP.Method, f.HTTP.URL = "ad hoc", pos[0], pos[1]
	f.HTTP.Auth = yaml.Node{Kind: yaml.ScalarNode, Value: "none"}
	for _, h := range headers {
		k, v, ok := strings.Cut(h, ":")
		if !ok {
			die(exitUsage, "-H needs 'name: value', got %q", h)
		}
		f.HTTP.Headers = append(f.HTTP.Headers, KV{Name: strings.TrimSpace(k), Value: yaml.Node{Value: strings.TrimSpace(v)}})
	}
	if data != "" {
		var b []byte
		var err error
		switch {
		case data == "-":
			b, err = io.ReadAll(os.Stdin)
		case strings.HasPrefix(data, "@"):
			b, err = os.ReadFile(data[1:])
		default:
			b = []byte(data)
		}
		if err != nil {
			die(exitNotFound, "cannot read the body: %v", err)
		}
		f.HTTP.Body.Type = "text"
		if json.Valid(b) {
			f.HTTP.Body.Type = "json"
		}
		f.HTTP.Body.Data = yaml.Node{Value: string(b)}
	}
	return &Resolved{Rel: "send", File: f}
}

func size(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%dB", n)
	}
	return fmt.Sprintf("%.1fKB", float64(n)/1024)
}

// printBody keeps stdout inside the budget: small bodies whole, large JSON as its shape, the rest cut.
func printBody(b []byte, max, id int, part string) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return
	}
	if len(b) <= max {
		fmt.Printf("%s\n", b)
		return
	}
	if s, ok := shape(b); ok && len(s) <= max {
		fmt.Println(s)
	} else {
		fmt.Printf("%s\n… cut at %d of %d bytes\n", b[:max], max, len(b))
	}
	hint := "items[0]"
	if part != "" {
		hint = part + "[0]"
	}
	fmt.Printf("full: .gru/r/%d.body · part: gru body r%d -p '%s' · more: --max <bytes>\n", id, id, hint)
}

func render(st *State, r Result, multi bool, max int) {
	for _, l := range r.Logs {
		fmt.Fprintln(os.Stderr, "log:", st.mask(l))
	}
	if st.dry {
		fmt.Println(r.Sent)
		return
	}
	if r.Status == "" {
		fmt.Println(r.Err)
		return
	}
	ct := r.CType
	if i := strings.IndexAny(ct, "; "); i >= 0 {
		ct = ct[:i]
	}
	if i := strings.LastIndexAny(ct, "/+"); i >= 0 {
		ct = ct[i+1:]
	}
	head := fmt.Sprintf("%s %dms %s %s r%d", r.Status, r.Ms, ct, size(len(r.Body)), r.ID)
	if multi {
		head = r.Rel + "  " + head
	}
	fmt.Println(head)
	printBody([]byte(st.mask(string(r.Body))), max, r.ID, "")
	pass := 0
	for _, c := range r.Checks {
		if c.OK {
			pass++
		}
	}
	if len(r.Checks) > 0 {
		fmt.Printf("checks %d/%d\n", pass, len(r.Checks))
	}
	for _, c := range r.Checks {
		if !c.OK {
			fmt.Printf("FAIL %s %s (%s)\n", c.Kind, c.Name, st.mask(c.Error))
		}
	}
	if r.Err != "" {
		fmt.Println(r.Err)
	}
	if r.Exit != 0 || r.Code >= 400 {
		fmt.Println("sent: " + r.Sent)
	}
}
