# gru

A small Go CLI that runs [Bruno](https://github.com/usebruno/bruno) YAML collections, built for coding agents.
An experiment, not a product.

- Runs one request without reading the rest of the collection.
- Runs Bruno scripts, tests and assertions in an embedded QuickJS.
- Prints a short, bounded result and stores the full response in `.gru/`.

## Build

```bash
go build -o gru ./cmd/gru
```

## Use

Run from anywhere inside a collection (a folder with `opencollection.yml`).

```bash
gru find order
gru explain orders/create -e local
gru run auth/login auth/me -e local
gru send POST http://127.0.0.1:8089/v1/echo -d '{"a":1}'
gru log
gru head r2
gru body r2 -p 'items[0].id'
gru diff r7 r9
gru run sanity -e local      # many failures print grouped by cause
gru run --failed             # only what failed in the last call
```

Every request is recorded under an id such as `r7`, so `log`, `head`, `body` and `diff` answer later
questions without sending anything again. `gru --help` lists the flags and exit codes.

`demo/` is a sample collection. A local API to try things against is in `testapi/`:

```bash
go run ./testapi -port 8089
```

## Speed

One Mac, local server, measured with hyperfine.

| Case | gru | bru |
|---|---|---|
| One plain request | 3 ms | 417 ms |
| One request with an assertion, run by Bruno's own assertion code | 10 ms | 510 ms |

## With an agent

The same 20 jobs given to a headless coding agent with each tool, on a local test API (`evals/`). Each tool
gets the same 86-request collection in its own format and is told nothing but its own help text. Eight of the
jobs were written by an agent that had not seen gru. Three runs per job; tokens are summed over the jobs.

| Model | Tool | Right | Jobs not written by gru's author | Tokens | Turns |
|---|---|---|---|---|---|
| Haiku | curl | 54/60 | 24/24 | 3,078,783 | 275 |
| Haiku | Hurl | 53/60 | 19/24 | 3,351,493 | 268 |
| Haiku | Newman | 47/60 | 21/24 | 3,683,509 | 191 |
| Haiku | bru | 53/60 | 22/24 | 3,081,892 | 194 |
| Haiku | gru | 54/60 | 18/24 | 1,939,780 | 143 |
| Sonnet | curl | 56/60 | 23/24 | 2,162,113 | 207 |
| Sonnet | Hurl | 55/60 | 24/24 | 2,177,998 | 179 |
| Sonnet | Newman | 51/60 | 24/24 | 2,597,930 | 157 |
| Sonnet | bru | 51/60 | 21/24 | 2,469,219 | 183 |
| Sonnet | gru | 60/60 | 24/24 | 1,416,811 | 122 |

What it does not show: on Haiku gru is right less often than curl on the jobs its author did not write. Half
of those misses are one fault, a one-off request that may not use the collection's own secret. Switching off
any one of gru's ideas (session, programs, output budget, failure grouping) did not cost tokens on these jobs.
On a folder of 60 requests gru is slower than bru. The sample is small and the test agent could run only
listed shell commands.

```bash
go run ./evals -tools curl,bru,newman,hurl,gru   # needs BRUNO_DIR, NEWMAN and hurl
go run ./evals/report                            # one page with every session behind each number
```

## Not supported

`.bru` files, GraphQL, multipart and file bodies, OAuth2 flows other than client credentials, OAuth1, NTLM,
AWS signatures, cookies from scripts, reports.
Unsupported requests are refused, not sent differently.

## Layout

- `cmd/gru/` the command line: the only code that prints or exits
- `internal/` one package per job: `workspace`, `resolver`, `box`, `transport`, `gate`, `session`, `journal`, `runner`, `model`
- `js/` the sources of the script engine's parts and `build.sh`, which builds them from Bruno's open-source code
- `testapi/` a local API with seeded data
- `evals/` jobs and a runner that compare tools on the same tasks
- `demo/` a sample collection

## License

MIT. See `LICENSE` for third-party credits.
