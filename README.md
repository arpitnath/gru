<p align="center">
  <img src="assets/gru-logo.png" alt="gru" width="420">
</p>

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

## Install

With Homebrew, on macOS or Linux:

```bash
brew install arpitnath/tap/gru
```

Or build it yourself. This needs Go 1.27 or later.

```bash
go build -o gru ./cmd/gru
```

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
| `gru setup [file]` | Print short instructions for an agent, or add them to a file it reads |

A request is named by its path in the collection, without the extension: `auth/login`.
Every request sent gets an id such as `r7`.

`gru --help` is short. `gru help flags` lists every flag.

## Tell your agent about it

```bash
gru setup CLAUDE.md      # or AGENTS.md
```

This adds a short block to the file: which commands to use, how to read a saved response again, and the
environments in your collection. Running it again replaces that block and leaves the rest of the file alone.
`gru setup` on its own only prints the block.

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

## Benchmarks

Measured against three other command-line API clients: [bru](https://github.com/usebruno/bruno) 4.4.0,
[Newman](https://github.com/postmanlabs/newman) 6.2.3 and [Hurl](https://hurl.dev) 8.1.0. Each tool ran the
same 60 requests with the same 63 checks, written in its own format.

### The tools on their own

One Apple-silicon Mac, a local server, timed with hyperfine over ten runs.

| | gru | Hurl | Newman | bru |
|---|---|---|---|---|
| One request with a check | 4.3 ms | 8.0 ms | 233 ms | 434 ms |
| 60 requests, server answers at once | 25 ms | 11 ms | 777 ms | 522 ms |
| 60 requests, server takes 50 ms each | 470 ms | 286 ms | 4,186 ms | 3,918 ms |
| Peak memory on the 60 requests | 19 MB | 13 MB | 165 MB | 211 MB |

- The 50 ms row has gru sending eight at a time (`--parallel 8`) and Hurl sending in parallel, which is its
  default in test mode. One at a time, both take about 3.2 seconds.
- Hurl is the fastest here. It has its own file format and no scripting, so it cannot run an existing Bruno
  or Postman collection. bru, Newman and gru can.

### With a coding agent

The same 20 tasks were given to a coding agent (Claude Sonnet) with each tool, three times each. Every tool
got the same collection in its own format and was told only its own `--help` text. A script checked each answer.

| Tool | Right answers | Tokens used | Turns |
|---|---|---|---|
| gru | 60 of 60 | 1,416,811 | 122 |
| curl | 56 of 60 | 2,162,113 | 207 |
| Hurl | 55 of 60 | 2,177,998 | 179 |
| bru | 51 of 60 | 2,469,219 | 183 |
| Newman | 51 of 60 | 2,597,930 | 157 |

Read this with care:

- The author of gru wrote 12 of the 20 tasks. The other 8 were written by a second agent that had not seen gru.
- On a smaller model (Claude Haiku), gru was right less often than curl on those 8 tasks: 18 of 24 against 24 of 24.
- No tool was given expert flags or a tuned prompt, so this is not each tool at its best.
- Three runs per task is a small sample.

The tasks, the runner and the test API are in `evals/` and `testapi/`.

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
| `assets/` | The logo and icon |

## License

MIT. `LICENSE` lists the third-party code that is included.
