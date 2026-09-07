# subc — Architecture

**Created by** : DR_OK
**Copyright (c)** : Turing Logic LTD
**Created using** : LYRA

---

## 1. What the program is

One local server that lets any application use the LLM **subscriptions you
already pay for**. It signs you in itself, holds the credential, refreshes it,
and exposes the subscription over three API wire formats at once on a single
port.

Written in Go. **Standard library only — no third-party dependencies.**
133 source files, ~19,200 lines including comments.

| Surface | Routes |
|---|---|
| Accounts | `GET /auth`, `/auth/status`, `/auth/{provider}/{start,wait,complete,logout}` |
| OpenAI | `POST /v1/chat/completions`, `GET /v1/models`, `GET /v1/models/{id}` |
| Anthropic | `POST /v1/messages` |
| Ollama | `POST /api/chat`, `/api/generate`, `GET /api/tags`, `/api/show`, `/api/version`, `/api/ps` |
| Operations | `GET /health` |

---

## 2. The one idea that shapes everything

Three inbound formats times four upstream providers is twelve translations if
you write them pairwise. It is three plus four if everything passes through one
neutral vocabulary in the middle.

```
   OpenAI request  ─┐                                  ┌─► Codex (Responses API)
   Anthropic req.  ─┼─►  core.Request  ─► Registry ─►  ┼─► Claude (Messages API)
   Ollama request  ─┘                                  └─► CLI subprocess
                                                            │
   OpenAI SSE      ◄─┐                                       │
   Anthropic SSE   ◄─┼───────  core.Stream  ◄────────────────┘
   Ollama NDJSON   ◄─┘         (one event vocabulary)
```

Two consequences worth stating plainly:

**Everything streams internally.** A provider always returns a `core.Stream`.
A caller that asked for a non-streaming response gets it by running
`core.Collect` over that same stream. There is one code path, not two, which is
why the three surfaces cannot drift apart in their handling of tool calls,
stop reasons or usage.

**The wire formats are not alike.** OpenAI and Anthropic stream Server-Sent
Events. **Ollama streams newline-delimited JSON** — its clients read it with a
JSON decoder in a loop, so an SSE-shaped response would simply fail to parse.
That difference is invisible in the middle of the system and handled only at
the edge.

---

## 3. Module map

| Package | Files | Lines | Responsibility |
|---|---:|---:|---|
| `internal/core` | 15 | 1,207 | The neutral vocabulary: Part, Message, Request, Event, Stream, Error |
| `internal/credstore` | 14 | 2,122 | Reading, refreshing and writing back OAuth credentials |
| `internal/oauth` | 8 | 1,561 | Authorization-code + PKCE sign-in flows |
| `internal/provider` | 6 | 575 | The adapter contract and the model-name registry |
| `internal/provider/codex` | 13 | 2,471 | ChatGPT subscription via the Codex backend |
| `internal/provider/anthropic` | 10 | 1,722 | Claude subscription via the Messages API |
| `internal/provider/subproc` | 4 | 540 | Any CLI with no mapped endpoint, run as a subprocess |
| `internal/provider/mock` | 1 | 199 | Answers with no network or credential, for tests |
| `internal/api/openaiapi` | 6 | 1,231 | OpenAI Chat Completions surface |
| `internal/api/anthropicapi` | 5 | 1,093 | Anthropic Messages surface |
| `internal/api/ollamaapi` | 8 | 1,256 | Ollama surface (NDJSON) |
| `internal/api/authapi` | 8 | 1,490 | Browser sign-in page and its routes |
| `internal/server` | 10 | 1,030 | Assembly, routing, middleware, health |
| `internal/config` | 6 | 575 | JSON-with-comments configuration |
| `internal/logging` | 3 | 485 | Log destination with size-based rotation |
| `internal/sse` | 4 | 471 | Server-Sent Events reader and writer |
| `internal/idgen` | 1 | 76 | Opaque identifiers the wire formats require |
| `cmd/subc` | 11 | 1,115 | CLI: serve, login, logout, auth, doctor, models, init |

