# Using subc with LiveKit Agents

**Created by** : DR_OK
**Copyright (c)** : Turing Logic LTD
**Created using** : LYRA

---

## What fits where

A LiveKit voice agent is a pipeline of three steps: speech-to-text, an LLM, and
text-to-speech. LiveKit Agents runs the pipeline, keeps the conversation, and
sends the **whole chat history** to the LLM on every turn.

subc is the LLM step and nothing else. It answers in the OpenAI Chat Completions
format, so LiveKit's OpenAI plugin talks to it by changing one URL.

```
 caller ── LiveKit room ── Agent (STT → LLM → TTS)
                                   │
                                   └─► subc  ──► your Claude or ChatGPT subscription
```

subc keeps no history of its own, which is exactly what LiveKit expects.

**What subc does not provide:** speech-to-text, text-to-speech, and OpenAI's
Realtime (speech-to-speech) API. Use separate STT and TTS providers, and the
pipeline form of the agent, not `openai.realtime.RealtimeModel`.

---

## 1. Start subc and find its address

```sh
./start.sh
```

It prints the address it chose. If port 11434 is busy (a real Ollama, say) it
uses the next free port, so read the `OpenAI URL` line. To pin a port:

```sh
./start.sh --port 8080
```

Open the help page it prints (`http://127.0.0.1:<port>/help`) to see every model
name you can use and to send a test message before involving LiveKit. From a
terminal, `./subc models` lists the same names, and `./subc models --json`
prints them for scripts.

Sign in to the subscription you want at `/auth` on the same address.

---

## 2. Point the agent's LLM at it

Python, with the OpenAI plugin:

```python
from livekit.agents import Agent, AgentSession
from livekit.plugins import openai, silero

llm = openai.LLM(
    model="claude/claude-sonnet-4-5",        # or "codex/gpt-5"
    base_url="http://127.0.0.1:11435/v1",    # the OpenAI URL subc printed
    api_key="unused",                        # your api_key if the config sets one
)

session = AgentSession(
    llm=llm,
    stt=...,   # any speech-to-text plugin
    tts=...,   # any text-to-speech plugin
    vad=silero.VAD.load(),
)
await session.start(room=ctx.room, agent=Agent(instructions="You are a helpful voice assistant."))
```

The Node plugin takes the same two settings (`baseURL` and `apiKey`). Exact
parameter names can change between LiveKit releases, so check them against the
version you have installed.

### Choosing Claude or ChatGPT

The `model` string decides. Nothing is picked automatically and nothing falls
back to the other provider.

| You send | Goes to |
|---|---|
| `claude/claude-sonnet-4-5` | Claude |
| `codex/gpt-5` | ChatGPT |
| `claude-sonnet-4-5`, `gpt-5` | whichever provider lists that name |
| a name you set under `aliases` in the config | whatever it maps to |

Use the provider-prefixed form in anything that matters, since it can never be
ambiguous.

---

## 3. Where the agent runs

This is the most common thing to get wrong.

- **Agent on the same machine as subc:** `127.0.0.1` works.
- **Agent on LiveKit Cloud or another server:** it cannot reach `127.0.0.1` on
  your computer. subc has to be reachable from that machine, and then
  **`api_key` is mandatory**: subc refuses to listen beyond loopback without
  one, because anyone who reaches the port spends your subscription.

```jsonc
// config.json
{ "listen": "0.0.0.0:8080", "api_key": "a-long-random-string" }
```

Put TLS in front of it (a reverse proxy or tunnel) before exposing it to the
internet, and give the same key to the agent as `api_key`.

---

## 4. Things to expect on a call

- **Latency matters more than usual.** A caller notices a slow first word. The
  help page's test box prints "first word" time, so measure that for each model
  first. Smaller models (`claude-haiku-4-5`, `gpt-5-mini`) usually answer
  sooner than larger or reasoning ones.
- **Reasoning models leave silence.** A model that thinks before it speaks adds
  a pause the caller hears. Prefer a non-reasoning model for live voice.
- **Tools work.** LiveKit function tools are sent in OpenAI's tool format and
  subc translates them for both providers.
- **Each turn resends the conversation**, so a long call uses more of your
  subscription's allowance per turn than a short one.
- **Limits are your subscription's limits.** A busy agent can hit the plan's
  rate limit, and subc returns that as a 429.

---

## 5. Terms of service

The subscription plans behind these credentials are sold for use through the
vendors' own apps. Running them behind a voice agent that other people call is
a heavier use than the README's general warning describes, and the account that
gets suspended is yours. For anything customers depend on, use a paid API key:
both adapters accept one.

---

## 6. Checking it works

1. `./start.sh --open` and send a message from the help page.
2. `curl http://127.0.0.1:<port>/v1/models` shows the names.
3. Start the agent and watch `logs/subc.log`: each LLM turn appears as one
   request line.

If the agent reports a connection error, the address in `base_url` does not
match the one subc printed. If it reports 401, subc has an `api_key` and the
agent is not sending it.
