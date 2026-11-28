# Harness

A minimalistic, barebones terminal AI harness for small open-weight models
(Qwen, etc.) served by a llama.cpp OpenAI-compatible endpoint. Written in Go
with **zero third-party dependencies** (stdlib only).

## Layout

```
.
├── main.go                 # wiring: api → tools → loop → tui
├── types/                  # interfaces + shared types (the contracts)
│   ├── api.go              #   ApiInterface, ChatRequest/Response, ModelInfo
│   ├── tools.go            #   ToolsInterface, ToolDef, ToolCall, ToolResult
│   ├── loop.go             #   LoopInterface, LoopForTui, Snapshot, Entry, Commands
│   └── config.go           #   Config + TOML loader
├── service/
│   ├── api/api.go          #   llama.cpp client (models, chat, stream, slots)
│   ├── tools/tools.go      #   tool discovery + execution (timeouts, JSON contract)
│   ├── loop/loop.go        #   context management + agentic loop
│   └── tui/                #   raw-terminal UI (term.go + tui.go)
├── tools-src/              #   tool sources (main.go + <tool>.json per tool)
├── harness/                #   sample harness home (config, system-context)
└── bin/harness             #   built binary (make)
```

## Interface chart

```
types.ApiInterface  ── implemented by service/api   (loop holds it)
types.ToolsInterface── implemented by service/tools (loop holds it)
types.LoopInterface ── implemented by service/loop
types.LoopForTui    ── the narrow "import" interface the TUI holds:
                        getters  Snapshot() Models()
                        actions  SubmitPrompt() SubmitCommand() Interrupt()
types.TuiInterface  ── implemented by service/tui  (main calls Start())

Wiring (main.go):
  api   ← nothing
  tools ← nothing
  loop  ← api (ApiInterface) + tools (ToolsInterface)
  tui   ← loop (LoopForTui, not the concrete loop)
```

## Harness home

By default the harness reads `~/harness` (override with `$HARNESS_HOME`):

- `config.toml` — see below
- `system-context.txt` — static system prompt (optional)
- `tools/` — one `<tool>` executable + one `<tool>.json` per tool

```
cd /path/to/project
HARNESS_HOME=./harness go run .     # or: ./bin/harness
```

## Config (`config.toml`)

