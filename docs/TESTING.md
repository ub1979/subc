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

147 test functions across 19 test files.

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

Two measurements, because they answer different questions.

**Whole program, cross-package** — `go test -coverpkg=./... ./...` credits a
package for code exercised through any other package's tests: **68.0%** of
statements.

**Per package, by its own tests** — `go test -cover ./...`:

| Package | Coverage | Comment |
|---|---:|---|
| `internal/provider/subproc` | 93.4% | Real child processes: stdin and argument prompts, ANSI, failure, timeout |
| `internal/config` | 92.8% | Comment stripping, durations, loading, every validation rule |
| `internal/api/ollamaapi` | 91.2% | NDJSON streaming, `/generate`, `/show`, tags, unsupported routes |
| `internal/api/anthropicapi` | 87.6% | Block-by-block SSE sequence, tool results, error shapes |
| `internal/api/openaiapi` | 87.3% | Chunk stream, tool-call fragments, models, error shapes |
| `internal/idgen` | 81.8% | Shape and uniqueness |
| `internal/provider/anthropic` | 80.8% | Request build, stream pump, 401 handling, status mapping |
| `internal/logging` | 74.6% | Rotation, reopen-appends, and the fallback |
| `internal/oauth` | 74.2% | Both flows, both rejection paths |
| `internal/provider` | 72.6% | Resolution in every accepted spelling, catalogue merging |
| `internal/api/authapi` | 69.6% | Full sign-in flow driven end to end |
| `internal/provider/codex` | 56.3% | Request build + full stream + error status |
| `internal/core` | 53.0% | Collect is thorough; some helpers unexercised |
| `internal/sse` | 51.6% | Reader well covered; Writer only through the surfaces |
| `internal/server` | 50.8% | Assembly, routing, auth middleware |
| `internal/credstore` | 40.1% | Store logic strong; some sources untested |
| `internal/provider/mock` | 0.0% by itself | Exercised by the server tests |
| **`cmd/subc`** | **0.0%** | **No tests at all** |

Coverage is spent where a bug is most expensive: the security properties, the
credential lifecycle and the protocol translation.

### The scripted provider

`internal/provider/scripted` is a test double that replays a fixed list of
events and records the canonical request it received. The mock provider invents
plausible answers, which is right for end-to-end checks but useless for
asserting on exact translation. The three API surface suites use the scripted
provider to check both halves at once: that a wire request became the right
`core.Request`, and that a given event stream became the right wire response.

### Bugs these tests found

Writing the missing tests turned up two real defects, both now fixed and both
pinned by a test:

- **Duplicate `content_block_stop` on the Anthropic surface.** After a tool call
  ended, the stream closed its block a second time, either before the next block
  or at the end of the message. SDKs that accumulate by block index would see a
  stop for a block they had already finished.
  `TestStreamToolCallSequence` asserts every block opens once and closes once.
- **`limitedWriter` reported a short write.** It truncated its input and then
  returned the truncated length, which is the exact short write the type exists
  to prevent. The standard library's stderr copy treats that as a failure and
  stops draining, so a CLI that wrote more than 16 KB of stderr could be failed
  or blocked. `TestLimitedWriter` asserts the full length is always reported.

---

## 5. What is not tested, stated plainly

**`cmd/subc` — 0%.** Command dispatch and flag parsing are untested. The
underlying functions are covered through other packages; the CLI wiring is not.

**A timed-out stream looks like an empty success.** When a request deadline
fires, the stream's context is cancelled, which also drops the error event the
adapter was about to send. `core.Collect` treats a stream that closes without an
error as a finished answer, so a timed-out subprocess call returns an empty
response rather than an error. `TestChatTimeoutKillsTheChild` checks only that
the child is killed promptly; it deliberately does not assert the result,
because the current behaviour is a defect and should not be pinned.

**A 401 on a token that still looks valid is only retried usefully if the
credential changed on disk.** `Chat` invalidates the cache and force-refreshes,
but the store re-reads its source first and, finding an unexpired token, uses it
without spending the refresh token. That is right when a vendor CLI rotated the
token underneath us (`TestChatRetriesOnceWhenTokenRotatedUnderneath`) and
useless when the server revoked a token whose stated expiry is still in the
future: the retry sends the same token and fails again.

**No test runs against a real vendor.** Every upstream is a fake. This suite
cannot tell you the Codex backend still accepts the payload being built, nor
that the OAuth client ids are still valid — and those are precisely the things
most likely to break, since both are undocumented. That gap is structural: a
test against a live subscription would consume the user's quota and fail in CI.
`subc doctor` and `--debug` exist to cover it manually.

**No load or soak testing.** Concurrency correctness is checked by `-race`, not
by sustained traffic.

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
