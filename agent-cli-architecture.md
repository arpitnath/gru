# An agent-first CLI for Bruno collections

Draft, 2026-12-18. Name: `gru`. Separate repo, Go.

## Conclusion

Build one static Go binary that runs Bruno collections for coding agents. Go does the I/O. Bruno's own
JavaScript, running in an embedded QuickJS, decides what scripts, assertions and tests mean. Output is a small,
bounded view of a response that is always stored in full.

## The problem

An agent pays for an API call in turns and tokens first, milliseconds second. Today:

| | Time per call | Memory | What the agent reads |
|---|---|---|---|
| `bru` 4.4.0 | 474 ms | 216 MB | 976 bytes of tables, none of the response |
| `curl` | 5 ms | 4 MB | the whole response, unbounded, no assertions, no saved request |

- `bru` parses every file in the collection to run one, must be run from the collection root, and has no
  machine-readable stdout.
- `curl` leaves nothing behind for the team, makes the agent carry tokens through its own context, and breaks on
  shell quoting.
- Agent harnesses cut long output (Codex about 10k tokens; Cursor 20k characters).

Measured on one machine (macOS arm64, local plain HTTP, no TLS).

## What must always stay true

1. **Match or refuse.** A request is sent exactly as Bruno would send it, or not sent, with the reason named.
2. **Bounded output, nothing lost.** stdout never exceeds its budget. The full response is always on disk.
3. **Never waits on a person.** No prompts. Every call ends within its timeout.
4. **Secrets are never printed.** Secret variables and captured values are masked in everything shown.
5. **Running does not change the collection.** Files change only when the caller asks (`--save`).
6. **Cost does not grow with the collection.** One request reads its own file, its ancestors, the root files
   and one environment.

Each of these becomes a test before the code it guards.

## Shape

```
argv ─► collection ─► vars ─► [script] ─► http ─► [script] ─► store ─► render
        lazy read     scopes   QuickJS     net/    asserts,    bodies,   bounded
        YAML                   on demand   http    tests       session   stdout
```

- **YAML (OpenCollection) first.** Decided by Arpit, 2026-12-18. Request files are plain YAML, so step 1 needs
  a YAML library and no grammar port. `.bru` comes later, or never if collections are converted instead.
- **One process per call.** A Go binary starts in about 3 ms, so there is nothing for a daemon to save.
- **QuickJS only when needed.** `modernc.org/quickjs` (pure Go, ES2023). Loaded when a request, or a folder above
  it, has a script, test, assertion or captured variable.
- **Bruno's library bundle, reused as is.** The 394 KB bundle Bruno ships for its safe sandbox is precompiled to
  bytecode at build time. Only the host side of `bru`, `req` and `res` is written in Go.
- **`net/http` for transport.** Auth in the first version: basic, bearer, API key, OAuth2 client credentials.

Proofs (throwaway programs): Go with no scripts, 3.3 ms and 11 MB. Go with QuickJS, Bruno's bundle and an async
test script, 8.3 ms and 22 MB. QuickJS on WebAssembly took 57 to 68 ms and was dropped.

## Who owns what

| State | Owner | Notes |
|---|---|---|
| Requests, folders, environments | The collection files | `gru` reads; writes only on `--save` |
| Cookies, runtime variables, tokens | A named session in `.gru/` | Kept only with `-s`; read, merge, write under a lock |
| Responses | `.gru/r/` | One file per response, never rewritten, oldest pruned |

`.gru/` sits in the collection root and ignores itself in git. It is inside the workspace because agent sandboxes
only allow writes there and in temp.

## The contract

This is the whole help text. It was tried on two fresh agents with eight tasks; both completed all eight, and
their stumbles are fixed below (response ids were `#7`, which a shell reads as a comment; captured tokens were
printed; flag combinations needed examples).

