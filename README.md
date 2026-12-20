# gru

A command-line API client for coding agents. It runs [Bruno](https://github.com/usebruno/bruno) collections
written in YAML.

This is a personal experiment, not a product, and not a Bruno project.

## What it does

- Runs a request, a list of requests, or a folder.
- Prints a short result. The full response is saved and can be read again by its id.
- Runs the collection's scripts, tests and assertions with Bruno's own code.
- Keeps variables and cookies between calls, so a login in one call is used by the next.
- Shows what each request needs before you send it.
- Lets a person set limits the agent cannot change through gru, such as a read-only environment.

## Build

```bash
go build -o gru ./cmd/gru
```

Needs Go 1.27 or later.

## Try it

The repository has a small test API. Start it, write its collection to a folder, and run requests there.

```bash
go run ./testapi -port 8089 &
go run ./testapi -write-collection try -host http://127.0.0.1:8089
cd try
export EVAL_API_KEY=key_eval_123 EVAL_PASSWORD=pw_eval_456

gru find login
gru run auth/login auth/me -e local
gru run customers/get -e local -v customer_id=cus_7 -p country
gru run sanity -e local
gru log
```

`-e` picks the environment. `-v` sets a variable. `-p` prints one value from the response in place of the body.

## Commands

| Command | What it does |
|---|---|
| `gru find [words]` | List requests, with the variables each needs and sets |
| `gru explain <request>` | Show the request as it would be sent. Sends nothing |
| `gru run <request or folder>...` | Send, in order |
| `gru send <METHOD> <url>` | Send a request that is not in the collection |
| `gru body [id]`, `gru head <id>` | Read a saved response again |
| `gru log` | Recent requests, newest first |
| `gru diff <id> [id]` | What differs between two responses |
| `gru state`, `gru reset` | Show or clear what is kept between calls |
| `gru eval <file>` | Run a short JavaScript program that makes several requests and returns one answer |

A request is named by its path in the collection, without the extension: `auth/login`.
Every request sent gets an id such as `r7`.

`gru --help` is short. `gru help flags` lists every flag.

## More examples

```bash
# Check something about the response
gru run health -e local -x 'res.status eq 200'

# Send the reads of a folder eight at a time
gru run sanity -e local --parallel 8

# Run again only what failed last time
gru run --failed

# Wait for a job to finish
gru run jobs/start jobs/status -e local --until 'res.body.status eq done'

# Go through every page and count the matching items
gru run orders/list -e local -v status=shipped -v page=1 \
  --follow page=res.body.next --count items --where 'total gt 500'
```

## Limits set by a person

gru reads `~/.config/gru/policy.yml` if it exists. gru never writes this file.

```yaml
environments:
  prod:
    methods: [GET, HEAD]     # prod is read-only
hosts:
  deny: [internal.example.com]
ceiling: 200                 # most requests in one call
```

Without the file, these rules still apply:

- A secret is sent only to the host its request was written for.
- Secrets are hidden in what gru prints and in the request it saves. A response body is saved as it was received.
- Cloud metadata addresses are blocked.

A request that breaks a rule is not sent, and gru exits with code 6.

This is not a sandbox. An agent that can run other programs can go around gru.

## Speed

One Mac, a local server, measured with hyperfine.

| Case | gru | bru |
|---|---|---|
| One request with a check | 3.6 ms | 452 ms |
| A folder of 60 requests | 23 ms | 526 ms |

## Not supported

- `.bru` files and Postman files. Only Bruno's YAML format is read.
- GraphQL, gRPC and WebSocket requests.
- Multipart and file bodies.
- OAuth2 flows other than client credentials, OAuth1, NTLM and AWS signatures.
- Cookies set from scripts, and reports.

A request gru cannot run correctly is refused with a message. It is never sent in a different way.

## How it relates to Bruno

gru reads Bruno's collection format and runs Bruno's own script and assertion code, built from the
open-source Bruno repository. Its results are compared against Bruno's command-line tool, `bru`, in the tests.
Everything else is written for this project.

## Layout

| Folder | Holds |
|---|---|
| `cmd/gru/` | The command line |
| `internal/` | One package per job: reading the collection, filling in variables, running scripts, sending, the limits, and what is saved |
| `js/` | The script that builds Bruno's code into the binary |
| `testapi/` | The local test API |
| `evals/` | Jobs and a runner for comparing tools on the same tasks |
| `compare/` | Tests that compare gru with `bru` |
| `demo/` | A sample collection |

## License

MIT. `LICENSE` lists the third-party code that is included.
