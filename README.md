# subc

One local server that lets any app use the LLM **subscriptions you already
pay for**. It signs you in itself and keeps the credential — no vendor CLI
needs to be installed, and nothing has to be logged in beforehand.

It speaks three wire formats at once, on one port:

| Format | Routes |
|---|---|
| Accounts | `GET /auth` (sign-in page), `/auth/status` |
| Help | `GET /help` (model list, copy-paste URLs, test box) |
| OpenAI | `POST /v1/chat/completions`, `GET /v1/models` |
| Anthropic | `POST /v1/messages` |
| Ollama | `POST /api/chat`, `POST /api/generate`, `GET /api/tags`, `/api/show`, `/api/version`, `/api/ps` |

Default bind is `127.0.0.1:11434` — Ollama's port — so anything already
pointed at a local Ollama finds it with no reconfiguration.

## Quick start

macOS / Linux:

```sh
./start.sh           # builds if needed, starts in the background
```

Windows:

```bat
start.bat
```

By default subc uses port 11434. If something else already holds it (a real
Ollama, say), subc takes the next free port and prints the address it chose.
To pin one, use `./start.sh --port 8080` (or `SUBC_PORT=8080`); a port you name
yourself is never replaced, so if it is busy the start fails and says why.
`status.sh` and `stop.sh` follow whichever port is in use.

Then open <http://127.0.0.1:11434/auth> and press **Connect** to sign in.
That is the whole setup — no vendor CLI, nothing to log into first.

| | macOS / Linux | Windows |
|---|---|---|
| start | `./start.sh` | `start.bat` |
| stop | `./stop.sh` | `stop.bat` |
| check | `./status.sh` | `status.bat` |
| watch the log | `tail -f logs/subc.log` | `Get-Content logs\subc.log -Wait` |

`make start` / `make stop` / `make status` / `make logs` do the same on
macOS and Linux.

Useful flags: `./start.sh --foreground` runs it in the terminal instead;
`--rebuild` forces a fresh build; anything after `--` is passed to
`subc serve` (e.g. `./start.sh -- --debug`).

Prefer the command line for sign-in? `./subc login codex`, `./subc auth`,
`./subc logout codex`.

## Logs

| File | What it holds |
|---|---|
| `logs/subc.log` | the server log — requests, sign-ins, upstream errors |
| `logs/subc.crash.log` | anything the process wrote before logging started, and panics |
| `run/subc.pid` | the running process id, used by the stop script |

`subc.log` rotates at 10 MB keeping three generations (`.1`, `.2`, `.3`), and
appends across restarts, so the reason a previous run stopped is still there.
A clean stop logs `stopped cleanly` — if that line is missing, it crashed, and
`subc.crash.log` is where to look.

Set `log_file`, `log_max_mb` and `log_keep` in the config to change any of
this, or pass `--log PATH` directly.

Once it is running, `http://127.0.0.1:11434/help` (or whichever port it printed)
is a page that lists every model name, gives the URLs to paste into an app, and
lets you send a test message. `./start.sh --open` opens it for you, and
`./subc models` (add `--json` for scripts) lists the same names in a terminal.

Point an app at it:

```sh
# OpenAI-style
export OPENAI_BASE_URL=http://127.0.0.1:11434/v1
export OPENAI_API_KEY=unused

curl http://127.0.0.1:11434/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{"model":"codex/gpt-5","messages":[{"role":"user","content":"hi"}]}'
```

## Model names

Three forms resolve, in this order:

- `codex/gpt-5` — explicit provider prefix, always unambiguous
- `gpt-4o` — an alias you configured
- `gpt-5` — a bare name, matched across every provider

`GET /v1/models` and `GET /api/tags` list everything servable.

## Configuration

```sh
./subc init          # writes ~/.config/subc/config.json
```

JSON with `//` comments allowed. The parts that matter:

```jsonc
{
  "listen": "127.0.0.1:11434",
  "api_key": "",                 // required if listen is not loopback
  "credentials_path": "",        // default ~/.config/subc/credentials.json
  "log_file": "",                // start.sh/start.bat set this to logs/subc.log
  "providers": [
    { "type": "codex" },
    { "type": "anthropic" },
    {
      "type": "subprocess",      // for a CLI with no mapped HTTP endpoint
      "name": "gemini",
      "command": "gemini",
      "args": ["-m", "{{model}}", "-p", "{{prompt}}"],
      "strip_ansi": true,
      "models": [{ "id": "gemini-2.5-pro" }]
    }
  ],
  "aliases": { "gpt-4o": "codex/gpt-5" }
}
```

