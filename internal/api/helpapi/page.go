// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/helpapi/page.go
// Purpose       : The help page's HTML, style and script, kept in one place
// =============================================================================

package helpapi

// =============================================================================
//  pageHTML - one self-contained document
// =============================================================================

// ===============================
// everything user-supplied or server-supplied is written with textContent,
// never innerHTML, so nothing returned by the API can inject markup
const pageHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>subc — help</title>
<style>
  :root { color-scheme: light dark; --bg:#fff; --fg:#1b1f24; --mut:#667085; --line:#d9dde3; --card:#f6f8fa; --acc:#2563eb; --ok:#15803d; --bad:#b42318; }
  @media (prefers-color-scheme: dark) { :root { --bg:#0f1318; --fg:#e6e9ee; --mut:#98a2b3; --line:#2a313b; --card:#171c23; --acc:#6ea0ff; --ok:#4ade80; --bad:#f97066; } }
  * { box-sizing: border-box; }
  body { margin:0; background:var(--bg); color:var(--fg); font:15px/1.5 system-ui,-apple-system,Segoe UI,sans-serif; }
  main { max-width: 860px; margin: 0 auto; padding: 24px 18px 60px; }
  h1 { font-size: 22px; margin: 0 0 4px; } h2 { font-size: 16px; margin: 30px 0 10px; }
  p { margin: 6px 0; } .mut { color: var(--mut); }
  .card { background:var(--card); border:1px solid var(--line); border-radius:10px; padding:14px 16px; }
  code, pre, .mono { font-family: ui-monospace,SFMono-Regular,Menlo,Consolas,monospace; font-size: 13px; }
  .row { display:flex; gap:8px; align-items:center; margin:6px 0; flex-wrap:wrap; }
  .row .label { width:120px; color:var(--mut); }
  .row code { flex:1; min-width:200px; background:var(--bg); border:1px solid var(--line); border-radius:6px; padding:5px 8px; overflow-x:auto; white-space:nowrap; }
  button { font:inherit; border:1px solid var(--line); background:var(--bg); color:var(--fg); border-radius:6px; padding:5px 11px; cursor:pointer; }
  button:hover { border-color:var(--acc); } button.primary { background:var(--acc); border-color:var(--acc); color:#fff; }
  button:disabled { opacity:.5; cursor:default; }
  table { width:100%; border-collapse:collapse; } th,td { text-align:left; padding:6px 8px; border-bottom:1px solid var(--line); }
  th { color:var(--mut); font-weight:500; font-size:12px; text-transform:uppercase; letter-spacing:.04em; }
  tr.pick { cursor:pointer; } tr.pick:hover td { background:var(--card); } tr.sel td { background:var(--card); font-weight:600; }
  input, select, textarea { font:inherit; color:var(--fg); background:var(--bg); border:1px solid var(--line); border-radius:6px; padding:6px 8px; }
  textarea { width:100%; min-height:70px; resize:vertical; }
  pre { background:var(--bg); border:1px solid var(--line); border-radius:6px; padding:10px; margin:8px 0 0; overflow:auto; white-space:pre-wrap; word-break:break-word; }
  .ok { color:var(--ok); } .bad { color:var(--bad); }
  .pill { display:inline-block; padding:1px 8px; border-radius:99px; border:1px solid var(--line); font-size:12px; margin-right:4px; }
</style>
</head>
<body>
<main>
  <h1>subc</h1>
  <p class="mut">Your ChatGPT and Claude subscriptions, served as a local API. <span id="status"></span></p>

  <h2>1 · Connect an app</h2>
  <div class="card">
    <div class="row"><span class="label">OpenAI base URL</span><code id="u-openai"></code><button data-copy="u-openai">Copy</button></div>
    <div class="row"><span class="label">Anthropic base URL</span><code id="u-anthropic"></code><button data-copy="u-anthropic">Copy</button></div>
    <div class="row"><span class="label">Ollama URL</span><code id="u-ollama"></code><button data-copy="u-ollama">Copy</button></div>
    <div class="row"><span class="label">Sign in</span><code id="u-auth"></code><a href="/auth"><button>Open</button></a></div>
    <p class="mut">The API key field in your app can be any text unless you set <code>api_key</code> in the config. The model name decides which subscription answers: <code>claude/…</code> is Claude, <code>codex/…</code> is ChatGPT.</p>
  </div>

  <h2>2 · Models</h2>
  <div class="card">
    <div class="row"><button id="reload">Reload</button><span id="mcount" class="mut"></span></div>
    <table><thead><tr><th>Model name to use</th><th>Provider</th><th>Also accepted as</th></tr></thead><tbody id="models"></tbody></table>
    <p class="mut">Click a row to use it in the test box below. The same list is at <code>/v1/models</code> (OpenAI style) and <code>/api/tags</code> (Ollama style).</p>
  </div>

  <h2>3 · Try it</h2>
  <div class="card">
    <div class="row"><span class="label">API key</span><input id="key" type="password" placeholder="only if api_key is set in the config" size="34" autocomplete="off"></div>
    <div class="row"><span class="label">Model</span><select id="model"></select></div>
    <textarea id="prompt">Reply with one short sentence confirming you can hear me.</textarea>
    <div class="row"><button id="send" class="primary">Send</button><button id="stop" disabled>Stop</button><span id="result" class="mut"></span></div>
    <pre id="out" aria-live="polite">The reply appears here.</pre>
    <p class="mut" style="margin-top:12px">The same call from a terminal:</p>
    <pre id="curl"></pre>
  </div>
</main>

<script>
(function () {
  var $ = function (id) { return document.getElementById(id); };
  var origin = location.origin;
  var models = [];
  var selected = "";

  // ===== the URLs an app needs, built from where this page was loaded =====
  $("u-openai").textContent = origin + "/v1";
  $("u-anthropic").textContent = origin;
  $("u-ollama").textContent = origin;
  $("u-auth").textContent = origin + "/auth";

  document.querySelectorAll("button[data-copy]").forEach(function (b) {
    b.addEventListener("click", function () {
      var text = $(b.getAttribute("data-copy")).textContent;
      (navigator.clipboard ? navigator.clipboard.writeText(text) : Promise.reject()).then(function () {
        var old = b.textContent; b.textContent = "Copied"; setTimeout(function () { b.textContent = old; }, 1200);
      }, function () { window.prompt("Copy this:", text); });
    });
  });

  // ===== the key may arrive as ?key=, the way the sign-in page takes it =====
  var qk = new URLSearchParams(location.search).get("key");
  if (qk) { $("key").value = qk; }
  else { try { $("key").value = sessionStorage.getItem("subc-key") || ""; } catch (e) {} }
  function authHeaders() {
    var h = { "Content-Type": "application/json" };
    var k = $("key").value.trim();
    if (k) { h["Authorization"] = "Bearer " + k; try { sessionStorage.setItem("subc-key", k); } catch (e) {} }
    return h;
  }

  // ===== health: is anything signed in? =====
  function loadHealth() {
    fetch("/health").then(function (r) { return r.json(); }).then(function (h) {
      var el = $("status");
      if (h.status === "ok") { el.textContent = "● all providers signed in"; el.className = "ok"; }
      else { el.textContent = "● " + (h.ready || 0) + " of " + (h.total || 0) + " providers signed in — open Sign in below"; el.className = "bad"; }
    }).catch(function () { $("status").textContent = ""; });
  }

  // ===== the model list =====
  function loadModels() {
    $("mcount").textContent = "loading…";
    fetch("/v1/models", { headers: authHeaders() }).then(function (r) {
      if (r.status === 401) throw new Error("The server needs an API key: enter it in the test box below, then Reload.");
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function (j) {
      // each model is listed bare and prefixed; show the prefixed name, which is unambiguous
      models = (j.data || []).filter(function (m) { return m.id.indexOf("/") > 0; });
      var tbody = $("models"); tbody.textContent = "";
      var sel = $("model"); sel.textContent = "";
      models.forEach(function (m) {
        var bare = m.id.slice(m.id.indexOf("/") + 1);
        var tr = document.createElement("tr"); tr.className = "pick";
        [m.id, m.owned_by || "", bare].forEach(function (t, i) {
          var td = document.createElement("td"); if (i !== 1) td.className = "mono"; td.textContent = t; tr.appendChild(td);
        });
        tr.addEventListener("click", function () { choose(m.id); });
        tr.setAttribute("data-id", m.id);
        tbody.appendChild(tr);
        var o = document.createElement("option"); o.value = m.id; o.textContent = m.id; sel.appendChild(o);
      });
      $("mcount").textContent = models.length + " models";
      if (!selected && models.length) selected = models[0].id;
      choose(selected);
    }).catch(function (e) { $("mcount").textContent = ""; var td = document.createElement("td"); td.colSpan = 3; td.className = "bad"; td.textContent = e.message; var tr = document.createElement("tr"); tr.appendChild(td); $("models").textContent = ""; $("models").appendChild(tr); });
  }
  function choose(id) {
    selected = id; $("model").value = id;
    document.querySelectorAll("#models tr").forEach(function (tr) { tr.classList.toggle("sel", tr.getAttribute("data-id") === id); });
    curl();
  }
  $("model").addEventListener("change", function () { choose($("model").value); });
  $("prompt").addEventListener("input", curl);

  // ===== the terminal equivalent, so what works here can be pasted elsewhere =====
  function curl() {
    var body = JSON.stringify({ model: selected || "claude/claude-sonnet-4-5", messages: [{ role: "user", content: $("prompt").value }] });
    $("curl").textContent = "curl " + origin + "/v1/chat/completions \\\n  -H 'Content-Type: application/json' \\\n  -d '" + body.replace(/'/g, "'\\''") + "'";
  }

  // ===== send a streamed test message =====
  var ctl = null;
  $("stop").addEventListener("click", function () { if (ctl) ctl.abort(); });
  $("send").addEventListener("click", function () {
    if (!selected) { $("result").textContent = "No model selected."; return; }
    ctl = new AbortController();
    $("send").disabled = true; $("stop").disabled = false;
    $("out").textContent = ""; $("result").className = "mut"; $("result").textContent = "waiting…";
    var t0 = performance.now(), first = 0, finish = "", usage = null, failed = false;

    fetch("/v1/chat/completions", {
      method: "POST", headers: authHeaders(), signal: ctl.signal,
      body: JSON.stringify({ model: selected, stream: true, stream_options: { include_usage: true }, messages: [{ role: "user", content: $("prompt").value }] })
    }).then(function (r) {
      if (!r.ok) return r.text().then(function (t) { var m = t; try { m = JSON.parse(t).error.message; } catch (e) {} throw new Error("HTTP " + r.status + ": " + m); });
      var reader = r.body.getReader(), dec = new TextDecoder(), buf = "";
      function pump() {
        return reader.read().then(function (x) {
          if (x.done) return;
          buf += dec.decode(x.value, { stream: true });
          var parts = buf.split("\n\n"); buf = parts.pop();
          parts.forEach(function (p) {
            p.split("\n").forEach(function (line) {
              if (line.indexOf("data: ") !== 0) return;
              var d = line.slice(6); if (d === "[DONE]") return;
              var j; try { j = JSON.parse(d); } catch (e) { return; }
              if (j.error) { failed = true; $("out").textContent += "\n[error] " + j.error.message; return; }
              if (j.usage) usage = j.usage;
              var c = j.choices && j.choices[0]; if (!c) return;
              if (c.delta && c.delta.content) { if (!first) first = performance.now() - t0; $("out").textContent += c.delta.content; }
              if (c.finish_reason) finish = c.finish_reason;
            });
          });
          return pump();
        });
      }
      return pump();
    }).then(function () {
      var s = failed ? "failed" : "done";
      if (first) s += " · first word " + Math.round(first) + " ms";
      s += " · total " + Math.round(performance.now() - t0) + " ms";
      if (finish) s += " · " + finish;
      if (usage) s += " · " + usage.prompt_tokens + " in / " + usage.completion_tokens + " out tokens";
      $("result").className = failed ? "bad" : "ok"; $("result").textContent = s;
    }).catch(function (e) {
      $("result").className = "bad";
      $("result").textContent = e.name === "AbortError" ? "stopped" : e.message;
    }).then(function () { $("send").disabled = false; $("stop").disabled = true; });
  });

  $("reload").addEventListener("click", function () { loadHealth(); loadModels(); });
  loadHealth(); loadModels(); curl();
})();
</script>
</body>
</html>
`