| key | default | meaning |
|-----|---------|---------|
| `llama_server_url` | `host.docker.internal:9000` | base URL (http:// prepended if absent) |
| `append_thinking_to_context` | `false` | feed reasoning back into context |
| `append_raw_tool_output` | `true` | feed raw tool output (vs summary) into context |
| `default_model` | `small-qwen` | startup model |
| `default_thinking` | `medium` | `off\|low\|medium\|high` |
| `tool_timeout_seconds` | `10` | default per-tool timeout |
| `max_tool_iterations` | `8` | tool round-trip cap per prompt |
| `max_tokens` | `4096` | per-response token cap |

## TUI

- **`Ctrl-E`** — open the current prompt in `$EDITOR` (falls back to `vi`).
- Prompt starting with `:` is treated as a command; the line above the prompt
  shows autocomplete for valid commands. **Tab** completes the command word.
- While the model works, the status line shows a live timer; thinking, tool
  calls and tool outputs stream into the chat area.
- Thinking visibility toggles with `:show-thinking` / `:hide-thinking`; raw
  tool output with `:show-tools` / `:hide-tools`.
- Bottom row shows `model | context fill | thinking level`.
- Keys: `↑/↓` history, `PgUp/PgDn` scroll, `Ctrl-C` interrupt, `Ctrl-D` quit,
  `:help` for the command list.

Layout: full height minus 3 fixed bottom lines (status/autocomplete, prompt,
meta); the rest is the chat transcript.

## Tools

A tool is two files in `tools/`:

- `<name>` — an executable (`chmod +x`). It receives the tool call as JSON on
  **stdin** and writes JSON to **stdout**:
  `{"raw":"full output","summary":"short version","error":"optional"}`
  Plain text on stdout is also accepted (becomes `raw`; summary is derived).
- `<name>.json` — the model-facing definition plus optional `timeout_seconds`:
  ```json
  {
    "name": "read_file",
    "description": "Read a file...",
    "timeout_seconds": 20,
    "parameters": { "type": "object", "properties": { ... }, "required": [...] }
  }
  ```

Timeout precedence: per-call `"timeout"` argument (seconds, the model can set
it) > `<name>.json` `timeout_seconds` > `tool_timeout_seconds` > 10s. On
timeout the harness sends `SIGTERM` to the tool's whole process group, gives it
500ms to flush a final result, then sends `SIGKILL`. The bundled `shell` tool
uses that grace period to return the output produced so far (summary
`terminated`) while the result error reports `timeout after Ns`.

### Writing tools

The harness JSON-encodes the tool call and pipes it to the executable, so a
tool **must parse JSON on stdin** to recover its arguments. Do not use `sed`
or string-splitting — `>`, `&`, `"`, `\`, newlines and unicode in arguments
are all JSON-escaped and will be mangled. A real JSON parser (Go's
`encoding/json`, Python's `json`, `jq`, …) is required.

The bundled examples are tiny compiled Go programs:

```
tools-src/read_file/main.go          ->   harness/tools/read_file
tools-src/read_file/read_file.json   ->   harness/tools/read_file.json
tools-src/shell/main.go              ->   harness/tools/shell
tools-src/shell/shell.json           ->   harness/tools/shell.json
```

Rebuild them after editing with:

```sh
make tools
```

The bundled tools put the payload in `raw` and only metadata in `summary`:

- `read_file` — raw is the requested line range (`offset` is zero-based,
  `lines` defaults to 20, no truncation markers); summary is the file size in
  KB, rounded to the nearest kilobyte.
- `shell` — raw is the full combined stdout+stderr; summary is the exit code.

Because the useful output is in `raw`, the sample config sets
`append_raw_tool_output = true` so the model receives it.

(Their earlier shell-script versions are what caused the `2>&1` →
`2u003eu00261` mangling: they extracted arguments with `sed` instead of
decoding JSON.)

## Building

```sh
make                        # bin/harness + harness/tools/ (binaries and JSON)
./bin/harness               # run with HARNESS_HOME=./harness
go test ./...               # unit tests (skip live-server tests unless SMOKE=1)
SMOKE=1 go test ./...       # integration tests against the live llama server
```

`make harness` builds only the harness, and `make tools` builds only the
bundled tools and copies their JSON manifests into `harness/tools/`.

## Containers (podman)

[`Dockerfile`](Dockerfile) and [`compose.yaml`](compose.yaml) package the
harness and its tools into one image. The repo's `harness/` home (config,
system-context) and the tools built from `tools-src/` are baked in, so the
image is a complete install.

```sh
podman compose build
podman compose run --rm harness   # attached TUI
# docker: docker compose build && docker compose run --rm harness
```

> **Do not use `docker compose up` / `podman compose up`.** `up` attaches the
> container through the log collector instead of a terminal: every row of the
> TUI gets prefixed (`[harness] | …`, or `harness-1  | …` under Docker) and
> keystrokes are not forwarded. That turns the full-screen UI into an endless
> stream of prefixed escape sequences. `run --rm` (or `exec -it` into a running
> container) is the only supported way to start it. The harness refuses to start
> with a clear message when stdin/stdout is not a TTY.

`podman-compose build` / `podman-compose run --rm harness` are drop-in
equivalents if your podman lacks the `compose` provider. To run the tools
against another project: `HARNESS_WORKSPACE=~/src/app podman compose run --rm
harness`.

- **Workspace** — `${HARNESS_WORKSPACE:-.}` is mounted at `/work`, the
  container's working directory. `read_file` and `shell` only see that tree.
- **Llama server** — the container reaches the host as
  `host.docker.internal`, wired up with `extra_hosts: host-gateway`. Start
  llama-server with `--host 0.0.0.0 --port 9000`; if it must stay on
  `127.0.0.1`, add `network_mode: host` to the service (Linux only) and point
  `llama_server_url` at `127.0.0.1:9000`.
- **Config** — to change `config.toml` or a tool without rebuilding, uncomment
  the `./harness:/harness:ro,z` volume in the compose file. Otherwise edit and
  run `podman compose build`.
- **Users** — the container runs as root inside a user namespace. Rootless
  podman maps that to you, so files written under `/work` keep your ownership;
  under Docker they would be root-owned.
- **Transfer** — copy `compose.yaml`, `Dockerfile`, `.dockerignore`, `go.mod`,
  `main.go`, `types/`, `service/`, `tools-src/` and `harness/`, then
  `podman compose build && podman compose run --rm harness`.
  Or move the finished image:
  `podman save localhost/harness:latest | ssh host podman load`.

## Notes

- `small-qwen` / `big-qwen` are server-side aliases; `:models` lists them and
  their context windows. The context fill shown is the **server's** actual
  window (`/slots`), not the model's theoretical maximum.
- Thinking strength maps to `reasoning_effort`; `off` sets `enable_thinking`,
  which a server with `--reasoning on` may ignore.
