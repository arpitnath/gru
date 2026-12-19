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
