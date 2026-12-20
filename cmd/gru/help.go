package main

import (
	"strings"

	"github.com/arpitnath/gru/internal/model"
)

// short is what gru prints for --help. It is what an agent is given to work from and is read again on
// every turn, so it holds only what most calls need; the rest is one "gru help <topic>" away.
const short = `gru — run Bruno API collections (YAML). Output is bounded; every exchange is stored as r<n>.

  gru find [words]                 list requests: path, method, url, the variables each needs and sets
  gru explain <request> -e <env>   the request as it would be sent. Nothing is sent
  gru run <request|folder>... -e <env> [-v k=v]...   send in order. Later ones see earlier variables
  gru send <METHOD> <url> [-H 'k: v'] [-d <json>]    send a request that is not in the collection
  gru body [id] -p <path>          a value from a stored response: gru body r7 -p 'items[0].id'
  gru log | head <id> | diff <id> [id] | state       look again at what happened, without sending
` + shortEval + `  gru setup [file]                 print how an agent should use gru, or add it to CLAUDE.md or AGENTS.md

  -p <path>         print only this value of the response (repeatable): -p 'items[0].id'
  -x '<check>'      check this call: -x 'res.status eq 200'
  --until '<check>' send the last request again until it holds: --until 'res.body.status eq done'
  --follow v=<path> --count <path> --where '<field> <op> <value>'   go through pages and count matches

<request> is a path from the collection root, without extension: users/login.
Variables, cookies and what scripts set are kept between calls. Secrets never appear in output.
More: gru help run | look | ` + shortEvalTopic + `flags | policy | all
Exit: 0 ok · 1 a check failed · 2 usage · 3 not found · 4 network · 5 refused · 6 blocked by policy
`

const (
	shortEval = `  gru eval <file>                  a program: several requests, one answer. See: gru help eval
`
	shortEvalTopic = "eval | "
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

const full = `gru — run Bruno API collections (YAML). Output is bounded; every exchange is stored.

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
  gru setup [file]             print short instructions for an agent, or add them to a file it reads, such as
                               CLAUDE.md or AGENTS.md. Run again, it replaces only its own block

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

// between is the part of the full help from one heading up to another.
func between(from, to string) string {
	start := strings.Index(full, from)
	end := len(full)
	if to != "" {
		end = start + strings.Index(full[start:], to)
	}
	return full[start:end]
}

// topicOf is the help topic that covers a command.
var topicOf = map[string]string{
	"run": "run", "send": "run", "reset": "run", "setup": "run", "eval": "eval",
	"find": "look", "explain": "look", "log": "look", "head": "look", "body": "look", "diff": "look", "state": "look",
}

// helpFor is the help text for what was asked: nothing, a topic, or a command.
func helpFor(args []string, programsOff, shapeFirst bool) (string, *model.Problem) {
	withoutPrograms := strings.NewReplacer(evalLine, "", limitLine, "", evalExample, "", programNote, "", shortEval, "", shortEvalTopic, "")
	text := short
	if len(args) > 0 {
		topic := args[0]
		if covering, isCommand := topicOf[topic]; isCommand {
			topic = covering
		}
		switch {
		case topic == "all":
			text = full
		case topic == "look":
			text = between("Look (", "Act\n")
		case topic == "run":
			text = between("Act\n", "Examples\n") + between("Examples\n", evalExample)
		case topic == "flags":
			text = between("Flags\n", "Examples\n")
		case topic == "eval" && !programsOff:
			text = evalLine + limitLine + "\nExample\n" + evalExample + "\n" + programNote
		case topic == "policy":
			text = between("Secrets never", "")
		default:
			return "", model.Problemf(model.Usage, "no help topic %q", args[0]).WithFix("Topics: run, look, eval, flags, policy, all")
		}
	}
	if programsOff {
		text = withoutPrograms.Replace(text)
	}
	if shapeFirst && (len(args) == 0 || args[0] == "all") {
		text = strings.Replace(text, "\n\n", shapeFirstNote, 1)
	}
	return text, nil
}