## How it works

```
  client (any wire format)
        |
  api/openaiapi · api/anthropicapi · api/ollamaapi     translate in
        |
  core.Request  ──────────────────────────────────►   one canonical form
        |
  provider.Registry                                    resolve model -> adapter
        |
  provider/codex · provider/anthropic · provider/subproc
        |
  core.Stream (one event vocabulary)  ─────────────►   translate out
```

Everything is streaming internally. A non-streaming request is the same
stream, collected. That is why the three surfaces stay consistent: there is
one code path, not six.

Sign-in is the server's own job. `subc login` (or the `/auth` page) runs the
provider's OAuth authorization-code flow with PKCE, catches the redirect on the
loopback port that provider registered, exchanges the code, and stores the
result in `~/.config/subc/credentials.json` (mode 600). Tokens are refreshed
automatically, single-flight — a burst of requests on an expired token produces
one refresh, not fifty.

If a vendor CLI *is* installed and logged in, its credential is used as a
fallback, refreshed in place and written back in its own shape so the CLI and
this server don't invalidate each other. `subc logout` only ever removes what
subc saved; a CLI's own login is left alone.

Where a browser can't reach this machine, `subc login claude --manual` prints a
URL and takes the code back by hand.

## Provider status

| Provider | Sign-in | Transport | Tools | Vision | Usage |
|---|---|---|---|---|---|
| `codex` (ChatGPT) | built in, browser | direct HTTP, Responses API | yes | yes | yes |
| `claude` (Anthropic) | built in, browser or paste | direct HTTP, Messages API | yes | yes | yes |
| `subprocess` (gemini, qwen, …) | the CLI's own | runs the CLI | no | no | no |

The subprocess path is a fallback, not a destination: it flattens the whole
conversation into one prompt on every turn and can't express tool calls.

## Things worth knowing

**Terms of service.** The subscription plans behind these credentials are sold
for use through the vendor's own apps and CLIs. Routing them into arbitrary
applications very likely breaches those terms, and the account that gets
suspended is yours. This is a contractual question, not a technical one, and
the code can't answer it for you. For anything you can't afford to have cut
off, use a paid API key — both adapters accept one.

**Endpoint drift.** The Codex backend is an internal endpoint, not a published
API. It will change without notice. When it does, `subc doctor` and
`--debug` are the first places to look, and `internal/provider/codex/pump.go`
is the file to update.

**The callback ports are fixed.** 1455 for ChatGPT, 54545 for Claude — the
providers registered those redirect URIs, so they cannot be chosen freely. If a
vendor CLI is mid-login on the same port, sign-in fails with a message saying
exactly that.

**Never bind to `0.0.0.0` without an `api_key`.** The config refuses to start
if you try. Anyone who reaches the port spends your subscription. When a key is
set, the `/auth` page accepts it as `?key=...` since a browser cannot send a
header.

## Documentation

| Document | What it covers |
|---|---|
| [`docs/USAGE.md`](docs/USAGE.md) | One-page how-to: start, sign in, connect an app, stop — on macOS, Linux and Windows |
| [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) | How the program is put together, the design patterns used and why, the module map, and the known warts |
| [`docs/LIVEKIT.md`](docs/LIVEKIT.md) | Using subc as the LLM behind a LiveKit voice agent: the URL to set, where the agent can run, and what to expect on a call |
| [`docs/TESTING.md`](docs/TESTING.md) | Testing strategy, what each level of test is for, honest coverage figures, and what is *not* tested |
| [`docs/LYRA_CODE_STYLE.md`](docs/LYRA_CODE_STYLE.md) | The commenting and file-layout specification every file in this repository follows. Self-contained — hand it to a person or another tool and they have everything they need |

## Development

```sh
go test -race ./...  # translation, OAuth, credential and surface tests; no network
go vet ./...
gofmt -l ./cmd ./internal
```

Every source file follows `docs/LYRA_CODE_STYLE.md`: a fixed attribution header,
three banner levels distinguished by rule length, a comment above each step
saying *why* it exists, and one responsibility per file.

The `mock` provider answers with no network or credentials — useful for
testing an app's integration before pointing it at a real subscription:

```jsonc
{ "listen": "127.0.0.1:11434", "providers": [{ "type": "mock" }] }
```

Zero third-party dependencies; standard library only.
