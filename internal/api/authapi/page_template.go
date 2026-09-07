// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/authapi/page_template.go
// Purpose       : The self-contained markup, styling and script of the page
// =============================================================================

package authapi

import (
	// ===============================
	// standard library
	"html/template"
)

// =============================================================================
//  pageTmpl - the whole sign-in screen, assets included
// =============================================================================

// pageTmpl is the sign-in screen. Everything it needs is inline — no fonts,
// no stylesheets, no scripts fetched from anywhere — because the machine
// running this server may reach nothing but the providers themselves.
var pageTmpl = template.Must(template.New("auth").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>subc — accounts</title>
<style>
 :root{color-scheme:light dark;--bg:#fafaf9;--fg:#1c1917;--mut:#78716c;
       --line:#e7e5e4;--card:#fff;--ok:#15803d;--accent:#1c1917;--accfg:#fff}
 @media (prefers-color-scheme:dark){:root{--bg:#1c1917;--fg:#e7e5e4;--mut:#a8a29e;
       --line:#292524;--card:#232020;--ok:#4ade80;--accent:#e7e5e4;--accfg:#1c1917}}
 *{box-sizing:border-box}
 body{margin:0;padding:2rem 1rem;background:var(--bg);color:var(--fg);
      font:15px/1.55 ui-sans-serif,system-ui,-apple-system,"Segoe UI",sans-serif}
 main{max-width:34rem;margin:0 auto}
 h1{font-size:1.35rem;margin:0 0 .25rem}
 .sub{color:var(--mut);margin:0 0 1.75rem;font-size:.9rem}
 .row{display:flex;gap:1rem;align-items:center;justify-content:space-between;
      padding:1rem;border:1px solid var(--line);border-radius:.6rem;
      background:var(--card);margin-bottom:.75rem}
 .who{min-width:0}
 .nm{font-weight:600}
 .dt{color:var(--mut);font-size:.82rem;overflow-wrap:anywhere}
 .dt.ok{color:var(--ok)}
 button{font:inherit;padding:.45rem .9rem;border-radius:.4rem;cursor:pointer;
        border:1px solid var(--line);background:transparent;color:var(--fg);white-space:nowrap}
 button.primary{background:var(--accent);color:var(--accfg);border-color:var(--accent)}
 button:disabled{opacity:.5;cursor:default}
 .note{margin-top:1.5rem;font-size:.82rem;color:var(--mut)}
 .note code{background:var(--line);padding:.1rem .3rem;border-radius:.25rem}
 #msg{margin:0 0 1rem;padding:.7rem .9rem;border-radius:.5rem;
      border:1px solid var(--line);background:var(--card);font-size:.88rem}
 #msg[hidden]{display:none}
 .manual{margin-top:.6rem;display:flex;gap:.5rem}
 .manual input{flex:1;min-width:0;font:inherit;padding:.45rem .6rem;
   border:1px solid var(--line);border-radius:.4rem;background:var(--bg);color:var(--fg)}
</style></head>
<body><main>
<h1>Accounts</h1>
<p class="sub">Sign in once here. subc keeps the credential and refreshes it — no vendor CLI needed.</p>

<p id="msg" hidden></p>

{{range .Providers}}
<div class="row" data-provider="{{.Name}}">
  <div class="who">
    <div class="nm">{{.Display}}</div>
    <div class="dt {{if .SignedIn}}ok{{end}}">{{if .SignedIn}}Signed in — {{end}}{{.Detail}}</div>
  </div>
  <div>
  {{if .CanSignIn}}
    {{if .SignedIn}}
      <button data-act="logout">Sign out</button>
    {{else}}
      <button class="primary" data-act="login">Connect</button>
    {{end}}
  {{end}}
  </div>
</div>
{{end}}

<p class="note">Credentials are stored in <code>{{.CredPath}}</code>, readable only by you.
Signing out here removes only what subc saved; a vendor CLI's own login is left alone.</p>
</main>

<script>
// =============================================================================
//  msg - the one place on the page that speaks to the user
// =============================================================================
const msg = document.getElementById('msg');

// =============================================================================
//  say - shows one line of progress, or clears it
// =============================================================================
function say(text, isError) {
  // ===============================
  // textContent, never innerHTML: these strings come from a provider's error
  // and are not ours to trust as markup
  msg.textContent = text;

  // ===============================
  // an empty message hides the box rather than leaving a blank panel
  msg.hidden = !text;

  // ===============================
  // red only marks a failure; an empty value falls back to the normal border
  msg.style.borderColor = isError ? '#dc2626' : '';
}

// =============================================================================
//  call - posts to a sign-in route and unwraps its reply
// =============================================================================
async function call(url, body) {
  // ===============================
  // every POST route here reads JSON, and an omitted body still has to be a
  // valid empty object
  const res = await fetch(url, {
    method: 'POST',
    headers: {'Content-Type': 'application/json'},
    body: JSON.stringify(body || {})
  });

  // ===============================
  // a proxy or a crash can answer with something that is not JSON, and that
  // must not become the error the user sees
  const data = await res.json().catch(() => ({}));

  // ===============================
  // the server's own wording is better than a status code, so it is
  // preferred whenever it is there
  if (!res.ok) throw new Error(data.error || ('request failed: ' + res.status));

  // ===============================
  // return the value
  return data;
}

// =============================================================================
//  login - runs a provider sign-in from this page
// =============================================================================
async function login(name, row, btn) {
  // ===============================
  // one attempt at a time, so a second click cannot start a flow that
  // replaces the one already running
  btn.disabled = true;
  say('Opening the provider sign-in page…');
  try {
    // ===============================
    // the server opens the flow and answers with where to send the user
    const started = await call('/auth/' + name + '/start');

    // ===============================
    // a new tab keeps this page alive to report the outcome; noopener stops
    // the provider's page reaching back into it
    window.open(started.auth_url, '_blank', 'noopener');
    say('Finish signing in in the new tab. This page will update when it completes.');

    // The callback lands on the provider's fixed loopback port, which the
    // server owns; we just wait for it to report the outcome.
    await call2('/auth/' + name + '/wait');
    say('Signed in. Reloading…');

    // ===============================
    // the reload is what redraws the rows; the short delay lets the user
    // read that it worked
    setTimeout(() => location.reload(), 600);
  } catch (err) {
    // ===============================
    // a failed attempt is over, so the button goes live again for a retry
    say(err.message, true);
    btn.disabled = false;
  }
}

// =============================================================================
//  call2 - reads the blocking wait route
// =============================================================================

// wait is a GET that blocks; keep it separate so the POST helper stays simple.
async function call2(url) {
  // ===============================
  // no body and no headers: this request only holds the connection open
  // until the server has an outcome
  const res = await fetch(url);

  // ===============================
  // same guard as the POST helper: a non-JSON reply must not surface as a
  // parse error
  const data = await res.json().catch(() => ({}));

  // ===============================
  // a timeout or a refused sign-in both arrive here, and the server's own
  // reason is the useful one
  if (!res.ok) throw new Error(data.error || ('sign-in did not complete: ' + res.status));

  // ===============================
  // return the value
  return data;
}

// =============================================================================
//  logout - drops the credential subc holds for one provider
// =============================================================================
async function logout(name, btn) {
  // ===============================
  // the row is about to be redrawn, so a second click would act on a state
  // that no longer exists
  btn.disabled = true;
  try {
    // ===============================
    // the reload is what shows the row as signed out
    await call('/auth/' + name + '/logout');
    location.reload();
  } catch (err) {
    // ===============================
    // nothing was removed, so the button stays usable
    say(err.message, true);
    btn.disabled = false;
  }
}

// =============================================================================
//  button wiring - one listener per row, read from the markup
// =============================================================================
document.querySelectorAll('button[data-act]').forEach(btn => {
  btn.addEventListener('click', () => {
    // ===============================
    // the provider name lives on the row rather than the button, so the
    // markup stays the single source of it
    const row = btn.closest('.row');
    const name = row.dataset.provider;

    // ===============================
    // the two acts a row can offer; the template decides which button it
    // rendered, so this only has to route
    if (btn.dataset.act === 'login') login(name, row, btn);
    else logout(name, btn);
  });
});
</script>
</body></html>
`))
