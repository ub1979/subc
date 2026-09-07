# subc — Testing

**Created by** : DR_OK
**Copyright (c)** : Turing Logic LTD
**Created using** : LYRA

---

## 1. Running the tests

```sh
go test -race ./...        # everything, with the race detector
make test                  # the same
go test -cover ./...       # with per-package coverage
```

**No test touches the network, a real credential, or a vendor endpoint.** The
suite runs offline, on a machine with nothing signed in, in about 1.5 seconds
of real work. That is deliberate: a test suite you cannot run on a plane is a
test suite that stops being run.

46 test functions across 10 test files.

---

## 2. The strategy

Three levels, chosen by what can actually go wrong at each.

### Level 1 — translation, tested directly

The largest category of realistic bug in this program is a wrong translation:
a field named incorrectly, tool-call arguments concatenated out of order, a
stop reason mapped to the wrong constant. These are tested as pure functions
with no I/O.

`TestBuildRequestShapesResponsesPayload` builds a request containing text, a
tool call and a tool result, then asserts the exact shape of the Responses
payload — that user text becomes `input_text` while assistant text becomes
`output_text`, that a tool with no schema still sends a valid object schema,
that reasoning effort is carried through.

`TestCollectAssemblesToolCalls` interleaves two tool calls' argument fragments
out of order and asserts both reassemble correctly and in call order. This is
the exact bug that would produce silently malformed JSON in a client.

### Level 2 — a fake upstream over real HTTP

Provider adapters are exercised against an `httptest.Server` that speaks the
vendor's protocol. Real HTTP, real SSE parsing, real streaming — everything
except the vendor.

`TestChatTranslatesUpstreamStream` runs a full Codex turn against a fake
backend and asserts both directions at once: that the request carried the right
`Authorization`, `chatgpt-account-id` and `originator` headers, and that the
event stream came back as the right text, tool call, stop reason and usage.

`TestChatRejectsTruncatedStream` is the one worth pointing at. A stream that
ends before `response.completed` must be reported as an **error**, not returned
as a short but successful answer. Presenting a truncated turn as a complete one
is the kind of failure a user would never notice and could not debug.

### Level 3 — the assembled server, end to end

`internal/server/server_test.go` builds the real router with the mock provider
and drives it over HTTP, asserting the behaviour each wire format's clients
actually depend on:

- `TestOpenAIStreamTerminatesWithDone` — the first chunk announces the assistant
  role, a terminal chunk carries `finish_reason`, `include_usage` produces a
  usage chunk, and the stream ends with `data: [DONE]`.
- `TestOllamaChatStreamsNDJSON` — content type is `application/x-ndjson`, every
  line parses as a standalone JSON object, and exactly the last one carries
  `done: true`. An SSE-shaped response would pass a naive test and break every
  real client; this one would catch it.
- `TestAnthropicMessagesStream` — the full `message_start` →
  `content_block_*` → `message_delta` → `message_stop` sequence is present.
- `TestUnknownModelIs404` — a 404 with a machine-readable code, not a 500.
- `TestAPIKeyIsEnforced` and `TestNonLoopbackWithoutKeyIsRejected` — the two
  cases where getting it wrong exposes the user's subscription to anything that
  can reach the port.

---

## 3. What gets the most attention, and why

Test effort is spent where a bug is most expensive, not spread evenly.

### Security properties of the sign-in flow

Two properties are load-bearing, and both have a test whose only job is to fail
if they regress:

- `TestAuthURLCarriesPKCEAndState` asserts the PKCE **verifier never appears in
  the authorization URL**, and independently recomputes S256 of the verifier to
  confirm the challenge really is its hash.
- `TestCallbackRejectsBadState` sends a callback with a wrong `state` and
  asserts the token exchange **never runs** — the fake token endpoint fails the
  test if it is called at all. A response is not enough; the exchange must not
  happen.
- `TestManualCompleteRejectsWrongState` asserts the same for the
  paste-the-code path, where the state arrives in a URL fragment.

### Credential handling

- `TestStoreRefreshesOnceAndPersists` calls `Token()` three times on an expired
  credential and asserts the refresher ran **once**. It also asserts the refresh
  token survives a save that did not resend it — losing it would silently
  downgrade the user to re-authenticating by hand.
- `TestStorePrefersFreshFileOverRefreshing` proves the store re-reads its source
  before spending a refresh token, so a vendor CLI refreshing concurrently does
  not cause a wasted exchange.
- `TestSubcFileKeepsOtherProviders` — two providers share one file; writing one
  must not erase the other.
- `TestSubcFileRoundTrip` asserts the file is written mode `0600`. A
  world-readable credentials file is a real vulnerability, and it is one
  character away at all times.

### Protocol parsing

