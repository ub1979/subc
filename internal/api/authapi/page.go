package authapi

import (
	"html/template"
	"net/http"

	"github.com/idrak/subc/internal/provider"
)

// page renders the sign-in screen. It is deliberately one self-contained file
// with no external assets: this server must work on a machine with no network
// access to anything but the providers themselves.
func (h *Handler) page(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	data := struct {
		Providers []provStatus
		CredPath  string
	}{
		Providers: toView(h.statuses()),
		CredPath:  CredentialsPath,
	}
	if err := pageTmpl.Execute(w, data); err != nil {
		h.logf("rendering sign-in page: %v", err)
	}
}

type provStatus struct {
	Name      string
	Display   string
	SignedIn  bool
	CanSignIn bool
	Detail    string
}

func toView(in []provider.AuthStatus) []provStatus {
	out := make([]provStatus, 0, len(in))
	for _, s := range in {
		v := provStatus{
			Name:      s.Provider,
			Display:   s.DisplayName,
			SignedIn:  s.SignedIn,
			CanSignIn: s.CanSignIn,
		}
		switch {
		case s.Error != "":
			v.Detail = s.Error
		case s.SignedIn && s.Plan != "":
			v.Detail = "plan: " + s.Plan
		case s.SignedIn:
			v.Detail = s.Source
		case s.CanSignIn:
			v.Detail = "not signed in"
		default:
			v.Detail = "no sign-in needed"
		}
		out = append(out, v)
	}
	return out
}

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
const msg = document.getElementById('msg');
function say(text, isError) {
  msg.textContent = text;
  msg.hidden = !text;
  msg.style.borderColor = isError ? '#dc2626' : '';
}

async function call(url, body) {
  const res = await fetch(url, {
    method: 'POST',
    headers: {'Content-Type': 'application/json'},
    body: JSON.stringify(body || {})
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || ('request failed: ' + res.status));
  return data;
}

async function login(name, row, btn) {
  btn.disabled = true;
  say('Opening the provider sign-in page…');
  try {
    const started = await call('/auth/' + name + '/start');
    window.open(started.auth_url, '_blank', 'noopener');
    say('Finish signing in in the new tab. This page will update when it completes.');

    // The callback lands on the provider's fixed loopback port, which the
    // server owns; we just wait for it to report the outcome.
    await call2('/auth/' + name + '/wait');
    say('Signed in. Reloading…');
    setTimeout(() => location.reload(), 600);
  } catch (err) {
    say(err.message, true);
    btn.disabled = false;
  }
}

// wait is a GET that blocks; keep it separate so the POST helper stays simple.
async function call2(url) {
  const res = await fetch(url);
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || ('sign-in did not complete: ' + res.status));
  return data;
}

async function logout(name, btn) {
  btn.disabled = true;
  try {
    await call('/auth/' + name + '/logout');
    location.reload();
  } catch (err) {
    say(err.message, true);
    btn.disabled = false;
  }
}

document.querySelectorAll('button[data-act]').forEach(btn => {
  btn.addEventListener('click', () => {
    const row = btn.closest('.row');
    const name = row.dataset.provider;
    if (btn.dataset.act === 'login') login(name, row, btn);
    else logout(name, btn);
  });
});
</script>
</body></html>
`))