Dependency direction is strictly one way. `core` imports nothing of ours.
`credstore` imports nothing of ours. Everything else depends inward, and no
package imports a sibling at its own level.

---

## 4. Design patterns, and why each is there

These are the patterns actually present in the code, named honestly. Where a
pattern was considered and rejected, that is said too.

### Adapter — used twice, in opposite directions

The pattern the whole program is built on.

*Outbound:* `internal/provider/{codex,anthropic,subproc,mock}` each adapt a
vendor's protocol to the single `provider.Provider` interface. Codex speaks the
Responses API; Anthropic speaks Messages; `subproc` speaks stdout. The rest of
the program cannot tell them apart.

*Inbound:* `internal/api/{openaiapi,anthropicapi,ollamaapi}` each adapt a
vendor's request format to `core.Request` and adapt `core.Stream` back out.

Adding a fifth provider means writing one adapter and touching nothing else.
That is the test of whether this pattern is earning its keep, and it passes.

### Registry — `provider.Registry`

Resolves a caller-facing model name to the adapter that can serve it, in three
accepted forms: `codex/gpt-5` (explicit), a configured alias, or a bare `gpt-5`
matched across every provider's catalogue.

It is deliberately not a global. One `Registry` is built from config in
`server.Build` and passed to the handlers that need it, so a test can build a
registry containing only the mock provider — which is exactly what
`server_test.go` does.

### Strategy — three separate uses

- `provider.Provider` — the inference strategy, chosen per request by model name.
- `credstore.Source` — where a credential lives (subc's own file, the Codex
  file, the macOS Keychain, the Claude Code dotfile). The `Store` does not know
  or care which.
- `oauth.Descriptor.ParseToken` — a function field, because each vendor puts
  the useful metadata somewhere different in the token response. A function
  field rather than an interface: there is exactly one method, and an interface
  would be ceremony around a closure.

### Chain of Responsibility — `credstore.Chain`

Tries each source in order and uses the first that yields a credential:
subc's own store first, then the vendor CLI's. It remembers *which* source
answered, so a refreshed token is written back to where it came from rather than
silently migrating between stores — which would break the vendor CLI.

### Decorator — the HTTP middleware

`withRecovery(withLogging(withTimeout(withCORS(withAuth(mux)))))`. Each is a
`http.Handler` wrapping another, one per file in `internal/server`.

One non-obvious constraint this pattern imposes: `statusRecorder`, the wrapper
`withLogging` uses to capture the status code, **must forward `Flush()`**.
Without that, wrapping the handler silently disables streaming — the response
buffers until the turn ends. That is why `status_recorder.go` exists as its own
file with that reason written on it.

The timeout middleware deliberately does **not** use `http.TimeoutHandler`,
which buffers the entire response and would defeat streaming for the same
reason. It sets a context deadline instead.

### Producer–consumer over a channel — `core.Stream`

The adapter's `pump` goroutine reads the upstream stream and emits canonical
events; the API surface consumes them. `core.NewStream` returns the stream plus
an `emit` function that reports `false` once the consumer has gone away, which
is the adapter's signal to stop reading upstream and release the connection.

This is the one place where a data race would be both easy to write and
invisible in production, which is why the test suite runs under `-race`.

### Facade — `server.Build` and `server.Router`

Two functions are the entire assembly API. `cmd/subc` knows nothing about how
providers are constructed or which middleware exist.

### Single-flight refresh — `credstore.Store`

Not a Gang-of-Four pattern, but the most important concurrency decision in the
program. A burst of API requests arriving on an expired token produces exactly
**one** refresh call upstream, not fifty. Before spending a refresh token the
store also re-reads its source, in case the vendor CLI already refreshed —
a free token beats a spent one.

### Null Object — `internal/provider/mock`

A provider that answers without network or credentials. It is what makes the
end-to-end surface tests possible, and it is also useful in production for
checking an application's integration before pointing it at a real
subscription.

### Considered and rejected

- **A plugin system for providers.** Go's `plugin` package is platform-limited
  and this is a single binary by design. Adding a provider means recompiling,
  which is acceptable.
