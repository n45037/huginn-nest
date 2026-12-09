// Huginn Nest — a self-hosted, single-binary, Discord-like community server for the Huginn network.
// Copyright (C) 2026 Artemii Fedotov (n45037)
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published
// by the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package admin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/flock"
)

type flockHandlers struct {
	service *flock.Service
}

type flockRequest struct {
	URL string `json:"url"`
}

func requireJSONBody(c fiber.Ctx) error {
	if !strings.HasPrefix(strings.ToLower(c.Get(fiber.HeaderContentType)), "application/json") {
		return c.Status(fiber.StatusUnsupportedMediaType).JSON(fiber.Map{"error": "content type must be application/json"})
	}
	return c.Next()
}

func (h flockHandlers) register(c fiber.Ctx) error {
	return h.mutate(c, "register", h.service.Register)
}

func (h flockHandlers) update(c fiber.Ctx) error {
	return h.mutate(c, "update", h.service.Update)
}

func (h flockHandlers) delete(c fiber.Ctx) error {
	return h.mutate(c, "delete", h.service.Delete)
}

func (h flockHandlers) mutate(c fiber.Ctx, action string, call func(ctx context.Context, url string) (flock.Result, error)) error {
	var request flockRequest
	if err := c.Bind().Body(&request); err != nil || strings.TrimSpace(request.URL) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "a flock url is required"})
	}
	result, err := call(c.Context(), request.URL)
	if err != nil {
		return writeFlockError(c, err)
	}
	return c.JSON(fiber.Map{"ok": true, "action": action, "result": result})
}

func (h flockHandlers) status(c fiber.Ctx) error {
	url := strings.TrimSpace(c.Query("url"))
	if url == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "a flock url is required"})
	}
	result, err := h.service.Status(c.Context(), url)
	if err != nil {
		return writeFlockError(c, err)
	}
	return c.JSON(fiber.Map{"ok": true, "action": "status", "result": result})
}

func writeFlockError(c fiber.Ctx, err error) error {
	var apiErr *flock.APIError
	if errors.As(err, &apiErr) {
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{
			"error":   apiErr.Error(),
			"code":    apiErr.Code,
			"details": apiErr.Details,
		})
	}
	return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{"error": err.Error()})
}

func flockPage(nestID, publicURL string) string {
	payload, _ := json.Marshal(map[string]string{
		"nestId":    nestID,
		"publicUrl": publicURL,
	})
	return strings.Replace(flockPageHTML, "__CONFIG__", string(payload), 1)
}

const flockPageHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Huginn Nest — Flock</title>
<style>
  :root { color-scheme: dark; --bg:#0d1117; --panel:#161b22; --line:#30363d; --text:#e6edf3; --muted:#8b949e; --accent:#7c8cff; --ok:#3fb950; --bad:#f85149; }
  * { box-sizing: border-box; }
  body { margin:0; font:14px/1.5 ui-monospace, SFMono-Regular, Menlo, monospace; background:var(--bg); color:var(--text); }
  main { max-width: 860px; margin: 0 auto; padding: 32px 20px 64px; }
  h1 { font-size: 20px; margin: 0 0 6px; }
  p { color: var(--muted); margin: 0 0 20px; }
  section { background: var(--panel); border: 1px solid var(--line); border-radius: 10px; padding: 18px; margin: 14px 0; }
  label { display:block; color:var(--muted); margin: 12px 0 6px; }
  input { width:100%; padding: 9px 10px; border-radius: 6px; border:1px solid var(--line); background:#0d1117; color:var(--text); }
  .row { display:flex; gap:8px; flex-wrap:wrap; align-items:center; }
  button { padding: 8px 12px; border-radius: 6px; border:1px solid var(--line); background:#21262d; color:var(--text); cursor:pointer; }
  button.primary { background: var(--accent); border-color: var(--accent); color:#0d1117; font-weight:700; }
  button.danger { color: var(--bad); }
  button:hover { filter: brightness(1.15); }
  code { color: var(--accent); }
  #result { white-space: pre-wrap; word-break: break-word; background:#0d1117; border:1px solid var(--line); border-radius:6px; padding:12px; min-height:44px; }
  #saved { display:flex; gap:8px; flex-wrap:wrap; margin-top:10px; }
  #saved button { font-size:12px; }
  .ok { color: var(--ok); } .bad { color: var(--bad); }
</style>
</head>
<body>
<main>
  <h1>Flock listing</h1>
  <p>Register, update, or remove this nest from a public flock. The nest key stays on the server; only this private page can sign the request.</p>

  <section>
    <div class="row"><strong>Nest</strong> <code id="nest-id"></code></div>
    <div class="row" style="margin-top:6px"><strong>Public URL</strong> <code id="public-url"></code></div>
  </section>

  <section>
    <label for="token">Admin token (required when [admin].token is set)</label>
    <input id="token" type="password" autocomplete="off" placeholder="paste the admin token">
    <div class="row" style="margin-top:10px">
      <button id="save-token">Save token</button>
      <button id="clear-token">Clear token</button>
    </div>
  </section>

  <section>
    <label for="flock-url">Flock URL</label>
    <input id="flock-url" placeholder="https://flock.example.com" autocomplete="off">
    <div class="row" style="margin-top:12px">
      <button class="primary" id="register">Register</button>
      <button id="update">Update</button>
      <button id="status">Check status</button>
      <button class="danger" id="delete">Remove</button>
    </div>
    <div id="saved"></div>
  </section>

  <section>
    <div class="row"><strong>Result</strong> <span id="state" class="ok"></span></div>
    <pre id="result">Ready.</pre>
  </section>
</main>
<script>
  const CONFIG = __CONFIG__;
  const $ = (id) => document.getElementById(id);
  document.addEventListener('DOMContentLoaded', () => {
    $('nest-id').textContent = CONFIG.nestId;
    $('public-url').textContent = CONFIG.publicUrl;
    $('token').value = sessionStorage.getItem('huginn.admin.token') || '';
    renderSaved();
  });

  function token() { return $('token').value.trim(); }
  function savedKey() { return 'huginn.flocks'; }
  function saved() { try { return JSON.parse(localStorage.getItem(savedKey()) || '[]'); } catch { return []; } }
  function remember(url) {
    const list = saved().filter((item) => item !== url);
    list.unshift(url);
    localStorage.setItem(savedKey(), JSON.stringify(list.slice(0, 12)));
    renderSaved();
  }
  function renderSaved() {
    const box = $('saved');
    box.textContent = '';
    for (const url of saved()) {
      const button = document.createElement('button');
      button.textContent = url;
      button.title = 'Use this flock URL';
      button.addEventListener('click', () => { $('flock-url').value = url; });
      box.appendChild(button);
    }
  }
  function show(text, good) {
    $('result').textContent = text;
    $('state').textContent = good ? 'ok' : 'error';
    $('state').className = good ? 'ok' : 'bad';
  }
  async function call(path, options) {
    const url = $('flock-url').value.trim();
    if (!url) { show('Enter a flock URL first.', false); return; }
    const headers = { 'Content-Type': 'application/json' };
    if (token()) headers.Authorization = 'Bearer ' + token();
    try {
      const response = await fetch(path, { ...options, headers });
      const text = await response.text();
      let body;
      try { body = JSON.parse(text); } catch { body = { error: text }; }
      if (!response.ok) { show(JSON.stringify(body, null, 2), false); return; }
      remember(url);
      show(JSON.stringify(body, null, 2), true);
    } catch (error) {
      show(String(error), false);
    }
  }
  $('save-token').addEventListener('click', () => { sessionStorage.setItem('huginn.admin.token', token()); show('Token saved for this tab.', true); });
  $('clear-token').addEventListener('click', () => { sessionStorage.removeItem('huginn.admin.token'); $('token').value = ''; show('Token cleared.', true); });
  $('register').addEventListener('click', () => call('/flock/register', { method: 'POST', body: JSON.stringify({ url: $('flock-url').value.trim() }) }));
  $('update').addEventListener('click', () => call('/flock/update', { method: 'POST', body: JSON.stringify({ url: $('flock-url').value.trim() }) }));
  $('delete').addEventListener('click', () => {
    if (!confirm('Remove this nest from the flock? This signs a delete action.')) return;
    call('/flock/delete', { method: 'POST', body: JSON.stringify({ url: $('flock-url').value.trim() }) });
  });
  $('status').addEventListener('click', () => {
    const url = $('flock-url').value.trim();
    if (!url) { show('Enter a flock URL first.', false); return; }
    const headers = {};
    if (token()) headers.Authorization = 'Bearer ' + token();
    fetch('/flock/status?url=' + encodeURIComponent(url), { headers })
      .then(async (response) => {
        const body = await response.json().catch(() => ({ error: 'invalid response' }));
        show(JSON.stringify(body, null, 2), response.ok);
      })
      .catch((error) => show(String(error), false));
  });
</script>
</body>
</html>`
