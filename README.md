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

Twelve jobs given to a headless agent with each tool, on a local test API (`evals/`). Three runs per job on
Haiku and Sonnet, one on Opus. Tokens are summed over the jobs.

| Model | Tool | Right | Tokens | Turns |
|---|---|---|---|---|
| Haiku | curl | 32/36 | 2,073,270 | 157 |
| Haiku | bru | 32/36 | 1,577,445 | 120 |
| Haiku | gru | 36/36 | 1,109,397 | 79 |
| Sonnet | curl | 32/36 | 1,206,414 | 111 |
| Sonnet | bru | 28/36 | 1,180,818 | 109 |
| Sonnet | gru | 36/36 | 695,078 | 65 |
| Opus | curl | 10/12 | 1,496,275 | 125 |
| Opus | bru | 11/12 | 1,265,804 | 104 |
| Opus | gru | 12/12 | 839,012 | 68 |

The jobs and gru have the same author, and the sample is small. Run them yourself: `go run ./evals -tools curl,bru,gru`.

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
