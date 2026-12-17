# Using subc

Use your ChatGPT and Claude subscriptions from any app, through one local
server. Works the same on **macOS, Linux and Windows**.

## 1. Start it

| | macOS / Linux | Windows |
|---|---|---|
| start | `./start.sh` | `start.bat` |
| check | `./status.sh` | `status.bat` |
| stop | `./stop.sh` | `stop.bat` |

The first start builds the program, so you need [Go](https://go.dev/dl/)
1.23 or newer installed once. After that it starts in a second. It runs in the
background; closing the terminal does not stop it.

When it is up you will see:

```
subc is running.
  sign in:    http://127.0.0.1:11434/auth
  OpenAI URL: http://127.0.0.1:11434/v1
  Ollama URL: http://127.0.0.1:11434
```

> macOS / Linux: if `./start.sh` says permission denied, run `chmod +x *.sh`.

## 2. Sign in (once)

Open <http://127.0.0.1:11434/auth> and press **Connect** next to ChatGPT
and/or Claude. A browser window opens for the normal vendor login. That is the
whole setup; the login is remembered and refreshed automatically.

No browser on the machine? Use `./subc login codex` or
`./subc login claude --manual` (`subc.exe` on Windows).

## 3. Point your app at it

Pick whichever style your app already speaks. The key can be anything.

**OpenAI-style** (most apps, SDKs, editors)

```sh
export OPENAI_BASE_URL=http://127.0.0.1:11434/v1
export OPENAI_API_KEY=unused
```

```sh
curl http://127.0.0.1:11434/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{"model":"codex/gpt-5","messages":[{"role":"user","content":"hi"}]}'
```

**Anthropic-style**: base URL `http://127.0.0.1:11434`, endpoint `/v1/messages`.

**Ollama-style**: nothing to change if the app already uses
`http://localhost:11434`.

PowerShell sets variables with `$env:OPENAI_BASE_URL = "http://127.0.0.1:11434/v1"`;
cmd uses `set OPENAI_BASE_URL=http://127.0.0.1:11434/v1`.

### Model names

- `codex/gpt-5` or `claude/claude-sonnet-4-5`: the provider prefix always works
- a bare name like `gpt-5` is matched across providers
- aliases you set in the config (for example `gpt-4o` → `codex/gpt-5`)

List what is available: `curl http://127.0.0.1:11434/v1/models`

## 4. Stop it

`./stop.sh` on macOS/Linux, `stop.bat` on Windows. If it will not stop,
add `--force`.

## Options

| Want to | Do this |
|---|---|
| see the log | `tail -f logs/subc.log` (Windows: `Get-Content logs\subc.log -Wait`) |
| run in the window, not the background | `./start.sh --foreground` / `start.bat --foreground` |
| rebuild after changing code | add `--rebuild` |
| use another config file | set `SUBC_CONFIG` to its path |
| use another port | set `listen` in `config.json`, and `SUBC_LISTEN` to the same address so the start script can check it |
| pass flags to the server | `./start.sh -- --debug` (macOS/Linux only; on Windows set `"debug": true` in the config) |

Copy `config.example.json` to `config.json` (next to the scripts) to change
anything. The start scripts pick it up automatically.

## Safety

- It listens on this machine only by default. If you bind it to a network
  address, set `api_key`; the server refuses to start otherwise.
- Using subscription logins outside the vendors' own apps may break their
  terms and put your account at risk. For anything important, use a paid API
  key instead (see the README).

## Troubleshooting

| Symptom | Fix |
|---|---|
| "already running" | `./stop.sh`, then start again |
| "Go is not installed" | install Go, or put a prebuilt `subc` / `subc.exe` in this folder |
| start says it did not answer on `/health` | your config uses another address; set `SUBC_LISTEN` to match |
| sign-in fails, port busy | ports 1455 (ChatGPT) and 54545 (Claude) are fixed; close a vendor CLI mid-login using them |
| anything else | read `logs/subc.log`, and `logs/subc.crash.log` if it died on start |
