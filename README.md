# gru

A small Go CLI that runs [Bruno](https://github.com/usebruno/bruno) YAML collections, built for coding agents.
An experiment, not a product.

- Runs one request without reading the rest of the collection.
- Runs Bruno scripts, tests and assertions in an embedded QuickJS.
- Prints a short, bounded result and stores the full response in `.gru/`.

## Build

```bash
cd gru && go build -o gru .
```

## Use

Run from anywhere inside a collection (a folder with `opencollection.yml`).

```bash
gru ls
gru run try/login try/me -e Local
gru show try/me -e Local
gru send POST http://localhost:8081/api/echo/json -d '{"a":1}'
gru body -p 'items[0].id'
```

`gru --help` lists the flags and exit codes.

`demo/` is a sample collection. Its requests expect Bruno's test server on port 8081
(`packages/bruno-tests` in the Bruno repo, `node .`).

## Speed

One Mac, local server, measured with hyperfine.

| Case | gru | bru |
|---|---|---|
| One plain request | 4 ms | 417 ms |
| Two requests with scripts, tests and assertions | 18 ms | 593 ms |

## Not supported

`.bru` files, GraphQL, multipart and file bodies, OAuth, sessions between calls, reports,
and most of the `bru.*` script API. Unsupported requests are refused, not sent differently.

## Layout

- `gru/` the source
- `demo/` a sample collection
- `agent-cli-architecture.md` the design notes

## License

MIT. See `LICENSE` for third-party credits.