- **A DI container.** Constructor injection through `server.Build` is enough at
  this size and stays readable.
- **An ORM or database.** There is no persistent state beyond one credentials
  file. A database would be infrastructure in search of a problem.

---

## 5. File organisation

One class or one coherent responsibility per file, as specified in
`LYRA_CODE_STYLE.md` §6. Interfaces are separated from their implementations,
because a contract and the thing satisfying it change for different reasons:

- `provider/provider.go` holds the `Provider` interface and nothing else.
  `registry.go`, `authenticator.go`, `auth_status.go` and `peeker.go` are each
  their own file.
- `credstore/source.go` is the interface; `subc.go`, `codex.go`,
  `anthropic_file.go`, `anthropic_keychain.go` and `chain.go` are the
  implementations.
- Each middleware in `internal/server` is its own file — `with_auth.go`,
  `with_cors.go`, `with_timeout.go`, `with_logging.go`, `with_recovery.go`.
- Wire types are separated from the translation that consumes them:
  `responses_types.go` / `request.go`, `stream_types.go` / `pump.go`.

---

## 6. Two subsystems worth reading closely

### Credentials

```
Chain ──► SubcFile        (~/.config/subc/credentials.json, mode 0600)
      ──► CodexFile       (~/.codex/auth.json)
      ──► AnthropicKeychain (macOS "Claude Code-credentials")
      ──► AnthropicFile   (~/.claude/.credentials.json)
```

`SubcFile` is one JSON document keyed by provider, written atomically through a
temp file and a rename so a crash never leaves a truncated credential. Because
all providers share the file, a package-level mutex serialises the
read-modify-write.

The macOS Keychain is read by shelling out to `/usr/bin/security` rather than
linking the Security framework, which keeps the build cgo-free and
cross-compilable.

`Forget` removes only what subc wrote. A credential a vendor CLI created belongs
to that CLI, and deleting it would break it.

### Sign-in

Authorization code + PKCE, run by the server itself. `Start` binds the loopback
port the vendor registered — 1455 for ChatGPT, 54545 for Claude — which is why
that port cannot be chosen freely and why a busy port fails fast with a message
naming it.

Two security properties are load-bearing and both are tested:

1. The PKCE **verifier never reaches the authorization URL**; only the S256
   challenge does.
2. A callback whose `state` does not match the request this server started is
   **refused before any token exchange runs**. That is the entire purpose of the
   parameter.

A paste-the-code fallback covers machines with no local browser. Anthropic
returns `code#state` as one string there, which is split and the state half
verified.

---

## 7. Known warts

Named because a document that only lists strengths is not worth reading.

- **`authapi.CredentialsPath` is a package-level mutable variable**, set by
  `server.Router` at assembly time and read by the page renderer. It should be a
  field on the handler. It works because it is written once before any request
  is served, but it is global mutable state and it is wrong.
- **`sse.Reader.err` is declared but never used.** `Next` reports `r.sc.Err()`
  directly. Left in place during the style pass rather than changing code.
- **`codex.Provider.warnOnce` is declared but never used.** Same.
- **Model catalogues are hardcoded** in each adapter's `models.go`, overridable
  in config, because neither vendor lists models for a subscription credential.
- **The Codex backend is an internal endpoint**, not a published API. It will
  change without notice. The damage is contained to `pump.go` and
  `responses_types.go`.
- **The OAuth client ids, scopes and redirect URIs are unpublished** vendor
  client registrations. They live in one small `login.go` per provider,
  precisely so a break is cheap to fix.

---

## 8. Terms of service

The subscription plans behind these credentials are sold for use through the
vendor's own applications. Routing them into arbitrary software very likely
breaches those terms, and the account that gets suspended is the user's. This is
a contractual question, not a technical one, and the code cannot answer it.
Both adapters accept a paid API key for anything that cannot afford to be cut
off.

---

## 9. See also

- `docs/TESTING.md` — what is tested, what is not, and the honest coverage
- `docs/LYRA_CODE_STYLE.md` — the commenting and file-layout specification
- `README.md` — running it, configuring it, and where the logs are
