// The status page's script (api.4draws.co.ke): the live health report, the endpoint checks and the explorer's search.
// It only calls this host (the page's Content-Security-Policy allows nothing else), only with GET, never with
// credentials, and writes text only (textContent, never HTML).
'use strict';
(function () {
  const $ = (id) => document.getElementById(id);
  const el = (tag, cls, text) => {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined) e.textContent = text;
    return e;
  };
  const words = { operational: ['ok', 'Operational'], degraded: ['warn', 'Degraded'], down: ['bad', 'Down'] };

  // ---- live health -------------------------------------------------------------------------------------------
  async function health() {
    let rep = null;
    try {
      const r = await fetch('/v1/health', { credentials: 'omit', cache: 'no-store', headers: { Accept: 'application/json' } });
      if (r.ok || r.status === 503) rep = await r.json();
    } catch (_) { /* shown as unreachable */ }
    if (!rep || !Array.isArray(rep.components) || !words[rep.status]) rep = null;
    const [tone, word] = rep && words[rep.status] ? words[rep.status] : ['bad', 'Unreachable'];
    $('health-badge').className = 'badge ' + tone;
    $('health-badge').textContent = word;
    $('health-dot').className = 'dot ' + (tone === 'ok' ? 'ok' : tone === 'warn' ? '' : 'bad');
    $('health-word').textContent = tone === 'ok' ? 'All systems operational' : tone === 'warn' ? 'Some parts degraded' : 'Service unavailable';
    const box = $('components');
    box.replaceChildren();
    for (const c of rep ? rep.components : [{ name: 'API', status: 'down' }]) {
      const ok = c.status === 'operational';
      const row = el('div', 'comp');
      row.append(el('span', '', c.name), el('span', 'badge ' + (ok ? 'ok' : 'bad'), ok ? 'Operational' : 'Down'));
      box.append(row);
    }
    $('health-at').textContent = rep ? 'Checked ' + new Date(rep.checked_at).toLocaleTimeString() + '; refreshed every 30 seconds.' : 'The API did not answer; trying again in 30 seconds.';
  }
  health();
  setInterval(() => { if (!document.hidden) health(); }, 30000);

  // ---- endpoint checks ---------------------------------------------------------------------------------------
  const checks = [
    ['/healthz', 'The server answers', 200],
    ['/readyz', 'The server reaches its database', 200],
    ['/v1/health', 'Every part of the service works', 200],
    ['/v1/status', 'The operating mode', 200],
    ['/v1/draws?limit=1', 'The draws and their results', 200],
    ['/v1/draws/upcoming', 'The next draws and their jackpots', 200],
    ['/v1/auth/providers', 'Sign-in options', 200],
    ['/openapi.yaml', 'The API contract', 200],
    ['/v1/wallet', 'A wallet is refused without sign-in', 401],
    ['/v1/tickets', 'Tickets are refused without sign-in', 401],
    ['/v1/staff/players', 'The back office is refused without a staff session', 401],
    ['/v1/staff/raffle/daily', 'The live draw is refused without a staff session', 401],
  ];
  async function probe(path) {
    const t0 = performance.now();
    try {
      const r = await fetch(path, { credentials: 'omit', cache: 'no-store', redirect: 'error', headers: { Accept: 'application/json' } });
      await r.text();
      return { code: r.status, ms: Math.round(performance.now() - t0) };
    } catch (_) {
      return { code: 0, ms: Math.round(performance.now() - t0) };
    }
  }
  $('run').addEventListener('click', async () => {
    const btn = $('run');
    btn.disabled = true;
    btn.textContent = 'Checking…';
    const table = $('checks');
    const body = table.querySelector('tbody');
    body.replaceChildren();
    table.hidden = false;
    let passed = 0;
    for (const [path, what, want] of checks) {
      const tr = el('tr');
      const got = el('td', 'num', '…');
      const ms = el('td', 'num', '');
      const res = el('td');
      const wait = el('span', 'badge wait spin', 'Checking');
      res.append(wait);
      const code = el('td');
      code.append(el('code', '', path));
      tr.append(code, el('td', 'muted', what), el('td', 'num', String(want)), got, ms, res);
      body.append(tr);
      const r = await probe(path);
      got.textContent = r.code === 0 ? 'no answer' : String(r.code);
      ms.textContent = r.ms + ' ms';
      const ok = r.code === want;
      if (ok) passed++;
      res.replaceChildren(el('span', 'badge ' + (ok ? 'ok' : r.code === 429 ? 'warn' : 'bad'), ok ? 'Pass' : r.code === 429 ? 'Rate limited' : 'Fail'));
    }
    const sum = $('checks-summary');
    sum.hidden = false;
    sum.textContent = passed === checks.length
      ? 'All ' + checks.length + ' checks passed at ' + new Date().toLocaleTimeString() + '.'
      : passed + ' of ' + checks.length + ' checks passed at ' + new Date().toLocaleTimeString() + '.';
    btn.disabled = false;
    btn.textContent = 'Run the checks again';
  });

  // ---- explorer ----------------------------------------------------------------------------------------------
  let access = '';
  const ops = Array.from(document.querySelectorAll('.op'));
  function filter() {
    const q = $('q').value.trim().toLowerCase();
    let shown = 0;
    for (const op of ops) {
      const hit = (!access || op.dataset.access === access) && (!q || op.dataset.text.includes(q));
      op.hidden = !hit;
      if (hit) shown++;
    }
    for (const g of document.querySelectorAll('details.group')) {
      const n = g.querySelectorAll('.op:not([hidden])').length;
      g.hidden = n === 0;
      g.querySelector('[data-count]').textContent = String(n);
      if (q || access) g.open = n > 0;
    }
    $('shown').textContent = (q || access) ? shown + ' of ' + ops.length + ' operations match.' : '';
  }
  $('q').addEventListener('input', filter);
  for (const chip of document.querySelectorAll('.chip')) {
    chip.addEventListener('click', () => {
      access = chip.dataset.access;
      for (const c of document.querySelectorAll('.chip')) c.setAttribute('aria-pressed', String(c === chip));
      filter();
    });
  }
})();
