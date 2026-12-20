// Command gru runs Bruno YAML collections for coding agents: small bounded output, full exchanges stored.
package main

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/arpitnath/gru/internal/gate"
	"github.com/arpitnath/gru/internal/model"
)

const (
	evalLine = `  gru eval <file|->            run a program: JavaScript that calls requests and returns one value
`
	limitLine = `  --limit <time>  how long a program may run (default 30s)
`
	evalExample = `  gru eval count.js -e local     # count.js holds the two lines below. gru eval - reads them from stdin
    const list = await run('orders/list', {status: 'shipped', page: 1});
    return list.body.items.filter(o => o.total > 500).length;
`
	programNote = `In a program: run(path, variables), send(method, url, {headers, body}), exchange(id), sleep(ms),
expect and assert. Each returns {id, status, headers, body, ms, passed, checks}. Only the returned value is printed.

`
)

const shapeFirstNote = `

A response body is never printed as it came. You get its outline: the keys, the numbers, and the length of
each text. To see values, name them with -p <path> (repeatable) on run and send, or later with
gru body <id> -p <path>. A value you named is printed as it is.

`

const help = `gru — run Bruno API collections (YAML). Output is bounded; every exchange is stored.

Look (no network, nothing changed)
  gru find [words]             list requests: path, method, url, the variables each needs and sets
  gru explain <request>        the request as it would be sent. Nothing is sent
  gru log [words]              recent exchanges, newest first
  gru head <id>                status and headers of an exchange
  gru body [id] [-p path]      a stored response body, or one part of it (default: the last one)
  gru diff <id> [id]           what differs between two exchanges (one id: against the last passing one)
  gru state                    what gru is keeping between calls: variables, cookies, what was created

Act
  gru run <request|folder>...  send in order. Later requests see earlier variables and cookies
  gru send <METHOD> <url>      send an ad hoc request
` + evalLine + `  gru reset                    forget what is kept between calls

  <request> is a path from the collection root, without extension: users/login
  <id> is an exchange id as printed, such as r7

Flags
  -e <env>        environment, for every request in the call
  -v k=v          set a variable (repeatable). Variables, cookies and what scripts set are kept for later calls
  -s <name>       use a named session, apart from the default one
  --fresh         ignore what is kept, for this call
  --failed        with run: only the requests that failed in the last call
  --parallel <n>  with run: send up to n requests at once. Only neighbours that read and run no script go
                  together; writes and scripted requests keep their place
  -p <path>       only this part of a body: items[0].id (repeatable). On run and send it prints the named
                  values in place of the body
  -x '<check>'    a check for this call, written as in a collection: -x 'res.status eq 200' (repeatable)
  -H 'k: v'       header (send)
  -d <text> | -d @file | -d -   body: inline, file or stdin (send). JSON bodies get the JSON content type
  --max <bytes>   body bytes to print (default 2000). One call never prints more than 8000 bytes
  -o json         machine-readable result, without bodies
` + limitLine + `  --until '<check>'  with run: send the last request again until the check holds, waiting --every <time>
                  (default 1s) between tries, for at most --limit (default 2m): --until 'res.body.status eq done'
  --follow v=<path>  with run: after each response set variable v from <path> and send again, until there is
                  no value there: --follow page=res.body.next
  --count <path>  with run: count the items of the list at <path>, over every page followed. Add
                  --where '<field> <op> <value>' (repeatable) to count only matching items
  --insecure      do not verify TLS certificates
  --expand-runtime  fill {{references}} inside values set while running, as Bruno does. Off by default,
                  because such a value may be text that came from a response
  -C <dir>        collection folder (default: the nearest one at or above the current folder)

Examples
  gru run users/login users/me -e staging
  gru send POST https://api.example.com/orders -d - <<'EOF'
  {"note": "it's a \"gift\""}
  EOF
  gru body r7 -p 'items[2].email'
  gru log orders
` + evalExample + `
` + programNote + `Secrets never appear in output. A human can limit what gru may do in ~/.config/gru/policy.yml:
read-only environments, allowed and denied hosts, which hosts a secret may go to, a ceiling on requests.

Exit: 0 ok · 1 a check failed · 2 usage · 3 not found · 4 network · 5 refused or script error
      · 6 blocked by the policy: nothing was sent, and only a human can change that
`

type options struct {
	command   string
	args      []string
	env       string
	variables map[string]any
	parts     []string
	headers   []string
	data      string
	dir       string
	max       int
	insecure  bool
	checks    []model.Assertion
	json      bool
	expand    bool
	limit     time.Duration
	policy    string
	session   string
	fresh     bool
	failed    bool
	parallel  int
	until     *model.Assertion
	every     time.Duration
	limitSet  bool
	follow    string
	count     string
	where     []model.Assertion
}