`TestReaderDispatchesUnterminatedTail` covers an SSE stream that ends without
the trailing blank line, which upstreams do when a connection closes cleanly
mid-frame. Getting this wrong silently drops the last event of a turn.

### Logging

`TestSinkFallsBackWhenFileUnavailable` asserts that an unwritable log path
degrades to console logging **with an error reported**, rather than stopping the
server from starting. Losing logs is bad; refusing to start because of it is
worse.

---

## 4. Coverage — the honest numbers

Measured with `go test -coverpkg=./... ./...`, so cross-package coverage counts
(a package exercised only through the server tests is credited).

| Package | Coverage | Comment |
|---|---:|---|
| `internal/provider` | 88.9% | Registry and resolution are heavily exercised |
| `internal/logging` | 75.4% | Rotation, reopen-appends, and the fallback |
| `internal/sse` | 75.4% | Reader well covered; Writer only through the surfaces |
| `internal/api/authapi` | 73.6% | Full sign-in flow driven end to end |
| `internal/oauth` | 72.5% | Both flows, both rejection paths |
| `internal/provider/mock` | 72.8% | Exercised by every surface test |
| `internal/server` | 61.7% | Assembly, routing, auth middleware |
| `internal/core` | 45.8% | Collect is thorough; some helpers unexercised |
| `internal/api/anthropicapi` | 42.8% | Streaming and validation paths |
| `internal/api/openaiapi` | 41.4% | Streaming, tool calls, error shapes |
| `internal/provider/codex` | 38.3% | Request build + full stream + error status |
| `internal/api/ollamaapi` | 37.9% | Chat and tags; `/show` and `/generate` lightly |
| `internal/credstore` | 33.4% | Store logic strong; some sources untested |
| `internal/config` | 27.2% | Validation covered; the loader is not |
| `internal/idgen` | 37.5% | Trivial, exercised indirectly |
| **`internal/provider/anthropic`** | **0.0%** | **No tests at all** |
| **`internal/provider/subproc`** | **0.0%** | **No tests at all** |
| **`cmd/subc`** | **0.0%** | **No tests at all** |
| **Total** | **40.6%** | |

40.6% is not a number to be proud of in isolation. It is defensible only
because of *where* it is spent: the security properties, the credential
lifecycle and the protocol translation — the three places where a bug is
expensive and hard to notice — are the best-covered parts of the program.

---

## 5. What is not tested, stated plainly

**`internal/provider/anthropic` — 0%.** The Claude adapter has no tests. Its
Codex counterpart has a full fake-backend suite and the Anthropic one should
mirror it: request shape (especially the mandatory Claude Code preamble and the
thinking-budget rule), stream translation, and the truncated-stream case. **This
is the largest gap in the suite and the next thing to fix.**

**`internal/provider/subproc` — 0%.** The CLI fallback runs a real process, so
testing it means a fake executable on `PATH`. Doable — a shell script that
prints known output — and worth doing for the ANSI stripping and the
prompt-flattening, which are pure functions and easy wins.

**`cmd/subc` — 0%.** Command dispatch and flag parsing are untested. The
underlying functions are covered through other packages; the CLI wiring is not.

**No test runs against a real vendor.** Every upstream is a fake. This suite
cannot tell you the Codex backend still accepts the payload being built, nor
that the OAuth client ids are still valid — and those are precisely the things
most likely to break, since both are undocumented. That gap is structural: a
test against a live subscription would consume the user's quota and fail in CI.
`subc doctor` and `--debug` exist to cover it manually.

**No load or soak testing.** Concurrency correctness is checked by `-race`, not
by sustained traffic.

**`/api/show`, `/api/generate` and `/v1/models/{id}` are lightly covered.**

---

## 6. Conventions

- Test files mirror their subject: `reader.go` → `reader_test.go`.
- Every test name states the behaviour, not the function:
  `TestCallbackRejectsBadState`, not `TestServe`.
- A comment above each test says **why that behaviour matters** — what breaks in
  the real world if it regresses. A test whose reason cannot be written down is
  a test that is not earning its place.
- Table-driven tests are used where cases are genuinely uniform, and avoided
  where they would obscure why a particular case exists.
- Fakes are `httptest.Server` instances speaking the real protocol. There are no
  mocking frameworks and no generated mocks.
- Every test cleans up after itself with `t.TempDir()` or `t.Cleanup`.

---

## 7. Before committing

```sh
gofmt -l ./cmd ./internal   # must print nothing
go vet ./...
go test -race ./...
```

And, for a change that touches anything platform-specific:

```sh
for t in darwin/arm64 darwin/amd64 linux/amd64 windows/amd64; do
  GOOS=${t%/*} GOARCH=${t#*/} go build -o /dev/null ./cmd/subc || echo "FAILED $t"
done
```

The Keychain source is behind a `//go:build darwin` constraint, so a change
there is invisible on Linux until someone builds for macOS.