```
gru — run Bruno API collections. Output is bounded; full responses are stored.

  gru ls [dir] [-g text]        list requests (all levels): path, method, url. -g matches path or url
  gru show <req>                print the request as it would be sent. Nothing is sent
  gru run <req|dir>...          send in order. Later requests see earlier variables and cookies
  gru send <METHOD> <url>       send an ad hoc request
  gru body [id] [-p path]       print a stored response body, or one part of it (default: the last one)

  <req> is a path from the collection root, without extension: users/login

Flags
  -e <env>        environment, for every request in the call
  -v k=v          set a variable for this call (repeatable)
  -s <name>       session: keep cookies and variables for later calls. Without it nothing is kept
  --set k=<path>  keep part of the response as variable k. Its value is masked in all output
  -p <path>       part of the body, as in Bruno's res(): items[0].id
  -H 'k: v'       header (send)
  -d <text> | -d @file | -d -   body: inline, file or stdin (send). JSON bodies get the JSON content type
  --save <req>    also save the ad hoc request, with headers and body, into the collection (send)
  --max <bytes>   body bytes to print (default 2000)
  -o json         machine-readable result
  -C <dir>        collection directory (default: nearest parent that is a collection)

Examples
  gru run users/login users/me -e staging                  # one call, shared state
  gru run users/login -s a --set token=access_token        # token kept, never shown
  gru run users/me -s a
  gru send POST https://api.example.com/orders --save orders/create -d - <<'EOF'
  {"note": "it's a \"gift\""}
  EOF
  gru body r7 -p 'items[2].email'

Exit: 0 ok · 1 assertion or test failed · 2 usage · 3 not found (request, env, variable) · 4 network
      · 5 refused: unsupported feature, or script error
```

What a call prints:

```
200 OK 41ms json 48.2KB r7
{items:[200×{id,name,email,roles:[…]}],next:"…",total:200}
full: .gru/r/7.body · part: gru body r7 -p 'items[0]'
```

- A body under the budget prints whole. A larger JSON body prints its shape.
- On a failed assertion or a 4xx/5xx, the request line that was actually sent is added, secrets masked.
- A folder run prints one summary line and then only the failures.
- Errors say what is wrong and list the valid choices: `env "stagin" not found. Environments: local, staging, prod`.

Frozen once shipped: the exit codes and the `-o json` schema. The text form is for reading and may improve.

## How it fails

| Failure | Decision |
|---|---|
| Two calls on one session at once | Read, merge, write under a file lock |
| Token refresh from two calls | One refreshes under the lock, the other reuses |
| Slow or dead server | Default 30 s timeout, exit 4, nothing retried |
| Unsupported auth, `bru.*` function, or developer-mode `require` | Exit 5 before sending, feature named |
| Script throws | Exit 5, results so far shown |
| Response larger than the budget | Shape printed, full body stored |
| Script asks to persist a variable to a file | Kept in the session, not written to the collection |

## Shapes that lost

- **Slim the existing Node CLI and add an agent output mode.** No compatibility risk and far less work. It
  lost on a measured floor: Bruno's parser plus `fetch` alone is 113 ms, and it needs Node installed. It wins if
  the script bridge turns out leaky in step 2.
- **A long-lived daemon.** It lost because no agent sandbox documents a background process as dependable.
- **Agent-only, no JavaScript.** It lost once the engine measured at about 1 ms: there is no speed to buy by
  giving up existing collections.

## Not building

Reading `.bru` in the first version. Import, docs generation, HTML and JUnit reports, gRPC, WebSocket, developer-mode sandbox with npm modules,
iteration data files, an MCP server. NTLM, digest, SigV4, OAuth1, EdgeGrid and PAC proxies wait until asked for.

## Steps, and where each can be turned back

0. **The two harnesses, before the CLI.** A task set an agent solves with `curl`, `bru` and `gru`, counting
   turns and tokens. A differential runner that sends Bruno's YAML fixture requests through `bru` and `gru` and
   compares results: 354 request files, 187 of them with scripts, tests or assertions.
1. **Run one request with no scripts.** Parser, variables, HTTP, store, output. Turn back: nothing is shipped.
2. **Assertions, tests and scripts through QuickJS.** Host functions added in order of fixture use; the rest
   refuse. Turn back: if fixture agreement stalls, fall back to the slimmed Node shape with the same contract.
3. **Chains, sessions, `--set`, `body`.**
4. **`send`, `--save`, `ls`, `show`.**

## How we will know it worked

- Fixture agreement: every YAML fixture request gives the same pass or fail as `bru`, or a named refusal.
- Overhead per call: at most 10 ms.
- Agent tasks: fewer turns and fewer tokens than `curl` and than `bru` on the same task set. The target is set
  when the harness gives its first baseline.

## Not proven yet

- The Go side of `bru`, `req` and `res` (about 115 functions, about 2,900 lines in Bruno today) is sized, not tried.
- Bruno uses quickjs-emscripten; this is a different QuickJS build. Differences are unknown until step 2.
- TLS cost, Linux and Windows are unmeasured.
- How often real collections use scripts is unknown; no public data exists.
- `.bru` is not read. The repo has 705 `.bru` fixture requests that the comparison will not cover until it is.
- Whether a `.bru` collection can be converted to YAML by existing Bruno tooling was not checked.

## Still open, and whose call

- Who can say no to this, and reads it before the build. (Arpit)