func parse(args []string) (options, error) {
	o := options{dir: ".", max: 2000, variables: map[string]any{}, limit: 30 * time.Second, every: time.Second, parallel: 1}
	for i := 0; i < len(args); i++ {
		flag := args[i]
		value := func() (string, error) {
			if i+1 >= len(args) {
				return "", model.Problemf(model.Usage, "%s needs a value", flag).WithFix("See gru --help")
			}
			i++
			return args[i], nil
		}
		var v string
		var err error
		switch flag {
		case "-h", "--help":
			o.command = "help"
			return o, nil
		case "--insecure":
			o.insecure = true
		case "--expand-runtime":
			o.expand = true
		case "--fresh":
			o.fresh = true
		case "--failed":
			o.failed = true
		case "-s":
			o.session, err = value()
		case "-e":
			o.env, err = value()
		case "-p":
			if v, err = value(); err == nil {
				o.parts = append(o.parts, v)
			}
		case "-d":
			o.data, err = value()
		case "-C":
			o.dir, err = value()
		case "-x", "--until", "--where":
			if v, err = value(); err == nil {
				fields := strings.Fields(v)
				if len(fields) < 2 {
					return o, model.Problemf(model.Usage, "%s needs an expression and an operator, got %q", flag, v).WithFix("Example: %s 'res.status eq 200'", flag)
				}
				check := model.Assertion{Expression: fields[0], Operator: fields[1], Value: strings.Join(fields[2:], " ")}
				switch flag {
				case "-x":
					o.checks = append(o.checks, check)
				case "--until":
					o.until = &check
				default:
					o.where = append(o.where, check)
				}
			}
		case "--every":
			if v, err = value(); err == nil {
				if o.every, err = time.ParseDuration(v); err != nil {
					return o, model.Problemf(model.Usage, "--every needs a duration such as 500ms or 5s, got %q", v)
				}
			}
		case "--follow":
			o.follow, err = value()
		case "--count":
			o.count, err = value()
		case "-o":
			if v, err = value(); err == nil {
				if v != "json" {
					return o, model.Problemf(model.Usage, "-o accepts only json, got %q", v)
				}
				o.json = true
			}
		case "-H":
			if v, err = value(); err == nil {
				o.headers = append(o.headers, v)
			}
		case "-v":
			if v, err = value(); err == nil {
				name, val, ok := strings.Cut(v, "=")
				if !ok {
					return o, model.Problemf(model.Usage, "-v needs name=value, got %q", v)
				}
				o.variables[name] = val
			}
		case "--parallel":
			if v, err = value(); err == nil {
				if o.parallel, err = strconv.Atoi(v); err != nil || o.parallel < 1 {
					return o, model.Problemf(model.Usage, "--parallel needs a number of 1 or more, got %q", v)
				}
			}
		case "--limit":
			if v, err = value(); err == nil {
				if o.limit, err = time.ParseDuration(v); err != nil {
					return o, model.Problemf(model.Usage, "--limit needs a duration such as 30s or 2m, got %q", v)
				}
				o.limitSet = true
			}
		case "--max":
			if v, err = value(); err == nil {
				if o.max, err = strconv.Atoi(v); err != nil {
					return o, model.Problemf(model.Usage, "--max needs a number of bytes, got %q", v)
				}
			}
		default:
			if strings.HasPrefix(flag, "-") && flag != "-" {
				return o, model.Problemf(model.Usage, "unknown flag %s", flag).WithFix("See gru --help")
			}
			o.args = append(o.args, flag)
		}
		if err != nil {
			return o, err
		}
	}
	if len(o.args) == 0 {
		return o, model.Problemf(model.Usage, "no command given").WithFix("See gru --help")
	}
	o.command, o.args = o.args[0], o.args[1:]
	return o, nil
}

// exitCode is the one place a problem's class becomes gru's exit code.
func exitCode(err error) int {
	var p *model.Problem
	if errors.As(err, &p) {
		return int(p.Class)
	}
	if err != nil {
		return int(model.Refused)
	}
	return 0
}

// app is gru as started: where the human-owned policy file is, and which of its ideas are switched off.
// Switching one off is for measuring what it is worth (GRU_WITHOUT=session,programs,budget,grouping).
type app struct {
	policy  string
	without []string
	// shapeFirst is a way of printing under trial (GRU_SHAPE_FIRST=1): a response is shown as its outline,
	// and its values only where the caller names a path.
	shapeFirst bool
}

func (a app) run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	o, err := parse(args)
	o.policy = a.policy
	off := func(idea string) bool { return slices.Contains(a.without, idea) }
	if err == nil {
		v := &view{out: stdout, err: stderr, max: o.max, left: invocationBudget, json: o.json, flat: off("grouping"), shapeFirst: a.shapeFirst}
		if off("budget") {
			v.max, v.left = math.MaxInt, math.MaxInt
		}
		o.fresh = o.fresh || off("session")
		defer v.close()
		command, known := commands[o.command]
		known = known && !(o.command == "eval" && off("programs"))
		switch {
		case o.command == "help" && off("programs"):
			fmt.Fprint(stdout, strings.NewReplacer(evalLine, "", limitLine, "", evalExample, "", programNote, "").Replace(help))
			return 0
		case o.command == "help" && a.shapeFirst:
			fmt.Fprint(stdout, strings.Replace(help, "\n\n", shapeFirstNote, 1))
			return 0
		case o.command == "help":
			fmt.Fprint(stdout, help)
			return 0
		case !known:
			err = model.Problemf(model.Usage, "unknown command %q", o.command).WithFix("See gru --help")
		default:
			err = command(o, stdin, v)
		}
	}
	var printed silent
	if errors.As(err, &printed) {
		return int(printed)
	}
	if err != nil {
		fmt.Fprintln(stdout, err)
	}
	return exitCode(err)
}

func main() {
	os.Exit(app{policy: gate.DefaultPolicyPath(), without: strings.Split(os.Getenv("GRU_WITHOUT"), ","), shapeFirst: os.Getenv("GRU_SHAPE_FIRST") != ""}.run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
