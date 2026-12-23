// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

'use strict';
// ---------- langue ----------
// Les textes sont écrits en français ; en.js donne l'anglais. {0}, {1}… reçoivent les valeurs.
const LANG = document.documentElement.lang, LOC = navigator.language?.startsWith(LANG) ? navigator.language : LANG;
const L = (fr, ...a) => (LANG === 'fr' ? fr : EN[fr] ?? fr).replace(/\{(\d)\}/g, (_, i) => a[i]);

// ---------- outils ----------
const $ = (s, r = document) => r.querySelector(s);
const root = $('#root');
function el(tag, props, ...kids) {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith('on')) n.addEventListener(k.slice(2), v);
    else if (k === 'style') n.style.cssText = v;
    else if (k in n && typeof v !== 'string') n[k] = v;
    else n.setAttribute(k, v === true ? '' : v);
  }
  for (const c of kids.flat(9)) if (c != null && c !== false) n.append(c);
  return n;
}
const fill = (n, ...kids) => { n.replaceChildren(...kids.flat(9).filter(x => x != null && x !== false)); return n; };
const setText = (n, t) => { if (n.textContent !== t) n.textContent = t; };
async function api(method, url, body) {
  const r = await fetch(url, { method, headers: method === 'GET' ? {} : { 'X-Vanne': '1' }, body: body === undefined ? undefined : JSON.stringify(body) });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) { const e = new Error(j.error || L('Erreur {0}', r.status)); e.status = r.status; throw e; }
  return j;
}
function toast(t, label, act) {
  $('.toast')?.remove();
  const n = el('div', { class: 'toast', role: 'status' }, t, act && el('button', { onclick: () => { n.remove(); act(); } }, label));
  document.body.append(n);
  setTimeout(() => n.remove(), act ? 10000 : 4500);
}
const tryDo = f => async (...a) => { try { return await f(...a); } catch (e) { toast(e.message); } };
const nf = (v, d) => v.toLocaleString(LOC, { minimumFractionDigits: d, maximumFractionDigits: d });
const dec = v => v < 10 ? 1 : 0;
const bits = () => cfg?.settings.units === 'bits';
function fmtRate(v) {
  if (bits()) { v *= 8; const u = v >= 1e9 ? [1e9, 'Gbit/s'] : v >= 1e6 ? [1e6, 'Mbit/s'] : [1e3, 'kbit/s']; return nf(v / u[0], v < 50 ? 0 : dec(v / u[0])) + ' ' + u[1]; }
  const u = v >= 1e6 ? [1e6, L('Mo/s')] : [1e3, L('Ko/s')];
  return nf(v / u[0], v < 50 ? 0 : dec(v / u[0])) + ' ' + u[1];
}
function fmtBytes(v) {
  const u = v >= 1e12 ? [1e12, L('To')] : v >= 1e9 ? [1e9, L('Go')] : v >= 1e6 ? [1e6, L('Mo')] : [1e3, L('Ko')];
  return nf(v / u[0], v < 1 ? 0 : dec(v / u[0])) + ' ' + u[1];
}
const rateUnits = () => bits() ? [['kbit/s', 125], ['Mbit/s', 125e3], ['Gbit/s', 125e6]] : [[L('Ko/s'), 1e3], [L('Mo/s'), 1e6], [L('Go/s'), 1e9]];
const byteUnits = [[L('Mo'), 1e6], [L('Go'), 1e9], [L('To'), 1e12]];
function unitInput(value, units, props) {
  let i = value ? 0 : 1;
  units.forEach((u, k) => { if (value >= u[1]) i = k; });
  const n = el('input', { type: 'number', min: '0', step: 'any', style: 'width:110px', value: value ? String(+(value / units[i][1]).toFixed(3)) : '', ...props });
  const s = el('select', { 'aria-label': L('Unité') }, units.map((u, k) => el('option', { value: String(u[1]), selected: k === i }, u[0])));
  const w = el('span', { class: 'row' }, n, s);
  w.get = () => Math.round((parseFloat(n.value) || 0) * +s.value);
  return w;
}
const LEVELS = [L('Critique'), L('Haute'), L('Normale'), L('Basse'), L('Arrière-plan')];
const DIRS = { down: L('Descente'), up: L('Montée'), both: L('Descente + montée') };
const PERIODS = { hour: L('par heure'), day: L('par jour'), week: L('par semaine'), month: L('par mois'), once: L('sans remise à zéro') };
const DAYS = [L('Lun'), L('Mar'), L('Mer'), L('Jeu'), L('Ven'), L('Sam'), L('Dim')];
const ACTIONS = { allow: L('Autoriser'), ask: L('Demander'), deny: L('Bloquer') };

// ---------- état ----------
let cfg, meta, snap, ver = 0, view = 'activity', sel = null, drag = false;
const opened = new Set();
const canEdit = () => meta.role === 'admin';
const profileName = id => cfg.profiles.find(p => p.id === id)?.name || '';
// Choix du profil, toujours visible dès qu'il en existe un.
function drawProfile() {
  const n = $('.prof'); if (!n) return;
  n.hidden = !cfg.profiles.length;
  if (n.contains(document.activeElement) && n.dataset.n === cfg.profiles.length + ',' + meta.auto) { $('select', n).value = cfg.settings.profile; return; }
  n.dataset.n = cfg.profiles.length + ',' + meta.auto;
  fill(n, el('span', {}, L('Profil')), el('select', { disabled: !canEdit(), onchange: e => { const v = e.target.value; e.target.blur(); setting({ profile: v }); } }, opt({ '': L('Normal') }, cfg.settings.profile), cfg.profiles.map(p => el('option', { value: p.id, selected: p.id === cfg.settings.profile }, p.name))), meta.auto && el('span', {}, L('choisi automatiquement')));
}
const askMode = new URLSearchParams(location.search).has('ask');

async function loadConfig() {
  meta = await api('GET', '/api/config');
  cfg = meta.config; ver = meta.ver;
  for (const k of ['rules', 'filters', 'users', 'profiles']) cfg[k] ||= [];
  cfg.tags ||= {};
  drawProfile();
}
async function start() {
  try { await loadConfig(); } catch (e) { return e.status === 401 ? login() : fatal(e.message); }
  if (askMode) return askPage();
  shell();
  connect(tick);
}
function connect(f) {
  const s = new EventSource('/api/events');
  let queue = Promise.resolve();
  s.onmessage = m => { queue = queue.then(() => f(JSON.parse(m.data))).catch(console.error); };
  s.onerror = () => {
    const st = $('.state'); if (st) fill(st, el('b', {}, L('Connexion perdue')), L('Nouvel essai en cours…'));
    fetch('/api/config').then(r => { if (r.status === 401) location.reload(); }).catch(() => {});
  };
}
const fatal = t => fill(root, el('div', { class: 'login' }, el('h1', {}, 'Vanne'), el('p', {}, t)));
function login() {
  if (location.protocol === 'http:') return fatal(L('Cette page a expiré. Rouvrez Vanne depuis son icône près de l’horloge.'));
  const err = el('p', { class: 'err' }), n = el('input', { 'aria-label': L('Nom'), placeholder: L('Nom'), autocomplete: 'username' }), p = el('input', { type: 'password', 'aria-label': L('Mot de passe'), placeholder: L('Mot de passe'), autocomplete: 'current-password' });
  root.style.display = 'block';
  fill(root, el('form', { class: 'login', onsubmit: async e => { e.preventDefault(); try { await api('POST', '/api/login', { name: n.value, password: p.value }); location.reload(); } catch (x) { err.textContent = x.message; } } },
    el('h1', {}, 'Vanne'), n, p, err, el('button', { class: 'btn main' }, L('Se connecter'))));
}

// ---------- cadre ----------
const VIEWS = { activity: [L('Activité'), activity], rules: [L('Règles'), rulesPage], filters: [L('Filtres'), filtersPage], quotas: ['Quotas', quotasPage], stats: [L('Statistiques'), statsPage], log: [L('Journal'), logPage], settings: [L('Réglages'), settingsPage] };
let page, live = () => {}, gauge;
function shell() {
  gauge = makeGauge();
  page = el('section', { class: 'page' });
  const nav = el('nav', { 'aria-label': 'Sections' }, Object.entries(VIEWS).map(([k, v]) => el('button', { 'data-v': k, onclick: () => go(k) }, v[0])), el('label', { class: 'prof' }), el('div', { class: 'state' }));
  fill(root, gauge.node, nav, page);
  drawProfile();
  go('activity');
}
function go(v) {
  view = v;
  if (v !== 'activity' && sel) { sel = null; gauge.load(); }
  for (const b of document.querySelectorAll('nav button')) b.dataset.v === v ? b.setAttribute('aria-current', 'page') : b.removeAttribute('aria-current');
  live = () => {};
  fill(page);
  page.scrollTop = 0;
  VIEWS[v][1]();
}
async function tick(s) {
  snap = s;
  if (s.ver !== ver) { await loadConfig(); if (!drag && !$('dialog[open]')) refresh(); }
  gauge.push(s);
  const st = $('.state');
  if (st) {
    const act = s.rules.filter(r => r.active).length;
    const t = cfg.settings.paused ? [L('Règles suspendues'), L('Le trafic passe librement.')] : s.error ? [L('Capture arrêtée'), ''] : s.sniffing ? [L('Observation'), L('Aucune règle n’agit sur le trafic.')] : [L('Contrôle actif'), L(act > 1 ? '{0} règles actives' : '{0} règle active', act)];
    if (st.dataset.t !== t.join()) { st.dataset.t = t.join(); fill(st, el('b', {}, t[0]), t[1]); }
  }
  live();
}
// Recharge la page en cours après une modification, sans perdre la position.
function refresh() { const y = page.scrollTop; if (view !== 'activity') { fill(page); VIEWS[view][1](); page.scrollTop = y; } }
async function save(kind, o) { const r = await api('POST', '/api/' + kind, o); await loadConfig(); refresh(); live(); return r; }
// Supprime des règles tout de suite, avec dix secondes pour changer d'avis.
const removeRules = tryDo(async rules => {
  const order = cfg.rules.map(r => r.id), reload = async () => { await loadConfig(); refresh(); live(); };
  await api('POST', '/api/rules/delete', rules.map(r => r.id));
  document.activeElement?.blur(); // sinon le panneau de l'application attend la fin de la saisie
  await reload();
  const many = rules.length > 1;
  toast(many ? L('{0} règles supprimées.', rules.length) : L('Règle supprimée : {0}.', rules[0].name || targetName(rules[0].target)), L('Annuler'), tryDo(async () => {
    await api('POST', '/api/rules/restore', { rules, order }); await reload(); toast(many ? L('Règles rétablies.') : L('Règle rétablie.'));
  }));
});
async function remove(kind, id) { await api('DELETE', `/api/${kind}/${id}`); await loadConfig(); refresh(); live(); }

// ---------- manomètre : trafic en direct ----------
function makeGauge() {
  const d = el('div', { style: '--c:var(--down)', title: L('Descente') }), u = el('div', { style: '--c:var(--up)', title: L('Montée') }), who = el('p', {});
  const cv = el('canvas', { role: 'img', 'aria-label': L('Débit des cinq dernières minutes') }), tip = el('div', { class: 'tip', hidden: true });
  const plot = el('div', { class: 'plot' }, cv, tip);
  const node = el('header', { class: 'gauge' }, el('div', { class: 'read' }, d, u, who), plot);
  let h = [], cur = null, hover = null;
  const load = async () => { cur = sel; const want = sel; const r = await api('GET', '/api/history?app=' + encodeURIComponent(sel || '')).catch(() => []); if (want === sel) { h = r; draw(); } };
  plot.onpointermove = e => { hover = e.offsetX; draw(); };
  plot.onpointerleave = () => { hover = null; draw(); };
  function draw() {
    const w = plot.clientWidth, H = plot.clientHeight, r = devicePixelRatio || 1;
    if (cv.width !== w * r || cv.height !== H * r) { cv.width = w * r; cv.height = H * r; }
    const c = cv.getContext('2d'), cs = getComputedStyle(document.documentElement), col = n => cs.getPropertyValue(n).trim();
    c.setTransform(r, 0, 0, r, 0, 0); c.clearRect(0, 0, w, H);
    let max = 1e4; for (const p of h) max = Math.max(max, p[0], p[1]);
    const mul = bits() ? 8 : 1, raw = max * mul, p10 = 10 ** Math.floor(Math.log10(raw)), top = [1, 2, 5, 10].map(x => x * p10).find(x => x >= raw) / mul;
    const R = 74, X = i => w - R - (h.length - 1 - i) * (w - R) / 299, Y = v => H - 8 - v / top * (H - 26);
    c.font = '12px ' + col('--num'); c.fillStyle = col('--mute'); c.strokeStyle = col('--line'); c.lineWidth = 1;
    for (const f of [0, .5, 1]) { const y = Math.round(Y(top * f)) + .5; c.beginPath(); c.moveTo(0, y); c.lineTo(w - R, y); c.stroke(); if (f) c.fillText(fmtRate(top * f), w - R + 8, y + 4); }
    for (const k of [0, 1]) {
      c.beginPath(); h.forEach((p, i) => c.lineTo(X(i), Y(p[k])));
      c.strokeStyle = col(k ? '--up' : '--down'); c.lineWidth = 2; c.lineJoin = 'round'; c.stroke();
      if (!k && h.length > 1) { c.lineTo(X(h.length - 1), Y(0)); c.lineTo(X(0), Y(0)); c.globalAlpha = .13; c.fillStyle = col('--down'); c.fill(); c.globalAlpha = 1; }
    }
    tip.hidden = true;
    if (hover != null && h.length) {
      const i = Math.round(h.length - 1 - (w - R - hover) * 299 / (w - R));
      if (i >= 0 && i < h.length) {
        c.strokeStyle = col('--mute'); c.lineWidth = 1; c.beginPath(); c.moveTo(X(i), 0); c.lineTo(X(i), H); c.stroke();
        const ago = h.length - 1 - i;
        tip.textContent = `${ago ? L('il y a {0}', (ago > 59 ? Math.floor(ago / 60) + ' min ' : '') + ago % 60 + ' s') : L('maintenant')}\n${DIRS.down} ${fmtRate(h[i][0])}\n${DIRS.up} ${fmtRate(h[i][1])}`;
        tip.hidden = false; tip.style.top = '8px'; tip.style.left = Math.min(Math.max(X(i) + 10, 0), w - 170) + 'px';
      }
    }
  }
  addEventListener('resize', draw);
  return {
    node, load,
    push(s) {
      if (cur !== sel || !h.length) load(); else {
        const a = sel && s.apps.find(x => x.key === sel);
        h.push(sel ? (a ? a.rate : [0, 0]) : s.total); if (h.length > 300) h.shift(); draw();
      }
      const a = sel && s.apps.find(x => x.key === sel), r = sel ? (a ? a.rate : [0, 0]) : s.total;
      setText(d, fmtRate(r[0])); setText(u, fmtRate(r[1])); setText(who, a ? a.name : L('Tout le PC'));
    }
  };
}

// ---------- la vanne ----------
const LO = 1e3, HI = 125e6, pos = v => Math.min(1, Math.max(0, Math.log(v / LO) / Math.log(HI / LO)));
const snapRate = p => { const v = LO * (HI / LO) ** p, m = 10 ** (Math.floor(Math.log10(v)) - 1); return Math.round(v / m) * m; };
const plain = r => !r.schedule?.length && !r.onQuota && !r.expires && (!r.profiles?.length || r.profiles.includes(cfg.settings.profile));
// Règle visée par un réglage rapide. Dans un profil, on ne touche jamais à la règle générale :
// own est la règle du profil, gen la règle générale qu'elle remplace.
// temp est un réglage temporaire en cours : il passe avant les deux.
const alive = r => r.temp && new Date(r.expires) > Date.now();
const quick = f => { const l = cfg.rules.filter(r => f(r) && plain(r)), gen = l.find(r => !r.profiles?.length), temp = cfg.rules.find(r => f(r) && alive(r)); return cfg.settings.profile ? { temp, own: l.find(r => r.profiles?.length), gen } : { temp, own: gen }; };
const shown = q => q.temp || q.own || q.gen;
const FREE = 1e12; // débit d'une règle de profil qui lève la limite générale
const here = () => cfg.settings.profile ? { profiles: [cfg.settings.profile] } : {};
const quickLimit = (app, dir) => quick(r => r.kind === 'limit' && r.target.kind === 'app' && r.target.id === app && r.dir === dir);
const appRule = (app, kind) => quick(r => r.kind === kind && r.target.kind === 'app' && r.target.id === app && (kind !== 'block' || r.dir === 'both'));
const setLimit = tryDo(async (app, dir, rate, scope) => {
  const { temp, own: o, gen } = quickLimit(app.key, dir);
  if (temp) { if (rate) await save('rule', { ...temp, rate, scope: scope || temp.scope }); else await remove('rule', temp.id); return; }
  if (!rate && gen?.enabled) rate = FREE;
  if (!rate) { if (o) await remove('rule', o.id); return; }
  await save('rule', { ...(o || { kind: 'limit', target: { kind: 'app', id: app.key }, dir, name: app.name, ...here() }), enabled: true, rate, scope: scope || o?.scope || 'shared' });
});
function valve(app, k) {
  const dir = k ? 'up' : 'down';
  const rate = el('span', {}), lim = el('button', { class: 'lim', title: L('Saisir une limite'), onclick: e => { e.stopPropagation(); if (canEdit()) limitDialog(app, dir); } });
  const flow = el('i'), shut = el('u'), gate = el('s');
  const pipe = el('div', { class: 'pipe', role: 'slider', tabindex: '0', 'aria-label': L(k ? 'Limite de montée de {0}' : 'Limite de descente de {0}', app.name), 'aria-valuemin': '0', 'aria-valuemax': '100', title: L('Glissez la vanne pour limiter ; tout à droite, elle est ouverte') }, flow, shut, gate);
  const node = el('div', { class: 'valve', style: `--c:var(--${dir})`, onclick: e => e.stopPropagation() }, el('div', { class: 'top' }, rate, lim), pipe);
  let val = 0, timer;
  const paint = v => {
    val = v; const p = v ? pos(v) : 1;
    node.classList.toggle('capped', !!v); gate.style.left = p * 100 + '%'; shut.style.left = p * 100 + '%';
    setText(lim, v ? 'max ' + fmtRate(v) : L('ouverte'));
    pipe.setAttribute('aria-valuenow', Math.round(p * 100)); pipe.setAttribute('aria-valuetext', v ? fmtRate(v) : L('ouverte'));
  };
  const at = e => { const b = pipe.getBoundingClientRect(), p = (e.clientX - b.left) / b.width; return p > .985 ? 0 : snapRate(Math.max(0, p)); };
  let mine = false;
  pipe.onpointerdown = e => { if (!canEdit() || e.button) return; mine = drag = true; pipe.setPointerCapture(e.pointerId); paint(at(e)); };
  pipe.onpointermove = e => { if (mine) paint(at(e)); };
  pipe.onpointerup = async () => { if (!mine) return; await setLimit(app, dir, val); mine = drag = false; };
  pipe.onpointercancel = () => { mine = drag = false; };
  pipe.onkeydown = e => {
    const s = { ArrowRight: .025, ArrowUp: .025, ArrowLeft: -.025, ArrowDown: -.025 }[e.key];
    if (!s || !canEdit()) return;
    e.preventDefault(); const p = (val ? pos(val) : 1) + s; mine = true; paint(p >= 1 ? 0 : snapRate(Math.max(0, p)));
    clearTimeout(timer); timer = setTimeout(async () => { await setLimit(app, dir, val); mine = false; }, 600);
  };
  return { node, update(r) { setText(rate, fmtRate(r)); flow.style.width = (r > 50 ? Math.max(1, pos(r) * 100) : 0) + '%'; if (!mine) { const q = shown(quickLimit(app.key, dir)); paint(q?.enabled && q.rate < FREE ? q.rate : 0); } } };
}
const shortDate = d => new Date(d).toLocaleString(LOC, { dateStyle: 'short', timeStyle: 'short' });
const durations = always => el('select', {}, opt({ ...(always && { '': L('Toujours') }), 30: L('Pendant 30 minutes'), 60: L('Pendant 1 heure'), 240: L('Pendant 4 heures'), morning: L('Jusqu’à demain, 6 h') }, always ? '' : '60'));
function until(v) {
  const d = new Date();
  if (v === 'morning') { d.setDate(d.getDate() + 1); d.setHours(6, 0, 0, 0); } else d.setTime(+d + v * 6e4);
  return d.toISOString();
}
function tempDialog(app) {
  const what = el('select', { autofocus: true }, opt({ down: L('Limiter la descente'), up: L('Limiter la montée'), block: L('Bloquer les connexions'), first: L('Passer avant les autres') }, 'down'));
  const v = unitInput(1e6, rateUnits()), fv = field(L('Débit maximal'), v), dur = durations();
  what.onchange = () => fv.style.display = ['down', 'up'].includes(what.value) ? '' : 'none';
  dialog(L('Réglage temporaire : {0}', app.name), [field(L('Effet'), what), fv, field(L('Durée'), dur), el('p', { class: 'mute' }, L('Il remplace le réglage habituel, qui revient de lui-même à la fin.'))], () => {
    const w = what.value, lim = w === 'down' || w === 'up', kind = lim ? 'limit' : w === 'block' ? 'block' : 'priority';
    if (lim && v.get() < 100) throw new Error(L('Indiquez un débit supérieur à zéro.'));
    const old = (lim ? quickLimit(app.key, w) : appRule(app.key, kind)).temp;
    return save('rule', { id: old?.id || '', kind, target: { kind: 'app', id: app.key }, name: app.name, enabled: true, temp: true, expires: until(dur.value), dir: lim ? w : 'both', scope: 'shared', rate: lim ? v.get() : 0, action: 'deny', level: 0 });
  }, L('Appliquer'));
}
function limitDialog(app, dir) {
  const o = shown(quickLimit(app.key, dir)), v = unitInput(o?.rate < FREE && o.rate || 1e6, rateUnits(), { autofocus: true, required: true });
  const sc = el('select', {}, el('option', { value: 'shared' }, L('Toute l’application')), el('option', { value: 'conn', selected: o?.scope === 'conn' }, L('Chaque connexion séparément')));
  const dur = o?.temp ? el('span', {}, L('Jusqu’au {0}', shortDate(o.expires))) : durations(true);
  dialog(L('{0} de {1}', DIRS[dir], app.name), [field(L('Débit maximal'), v), field(L('S’applique à'), sc), field(L('Durée'), dur)], () => {
    if (v.get() < 100) throw new Error(L('Indiquez un débit supérieur à zéro.'));
    if (dur.value) return save('rule', { kind: 'limit', target: { kind: 'app', id: app.key }, dir, name: app.name, enabled: true, rate: v.get(), scope: sc.value, temp: true, expires: until(dur.value) });
    return setLimit(app, dir, v.get(), sc.value);
  }, L('Limiter'), o?.rate < FREE && (() => setLimit(app, dir, 0)), L('Retirer la limite'));
}

// ---------- activité ----------
let sort = 'sess', query = '';
function icon(a) {
  const no = () => el('span', { class: 'noicon' }, (a.name || '?')[0].toUpperCase());
  if (a.key === '?' || !a.path) return no();
  const i = el('img', { src: '/api/icon?app=' + encodeURIComponent(a.key), alt: '' });
  i.onerror = () => i.replaceWith(no());
  return i;
}
function activity() {
  const rows = new Map(), body = el('tbody'), notices = el('div'), info = el('aside', { class: 'info' });
  const th = (k, t) => el('th', {}, el('button', { 'aria-pressed': String(sort === k), onclick: e => { sort = k; for (const b of e.target.closest('tr').querySelectorAll('button')) b.setAttribute('aria-pressed', b === e.target); live(); } }, t));
  const split = el('div', { class: 'split' }, el('div', { class: 'scroll' }, el('table', {}, el('thead', {}, el('tr', {}, th('name', 'Application'), th('down', L('Descente')), th('up', L('Montée')), el('th', {}, L('Priorité')), el('th', {}, L('Connexions')), th('sess', 'Total'))), body)), info);
  fill(page, notices, el('div', { class: 'head' }, el('h2', {}, L('Activité')), el('span', { class: 'sp' }), el('input', { type: 'search', placeholder: L('Application, domaine, adresse'), 'aria-label': L('Rechercher'), value: query, style: 'width:240px', oninput: e => { query = e.target.value.toLowerCase(); live(); } })), split);

  const pick = (kind, opts, title) => el('select', { title, 'aria-label': title, disabled: !canEdit(), onclick: e => e.stopPropagation() }, opts.map(([v, t]) => el('option', { value: v }, t)));
  function makeRow(a) {
    const tw = el('button', { class: 'tw', 'aria-label': L('Voir les connexions'), 'aria-expanded': 'false', onclick: e => { e.stopPropagation(); opened.has(a.key) ? opened.delete(a.key) : opened.add(a.key); live(); } }, '▸');
    const v = [valve(a, 0), valve(a, 1)], sub = el('small'), sess = el('td', { class: 'r' });
    const pr = pick('priority', LEVELS.map((t, i) => [String(i), t]), L('Priorité')), bl = pick('block', [['', L('Par défaut')], ...Object.entries(ACTIONS)], L('Connexions'));
    pr.onchange = tryDo(async () => {
      const { temp, own: o, gen } = appRule(a.key, 'priority');
      if (temp) { await save('rule', { ...temp, level: +pr.value }); return; }
      if (pr.value === '2' && !gen?.enabled) { if (o) await remove('rule', o.id); } else await save('rule', { ...(o || { kind: 'priority', target: { kind: 'app', id: a.key }, name: a.name, ...here() }), enabled: true, level: +pr.value });
    });
    bl.onchange = tryDo(async () => {
      const { temp, own: o } = appRule(a.key, 'block');
      if (temp) { if (bl.value) await save('rule', { ...temp, action: bl.value }); else await remove('rule', temp.id); return; }
      if (!bl.value) { if (o) await remove('rule', o.id); } else await save('rule', { ...(o || { kind: 'block', target: { kind: 'app', id: a.key }, name: a.name, dir: 'both', ...here() }), enabled: true, action: bl.value });
    });
    const tr = el('tr', { class: 'app', onclick: () => { sel = sel === a.key ? null : a.key; gauge.load(); live(); } },
      el('td', {}, el('div', { class: 'name' }, tw, icon(a), el('div', {}, el('b', { title: a.path }, a.name), sub))), el('td', {}, v[0].node), el('td', {}, v[1].node), el('td', {}, pr), el('td', {}, bl), sess);
    return { tr, conns: new Map(), update(a, fl) {
      tr.classList.toggle('idle', !fl.length); tr.classList.toggle('sel', sel === a.key);
      const b = shown(appRule(a.key, 'block')); tr.classList.toggle('cut', !!b?.enabled && b.action === 'deny');
      tw.setAttribute('aria-expanded', opened.has(a.key)); tw.style.visibility = fl.length ? '' : 'hidden';
      const den = fl.filter(f => f.state === 1).length;
      setText(sub, tempText(a.key) || (a.service ? a.service + ', ' : '') + (fl.length ? L(fl.length > 1 ? '{0} connexions' : '{0} connexion', fl.length) : L('inactive')) + (den ? ', ' + L(den > 1 ? '{0} bloquées' : '{0} bloquée', den) : ''));
      v[0].update(a.rate[0]); v[1].update(a.rate[1]);
      if (document.activeElement !== pr) { const p = shown(appRule(a.key, 'priority')); pr.value = p?.enabled ? String(p.level) : '2'; }
      if (document.activeElement !== bl) bl.value = b?.enabled ? b.action : '';
      setText(sess, fmtBytes(a.sess[0] + a.sess[1])); sess.title = L('Depuis le démarrage de Vanne : descente {0}, montée {1}', fmtBytes(a.sess[0]), fmtBytes(a.sess[1]));
    } };
  }
  function tempText(key) {
    const l = cfg.rules.filter(r => alive(r) && r.enabled && r.target.kind === 'app' && r.target.id === key).map(r => r.expires).sort();
    return l.length ? L('Temporaire jusqu’à {0}', new Date(l[0]).toLocaleTimeString(LOC, { hour: '2-digit', minute: '2-digit' })) : '';
  }
  function connRow(f) {
    const d = el('td', { class: 'num' }), u = el('td', { class: 'num' }), t = el('td', { class: 'r' }), h = el('span'), st = el('td', { colspan: '2' });
    const tr = el('tr', { class: 'conn' }, el('td', {}, h, el('span', { class: 'mute' }, ` :${f.port} ${f.proto.toUpperCase()}`)), d, u, st, t);
    tr.onclick = () => connDialog(f.id);
    tr.style.cursor = 'pointer';
    return { tr, update(f) { setText(h, f.domain || f.ip); setText(d, fmtRate(f.rate[0])); setText(u, fmtRate(f.rate[1])); setText(t, fmtBytes(f.bytes[0] + f.bytes[1])); tr.classList.toggle('denied', f.state === 1);
      setText(st, f.state === 1 ? (f.why ? L('Bloquée : {0}', f.why) : L('Bloquée')) : f.state === 2 ? L('En attente de réponse') : (f.in ? L('Entrante') : L('Sortante')) + (f.zone === 'lan' ? L(', réseau local') : '')); } };
  }
  let infoKey;
  live = () => {
    if (!snap) return;
    const by = new Map(); for (const f of snap.flows) (by.get(f.app) || by.set(f.app, []).get(f.app)).push(f);
    const hit = a => !query || (a.name + ' ' + a.path + ' ' + (cfg.tags[a.key] || []).join(' ')).toLowerCase().includes(query) || (by.get(a.key) || []).some(f => (f.domain + ' ' + f.ip).includes(query));
    const key = { name: a => 0, down: a => a.rate[0], up: a => a.rate[1], sess: a => a.sess[0] + a.sess[1] }[sort];
    const list = snap.apps.filter(hit).sort((a, b) => key(b) - key(a) || a.name.localeCompare(b.name, LANG));
    const order = [];
    for (const a of list) {
      const fl = by.get(a.key) || [];
      let r = rows.get(a.key); if (!r) rows.set(a.key, r = makeRow(a));
      r.update(a, fl); order.push(r.tr);
      if (opened.has(a.key)) {
        const seen = new Set();
        for (const f of fl.sort((x, y) => y.bytes[0] + y.bytes[1] - x.bytes[0] - x.bytes[1]).slice(0, 200)) { let c = r.conns.get(f.id); if (!c) r.conns.set(f.id, c = connRow(f)); c.update(f); seen.add(f.id); order.push(c.tr); }
        for (const k of r.conns.keys()) if (!seen.has(k)) r.conns.delete(k);
      }
    }
    // Ne touche au DOM que si l'ordre change, et jamais pendant un réglage.
    if (!drag && !body.contains(document.activeElement?.closest?.('select')) && (body.children.length !== order.length || order.some((n, i) => body.children[i] !== n))) fill(body, order);
    if (!list.length && !body.children.length) fill(body, el('tr', {}, el('td', { colspan: '6', class: 'mute' }, query ? L('Aucune application ne correspond.') : L('Le trafic apparaîtra ici dès qu’une application se connecte.'))));
    const n = [];
    if (snap.error) n.push(el('div', { class: 'notice' }, el('span', {}, el('b', {}, L('Le trafic n’est pas capturé. ')), snap.error + '.')));
    if (meta.remoteError) n.push(el('div', { class: 'notice' }, el('span', {}, meta.remoteError)));
    if (cfg.settings.paused) n.push(el('div', { class: 'notice calm' }, el('span', {}, L('Toutes les règles sont suspendues.')), canEdit() && el('button', { class: 'btn', onclick: () => setting({ paused: false }) }, L('Reprendre'))));
    if (canEdit() && meta.local && !cfg.settings.updates) n.push(el('div', { class: 'notice calm' }, el('span', {}, L('Vérifier une fois par jour si une nouvelle version de Vanne existe ? Vanne interroge GitHub, qui voit alors votre adresse IP, comme tout site web.')),
      el('button', { class: 'btn', onclick: tryDo(async () => { await setting({ updates: 'on' }); await checkUpdate(); }) }, L('Vérifier')), el('button', { class: 'btn', onclick: () => setting({ updates: 'off' }) }, L('Non merci'))));
    if (newer()) n.push(el('div', { class: 'notice calm' }, el('span', {}, L('Vanne {0} est disponible.', meta.latest)), updateLink(), canEdit() && el('button', { class: 'btn', onclick: () => setting({ updateSkip: meta.latest }) }, L('Ignorer cette version'))));
    if (cfg.settings.profile) n.push(el('div', { class: 'mute', style: 'margin-bottom:10px' }, L('Profil « {0} » : les limites, priorités et blocages choisis ici ne valent que pour lui.', profileName(cfg.settings.profile))));
    for (const p of snap.pending) n.push(el('div', { class: 'notice calm' }, el('span', {}, el('b', {}, p.name), L(p.in ? ' reçoit une connexion de ' : ' veut joindre '), p.host + ' :' + p.port), canEdit() && [
      el('button', { class: 'btn', onclick: () => answer(p.id, true, 'always') }, L('Toujours autoriser')), el('button', { class: 'btn danger', onclick: () => answer(p.id, false, 'always') }, L('Toujours bloquer'))]));
    const sig = [snap.error, meta.remoteError, cfg.settings.paused, cfg.settings.updates, newer(), profileName(cfg.settings.profile), ...snap.pending.map(p => p.id)].join();
    if (notices.dataset.s !== sig) { notices.dataset.s = sig; fill(notices, n); }
    const a = snap.apps.find(x => x.key === sel);
    split.style.gridTemplateColumns = a ? '' : 'minmax(0,1fr)'; info.hidden = !a; if (!a) { infoKey = null; info.style.display = 'none'; return; }
    info.style.display = '';
    const fl = by.get(a.key) || [], k = a.key + ver + new Set(fl.map(f => f.pid)).size;
    if (infoKey !== k && !info.contains(document.activeElement)) { infoKey = k; appInfo(info, a, fl); }
  };
  live();
}
const newer = () => meta.latest && meta.latest !== cfg.settings.updateSkip && meta.latest;
const updateLink = () => meta.canOpen ? el('button', { class: 'btn main', onclick: tryDo(() => api('POST', '/api/update/open')) }, L('Voir et télécharger')) : el('a', { class: 'btn main', href: meta.latestURL, target: '_blank', rel: 'noreferrer' }, L('Voir et télécharger'));
async function checkUpdate() { const r = await api('POST', '/api/update/check'); await loadConfig(); refresh(); live(); toast(r.latest ? L('Vanne {0} est disponible.', r.latest) : L('Vous avez la dernière version.')); }
const answer = tryDo((id, allow, scope) => api('POST', '/api/answer', { id, allow, scope }));
function appInfo(n, a, fl) {
  const tags = cfg.tags[a.key] || [], setTags = tryDo(async t => { await api('POST', '/api/tags', { app: a.key, tags: t }); await loadConfig(); document.activeElement.blur(); live(); });
  const inp = el('input', { placeholder: L('Ajouter une étiquette'), 'aria-label': L('Ajouter une étiquette'), style: 'width:100%', onkeydown: e => { const v = e.target.value.trim(); if (e.key === 'Enter' && v && !tags.includes(v)) setTags([...tags, v]); } });
  const rules = cfg.rules.filter(r => r.target.kind === 'app' && r.target.id === a.key);
  const u = [...new Set(fl.map(f => f.user).filter(Boolean))], p = [...new Set(fl.map(f => f.pid))];
  const pair = (t, v) => v && el('div', {}, el('dt', {}, t), el('dd', {}, v));
  fill(n, el('h3', {}, a.name), el('dl', {}, pair(L('Emplacement'), a.path), pair('Service', a.service), pair(L('Utilisateur'), u.join(', ')), pair(L('Processus'), p.join(', '))),
    el('div', {}, el('div', { class: 'tags' }, tags.map(t => el('span', { class: 'tag' }, t, canEdit() && el('button', { 'aria-label': L('Retirer {0}', t), onclick: () => setTags(tags.filter(x => x !== t)) }, '×'))))), canEdit() && inp,
    rules.length > 0 && el('div', {}, el('dt', { class: 'mute' }, L('Règles')), rules.map(r => el('div', {}, el('button', { class: 'link', onclick: () => ruleDialog(r) }, describe(r)))), canEdit() && el('button', { class: 'btn danger', style: 'margin-top:6px', onclick: () => removeRules(rules) }, rules.length > 1 ? L('Supprimer ces {0} règles', rules.length) : L('Supprimer cette règle'))),
    canEdit() && el('div', { class: 'row' }, el('button', { class: 'btn', onclick: () => tempDialog(a) }, L('Réglage temporaire')), el('button', { class: 'btn', title: L('L’application peut se reconnecter aussitôt.'), onclick: () => cut({ app: a.key }) }, L('Couper ses connexions')), ['limit', 'quota', 'block'].map(k => el('button', { class: 'btn', onclick: () => ruleDialog({ kind: k, name: a.name, target: { kind: 'app', id: a.key } }) }, { limit: L('Limite programmée'), quota: 'Quota', block: L('Règle de pare-feu') }[k]))));
}
const cut = tryDo(async what => { const r = await api('POST', '/api/cut', what); toast(L(r.cut > 1 ? '{0} connexions coupées.' : 'Connexion coupée.', r.cut)); });
function connDialog(id) {
  const f = snap.flows.find(x => x.id === id); if (!f) return toast(L('Cette connexion est terminée.'));
  const out = el('dd', { class: 'mute' }, el('button', { type: 'button', class: 'btn', onclick: async () => {
    out.textContent = L('Recherche…');
    try { const w = await api('GET', '/api/whois?ip=' + encodeURIComponent(f.ip)); out.textContent = [w.org, w.name, w.country, w.range, w.reverse].filter(Boolean).join('\n') || L('Aucune information'); out.style.whiteSpace = 'pre-line'; } catch (e) { out.textContent = e.message; }
  } }, L('Chercher à qui est cette adresse (envoie l’adresse à rdap.org)')));
  const host = f.domain || f.ip, app = snap.apps.find(a => a.key === f.app);
  const mk = tryDo(async kind => {
    d.close();
    const fi = await api('POST', '/api/filter', { name: L('{0} vers {1}', app.name, host), match: 'all', conds: [{ field: 'app', value: app.key }, f.domain ? { field: 'domain', value: f.domain } : { field: 'ip', value: f.ip }] });
    await loadConfig(); ruleDialog({ kind, name: fi.name, target: { kind: 'filter', id: fi.id } });
  });
  const d = dialog(host, [el('div', { class: 'info', style: 'padding:0;position:static' }, el('dl', {}, [['Application', app?.name], [L('Adresse'), f.ip + ' :' + f.port + ' ' + f.proto.toUpperCase()], [L('Adresse locale'), f.local], [L('Processus'), f.pid + (f.user ? ', ' + f.user : '')], [L('Ouverte à'), new Date(f.since * 1e3).toLocaleTimeString(LOC)], [L('Reçu, envoyé'), fmtBytes(f.bytes[0]) + ', ' + fmtBytes(f.bytes[1])]].map(([a, b]) => el('div', {}, el('dt', {}, a), el('dd', {}, b))), canEdit() && el('div', {}, el('dt', {}, L('Propriétaire')), out))),
    canEdit() && app && el('div', { class: 'row' }, f.proto === 'tcp' && f.state !== 1 && el('button', { type: 'button', class: 'btn danger', title: L('L’application peut se reconnecter aussitôt.'), onclick: () => { d.close(); cut({ id: f.id }); } }, L('Couper maintenant')), el('button', { type: 'button', class: 'btn', onclick: () => mk('limit') }, L('Limiter cette destination')), el('button', { type: 'button', class: 'btn', onclick: () => mk('block') }, L('Bloquer cette destination')))]);
}

// ---------- dialogues ----------
const field = (t, c, top) => el('label', { class: 'field' + (top ? ' top' : '') }, el('span', {}, t), c);
const group = (t, c) => el('div', { class: 'field top' }, el('span', {}, t), c);
function dialog(title, body, ok, okText, del, delText = L('Supprimer')) {
  const err = el('p', { class: 'err', role: 'alert' });
  const guard = f => async e => { e?.preventDefault(); try { await f(); d.close(); } catch (x) { err.textContent = x.message; } };
  const d = el('dialog', { 'aria-label': title, onclose: () => { d.remove(); refresh(); } }, el('form', { onsubmit: ok ? guard(ok) : e => { e.preventDefault(); d.close(); } }, el('h2', {}, title), body, err,
    el('div', { class: 'acts' }, del && el('button', { type: 'button', class: 'btn danger', style: 'margin-right:auto', onclick: guard(del) }, delText), ok && el('button', { type: 'button', class: 'btn', onclick: () => d.close() }, L('Annuler')), el('button', { class: 'btn main' }, okText || L('Fermer')))));
  document.body.append(d); d.showModal(); return d;
}
const opt = (o, v) => Object.entries(o).map(([k, t]) => el('option', { value: k, selected: k === String(v) }, t));
function appChoices() { const m = new Map(meta.apps?.map(a => [a.key, a.name])); for (const a of snap?.apps || []) m.set(a.key, a.name + (a.service && a.name !== a.service ? ` (${a.service})` : '')); m.delete('?'); return [...m].sort((a, b) => a[1].localeCompare(b[1], LANG)); }
const targetName = t => t.kind === 'all' ? L('Tout le trafic') : t.kind === 'tag' ? L('Étiquette {0}', t.id) : t.kind === 'filter' ? cfg.filters.find(f => f.id === t.id)?.name || L('Filtre supprimé') : new Map(appChoices()).get(t.id) || t.id;
function describe(r) {
  const more = [r.temp && L('temporaire'), r.profiles?.length && L(r.profiles.length > 1 ? 'profils {0}' : 'profil {0}', r.profiles.map(profileName).join(', ')), r.schedule?.length && L('selon l’horaire'), r.onQuota && L('une fois le quota atteint'), r.expires && L('jusqu’au {0}', new Date(r.expires).toLocaleString(LOC, { dateStyle: 'short', timeStyle: 'short' }))].filter(Boolean).join(', ');
  const t = { limit: () => r.rate >= FREE ? L('{0} sans limite', DIRS[r.dir]) : L('{0} à {1} max', DIRS[r.dir], fmtRate(r.rate)) + ({ app: L(' par application'), conn: L(' par connexion') }[r.scope] || ''), priority: () => L('Priorité {0}', LEVELS[r.level].toLowerCase()),
    block: () => (r.action === 'ask' ? L('Demander pour') : ACTIONS[r.action]) + { in: L(' les connexions entrantes'), out: L(' les connexions sortantes'), both: L(' les connexions') }[r.dir],
    quota: () => L('{0} {1}, puis {2}', fmtBytes(r.bytes), PERIODS[r.period], { notify: L('prévenir'), block: L('bloquer'), limit: L('limiter à {0}', fmtRate(r.rate)) }[r.onReach]) }[r.kind]();
  return t + (more ? ', ' + more : '');
}
function ruleDialog(r0) {
  if (!canEdit()) return;
  const r = { kind: 'limit', dir: r0.kind === 'block' ? 'both' : 'down', rate: 1e6, scope: 'shared', level: 1, action: 'deny', bytes: 50e9, period: 'month', startDay: 1, onReach: 'notify', target: { kind: 'all' }, enabled: true, ...r0, schedule: structuredClone(r0.schedule || []), profiles: [...(r0.profiles || (r0.id ? [] : here().profiles) || [])] };
  const name = el('input', { value: r.name || '' });
  const kind = el('select', { disabled: !!r.id }, opt({ limit: L('Limite de débit'), priority: L('Priorité'), block: L('Pare-feu'), quota: 'Quota' }, r.kind));
  const tk = el('select', { 'aria-label': L('Type de cible') }, opt({ all: L('Tout le trafic'), app: 'Application', tag: L('Étiquette'), filter: L('Filtre') }, r.target.kind));
  const ti = el('select', { 'aria-label': L('Cible'), style: 'flex:1' }), fields = el('div', { style: 'display:grid;gap:14px' });
  const fillT = () => {
    const l = { app: appChoices, tag: () => [...new Set(Object.values(cfg.tags).flat())].map(t => [t, t]), filter: () => cfg.filters.map(f => [f.id, f.name]), all: () => [] }[tk.value]();
    if (tk.value === 'app' && r.target.kind === 'app' && r.target.id && !l.some(x => x[0] === r.target.id)) l.push([r.target.id, r.target.id]);
    ti.hidden = tk.value === 'all'; fill(ti, l.map(([v, t]) => el('option', { value: v, selected: v === r.target.id }, t)));
    if (!l.length && tk.value === 'tag') fill(ti, el('option', { value: '' }, L('Aucune étiquette créée')));
  };
  let get;
  const build = () => {
    const k = kind.value, dir = el('select', {}, opt(k === 'block' ? { both: L('Entrantes et sortantes'), out: L('Sortantes'), in: L('Entrantes') } : DIRS, r.dir));
    if (k === 'limit') { const v = unitInput(r.rate, rateUnits()), s = el('select', {}, opt({ shared: L('Débit partagé par toute la cible'), app: L('Ce débit pour chaque application'), conn: L('Ce débit pour chaque connexion') }, r.scope)); fill(fields, field(L('Sens'), dir), field(L('Débit maximal'), v), field(L('Partage'), s)); get = () => ({ dir: dir.value, rate: v.get(), scope: s.value }); }
    if (k === 'priority') { const l = el('select', {}, LEVELS.map((t, i) => el('option', { value: String(i), selected: i === r.level }, t))); fill(fields, field(L('Niveau'), l)); get = () => ({ level: +l.value }); }
    if (k === 'block') { const a = el('select', {}, opt(ACTIONS, r.action)); fill(fields, field('Action', a), field(L('Connexions'), dir)); get = () => ({ dir: dir.value, action: a.value }); }
    if (k === 'quota') {
      const b = unitInput(r.bytes, byteUnits), p = el('select', {}, opt(PERIODS, r.period)), sd = el('input', { type: 'number', min: '1', max: '31', value: String(r.startDay || 1), style: 'width:80px' }), o = el('select', {}, opt({ notify: L('Me prévenir'), block: L('Bloquer'), limit: L('Limiter le débit') }, r.onReach)), v = unitInput(r.rate, rateUnits());
      const fs = field(L('Jour de remise à zéro'), sd), fv = field(L('Débit réduit'), v), sync = () => { fs.hidden = p.value !== 'month'; fv.hidden = o.value !== 'limit'; fs.style.display = fs.hidden ? 'none' : ''; fv.style.display = fv.hidden ? 'none' : ''; };
      p.onchange = o.onchange = sync; fill(fields, field('Volume', b), field(L('Période'), p), fs, field(L('Compter'), dir), field(L('Quota atteint'), o), fv); sync();
      get = () => ({ dir: dir.value, bytes: b.get(), period: p.value, startDay: +sd.value, onReach: o.value, rate: o.value === 'limit' ? v.get() : 0 });
    }
  };
  kind.onchange = () => { if (kind.value === 'block' && !['in', 'out', 'both'].includes(r.dir) || kind.value !== 'block' && !DIRS[r.dir]) r.dir = 'both'; build(); };
  tk.onchange = fillT; fillT(); build();
  const slots = el('div', { style: 'display:grid;gap:6px' });
  const drawSlots = () => fill(slots, r.schedule.map((s, i) => el('div', { class: 'slot' }, el('div', { class: 'days' }, DAYS.map((d, k) => el('label', {}, el('input', { type: 'checkbox', checked: s.days.includes(k + 1), onchange: e => { s.days = e.target.checked ? [...s.days, k + 1].sort() : s.days.filter(x => x !== k + 1); } }), d))),
    el('div', { class: 'row' }, L('de'), el('input', { type: 'time', value: s.from, 'aria-label': L('Début'), onchange: e => s.from = e.target.value }), L('à'), el('input', { type: 'time', value: s.to, 'aria-label': L('Fin'), onchange: e => s.to = e.target.value }), el('button', { type: 'button', class: 'link', onclick: () => { r.schedule.splice(i, 1); drawSlots(); } }, L('Retirer'))))),
    el('button', { type: 'button', class: 'btn', style: 'justify-self:start', onclick: () => { r.schedule.push({ days: [1, 2, 3, 4, 5], from: '18:00', to: '23:00' }); drawSlots(); } }, r.schedule.length ? L('Ajouter une plage') : L('Limiter à certaines heures')));
  drawSlots();
  const exp = el('input', { type: 'datetime-local', value: r.expires ? new Date(new Date(r.expires) - new Date().getTimezoneOffset() * 6e4).toISOString().slice(0, 16) : '' });
  const quotas = cfg.rules.filter(q => q.kind === 'quota' && q.id !== r.id), oq = el('select', {}, el('option', { value: '' }, L('Toujours')), quotas.map(q => el('option', { value: q.id, selected: q.id === r.onQuota }, L('Quand « {0} » est atteint', q.name || describe(q)))));
  const profs = el('div', { style: 'display:grid;gap:6px' }, el('div', { class: 'days' }, cfg.profiles.map(p => el('label', {}, el('input', { type: 'checkbox', checked: r.profiles.includes(p.id), onchange: e => { r.profiles = e.target.checked ? [...r.profiles, p.id] : r.profiles.filter(x => x !== p.id); } }), p.name))),
    el('small', { class: 'mute' }, L('Sans choix, la règle agit dans tous les profils. Une règle de profil remplace la même règle générale.')));
  const known = r.id && cfg.rules.some(x => x.id === r.id);
  dialog(known ? L('Modifier la règle') : L('Nouvelle règle'), [field('Type', kind), group(L('Cible'), el('span', { class: 'row' }, tk, ti)), fields, field(L('Nom'), name), cfg.profiles.length > 0 && group(L('Profils'), profs), group(L('Horaires'), slots), field(L('Expire le'), exp), quotas.length > 0 && field('Active', oq)], async () => {
    if (tk.value !== 'all' && !ti.value) throw new Error(L('Choisissez une cible.'));
    if (r.schedule.some(s => !s.days.length)) throw new Error(L('Cochez au moins un jour pour chaque plage horaire.'));
    const t = { kind: tk.value, id: tk.value === 'all' ? '' : ti.value };
    await save('rule', { id: r.id || '', kind: kind.value, enabled: r.enabled, target: t, name: name.value.trim() || targetName(t), level: 0, ...get(), temp: !!(r.temp && exp.value), schedule: r.schedule, profiles: r.profiles, expires: exp.value ? new Date(exp.value).toISOString() : null, onQuota: kind.value === 'quota' ? '' : oq.value });
  }, known ? L('Enregistrer') : L('Créer la règle'), known && (() => remove('rule', r.id)));
}

// ---------- règles ----------
const KIND = { limit: L('Limite'), priority: L('Priorité'), block: L('Pare-feu'), quota: 'Quota' };
function rulesPage() {
  const list = cfg.rules.filter(r => r.kind !== 'quota'), state = new Map();
  const move = tryDo(async (r, d) => { const ids = cfg.rules.map(x => x.id), i = ids.indexOf(r.id), o = ids.indexOf(list[list.indexOf(r) + d].id); ids.splice(i, 1); ids.splice(o, 0, r.id); await api('POST', '/api/order', ids); await loadConfig(); refresh(); });
  const def = el('select', { 'aria-label': L('Connexions sans règle'), disabled: !canEdit(), onchange: e => setting({ defaultAction: e.target.value }) }, opt(ACTIONS, cfg.settings.defaultAction));
  fill(page, el('div', { class: 'head' }, el('h2', {}, L('Règles')), el('span', { class: 'sp' }), el('span', { class: 'row' }, L('Connexions Internet sans règle'), def), canEdit() && list.length > 1 && el('button', { class: 'btn danger', onclick: () => dialog(L('Supprimer toutes les règles ?'), [el('p', {}, L('Les {0} règles de cette page seront supprimées et cesseront d’agir aussitôt. Les quotas et les filtres restent en place.', list.length))], () => removeRules(list), L('Tout supprimer')) }, L('Tout supprimer')), canEdit() && el('button', { class: 'btn main', onclick: () => ruleDialog({}) }, L('Nouvelle règle'))),
    (canEdit() || cfg.profiles.length > 0) && el('div', { class: 'profs' }, el('b', {}, L('Profils')), cfg.profiles.map(p => el('button', { class: 'link', disabled: !canEdit(), title: L('Modifier le profil'), onclick: () => profileDialog(p) }, p.name)),
      !cfg.profiles.length && el('span', { class: 'mute' }, L('Un profil, comme « Jeu », regroupe des règles qui n’agissent que lorsque vous le choisissez.')), canEdit() && el('button', { class: 'btn', onclick: () => profileDialog() }, L('Nouveau profil'))),
    !list.length ? el('div', { class: 'empty' }, el('p', {}, L('Aucune règle. Dans Activité, glissez la vanne d’une application pour la limiter, ou créez ici une règle avec horaire, filtre ou étiquette.'))) :
    el('div', { class: 'scroll' }, el('table', {}, el('thead', {}, el('tr', {}, ['Active', L('Cible'), 'Type', L('Effet'), L('État'), ''].map(t => el('th', {}, t)))), el('tbody', {}, list.map((r, i) => {
      const st = el('td'); state.set(r.id, st);
      return el('tr', { class: r.enabled ? '' : 'off' }, el('td', {}, el('input', { type: 'checkbox', checked: r.enabled, disabled: !canEdit(), 'aria-label': L('Activer {0}', r.name || ''), onchange: tryDo(e => save('rule', { ...r, enabled: e.target.checked })) })), el('td', {}, el('b', {}, targetName(r.target)), r.name && r.name !== targetName(r.target) ? el('div', { class: 'mute' }, r.name) : ''), el('td', {}, KIND[r.kind]), el('td', {}, canEdit() ? el('button', { class: 'link', onclick: () => ruleDialog(r) }, describe(r)) : describe(r)), st,
        el('td', { class: 'r' }, canEdit() && [el('button', { class: 'btn', disabled: !i, 'aria-label': L('Monter'), onclick: () => move(r, -1) }, '↑'), ' ', el('button', { class: 'btn', disabled: i === list.length - 1, 'aria-label': L('Descendre'), onclick: () => move(r, 1) }, '↓'), ' ', el('button', { class: 'btn danger', 'aria-label': L('Supprimer la règle {0}', r.name || targetName(r.target)), onclick: () => removeRules([r]) }, L('Supprimer'))]));
    })))), list.length > 1 && el('p', { class: 'mute', style: 'margin-top:10px' }, L('Pour le pare-feu et les priorités, la première règle qui correspond l’emporte. Les limites se cumulent.')));
  live = () => { for (const v of snap?.rules || []) { const n = state.get(v.id); if (!n) continue; const r = cfg.rules.find(x => x.id === v.id), t = !r?.enabled ? L('désactivée') : v.active ? L('agit') : r.profiles?.length && !r.profiles.includes(cfg.settings.profile) ? L('hors profil') : r?.enabled && snap.rules.some(x => x.active && replaces(cfg.rules.find(y => y.id === x.id), r)) ? L('remplacée') : L('en attente'); if (n.dataset.t !== t) { n.dataset.t = t; fill(n, el('span', { class: 'pill' + (v.active ? ' on' : '') }, t)); } } };
  live();
}

const level = r => r.temp ? 2 : r.profiles?.length ? 1 : 0;
const replaces = (a, b) => a && level(a) > level(b) && a.kind === b.kind && a.target.kind === b.target.kind && (a.target.id || '') === (b.target.id || '') && (a.kind === 'priority' || a.dir === b.dir);
function profileDialog(p) {
  const name = el('input', { value: p?.name || '', required: true, maxlength: '40', autofocus: true, placeholder: p ? '' : L('Jeu') });
  const own = p ? cfg.rules.filter(r => r.profiles?.length === 1 && r.profiles[0] === p.id).length : 0;
  let apps = [...(p?.apps || [])];
  const inp = el('input', { placeholder: L('jeu.exe'), 'aria-label': L('Ajouter une application'), list: 'proflist', style: 'flex:1', onkeydown: e => { if (e.key === 'Enter' && inp.value.trim()) { e.preventDefault(); add(); } }, oninput: () => { if (known.some(([k]) => k === inp.value)) add(); } });
  const known = appChoices().filter(([k]) => k.includes('\\') && !k.includes('|')), names = new Map(known), tags = el('div', { class: 'tags' });
  const add = () => { const v = inp.value.trim(); if (v && !apps.includes(v)) apps.push(v); inp.value = ''; draw(); };
  const draw = () => fill(tags, apps.map(a => el('span', { class: 'tag', title: a }, names.get(a) || a, el('button', { type: 'button', 'aria-label': L('Retirer {0}', names.get(a) || a), onclick: () => { apps = apps.filter(x => x !== a); draw(); } }, '×'))));
  draw();
  dialog(p ? L('Modifier le profil') : L('Nouveau profil'), [field(L('Nom'), name), group(L('Choisir quand démarre'), el('div', { style: 'display:grid;gap:6px' }, tags, el('div', { class: 'row' }, inp, el('button', { type: 'button', class: 'btn', onclick: add }, L('Ajouter'))), el('small', { class: 'mute' }, L('Facultatif. Le profil est choisi tant qu’une de ces applications tourne. Écrivez le nom du fichier, comme jeu.exe, ou prenez une application de la liste.')), el('datalist', { id: 'proflist' }, known.map(([k, t]) => el('option', { value: k }, t))))), own > 0 && el('p', { class: 'mute' }, L(own > 1 ? 'Supprimer ce profil supprime aussi ses {0} règles.' : 'Supprimer ce profil supprime aussi sa règle.', own))], async () => {
    add();
    await save('profile', { id: p?.id || '', name: name.value, apps });
    if (!p) toast(L('Profil créé. Choisissez-le dans le menu de gauche, puis réglez vos applications.'));
  }, p ? L('Enregistrer') : L('Créer le profil'), p && (() => remove('profile', p.id)));
}

// ---------- filtres ----------
const FIELDS = { app: ['Application', L('steam.exe, C:\\Jeux\\*')], tag: [L('Étiquette'), L('jeux')], domain: [L('Domaine'), 'example.com, *.cdn.net'], ip: [L('Adresse distante'), '10.0.0.0/8, 1.2.3.4-1.2.3.9'], rport: [L('Port distant'), '80, 443, 27000-27100'], lport: [L('Port local'), '5000-5100'], proto: [L('Protocole'), 'tcp'], dir: [L('Sens d’ouverture'), 'in'], zone: ['Zone', 'internet'], service: [L('Service Windows'), 'wuauserv'], user: [L('Utilisateur'), 'Marie'], pid: [L('Numéro de processus'), '1234'] };
const CHOICES = { proto: { tcp: 'TCP', udp: 'UDP' }, dir: { in: L('Entrante'), out: L('Sortante') }, zone: { internet: 'Internet', lan: L('Réseau local') } };
const condText = c => FIELDS[c.field][0] + L(c.not ? ' n’est pas ' : ' est ') + (CHOICES[c.field]?.[c.value] || (c.field === 'app' ? new Map(appChoices()).get(c.value) : 0) || c.value);
function filtersPage() {
  fill(page, el('div', { class: 'head' }, el('h2', {}, L('Filtres')), el('span', { class: 'sp' }), canEdit() && el('button', { class: 'btn main', onclick: () => filterDialog() }, L('Nouveau filtre'))),
    el('p', { class: 'mute', style: 'margin-bottom:12px' }, L('Un filtre désigne un trafic précis. Il sert ensuite de cible à une limite, une priorité, un quota ou une règle de pare-feu.')),
    el('div', { class: 'scroll' }, el('table', {}, el('thead', {}, el('tr', {}, [L('Nom'), 'Conditions', L('Connexions'), L('Règles')].map(t => el('th', {}, t)))), el('tbody', {}, cfg.filters.map(f => el('tr', {}, el('td', {}, canEdit() ? el('button', { class: 'link', onclick: () => filterDialog(f) }, el('b', {}, f.name)) : f.name), el('td', {}, f.conds.map(condText).join(L(f.match === 'any' ? ' ou ' : ' et '))), el('td', {}, f.match === 'any' ? L('une suffit') : L('toutes requises')), el('td', { class: 'num' }, String(cfg.rules.filter(r => r.target.kind === 'filter' && r.target.id === f.id).length))))))));
}
function filterDialog(f0) {
  const f = structuredClone(f0 || { name: '', match: 'all', conds: [{ field: 'app', value: '' }] }), name = el('input', { value: f.name, required: true }), match = el('select', {}, opt({ all: L('Toutes les conditions'), any: L('Au moins une condition') }, f.match)), box = el('div', { style: 'display:grid;gap:8px' });
  const draw = () => fill(box, f.conds.map((c, i) => el('div', { class: 'slot' }, el('div', { class: 'row' },
    el('select', { 'aria-label': L('Champ'), onchange: e => { c.field = e.target.value; c.value = CHOICES[c.field] ? Object.keys(CHOICES[c.field])[0] : ''; draw(); } }, Object.entries(FIELDS).map(([k, v]) => el('option', { value: k, selected: k === c.field }, v[0]))),
    el('select', { 'aria-label': L('Comparaison'), onchange: e => c.not = e.target.value === '1' }, el('option', { value: '0' }, L('est')), el('option', { value: '1', selected: !!c.not }, L('n’est pas'))),
    f.conds.length > 1 && el('button', { type: 'button', class: 'link', onclick: () => { f.conds.splice(i, 1); draw(); } }, L('Retirer'))),
    CHOICES[c.field] ? el('select', { 'aria-label': L('Valeur'), onchange: e => c.value = e.target.value }, opt(CHOICES[c.field], c.value)) : el('input', { 'aria-label': L('Valeur'), value: c.value, placeholder: FIELDS[c.field][1], oninput: e => c.value = e.target.value, list: c.field === 'app' ? 'applist' : null }))),
    el('button', { type: 'button', class: 'btn', style: 'justify-self:start', onclick: () => { f.conds.push({ field: 'domain', value: '' }); draw(); } }, L('Ajouter une condition')), el('datalist', { id: 'applist' }, appChoices().map(([k, n]) => el('option', { value: k }, n))));
  draw();
  dialog(f0 ? L('Modifier le filtre') : L('Nouveau filtre'), [field(L('Nom'), name), field(L('Il faut remplir'), match), group('Conditions', box), el('p', { class: 'mute' }, L('Séparez plusieurs valeurs par des virgules. * remplace n’importe quels caractères.'))], () => save('filter', { ...f, name: name.value, match: match.value }), f0 ? L('Enregistrer') : L('Créer le filtre'), f0 && (() => remove('filter', f0.id)));
}

// ---------- quotas ----------
function quotasPage() {
  const list = cfg.rules.filter(r => r.kind === 'quota'), nodes = new Map();
  fill(page, el('div', { class: 'head' }, el('h2', {}, 'Quotas'), el('span', { class: 'sp' }), canEdit() && el('button', { class: 'btn main', onclick: () => ruleDialog({ kind: 'quota', dir: 'both' }) }, L('Nouveau quota'))),
    !list.length && el('div', { class: 'empty' }, el('p', {}, L('Aucun quota. Un quota compte les données échangées et peut prévenir, ralentir ou bloquer une fois le volume atteint. Utile en partage de connexion mobile.'))),
    list.map(r => {
      const bar = el('i'), txt = el('span', { class: 'num' }), n = el('div', { class: 'quota' }, el('div', {}, el('b', {}, r.name || targetName(r.target)), el('div', { class: 'mute' }, L('{0} : {1}', targetName(r.target), describe(r)) + (r.enabled ? '' : L(' (désactivé)')))),
        canEdit() && el('div', { class: 'row' }, el('button', { class: 'btn', onclick: tryDo(async () => { await api('POST', `/api/quota/${r.id}/reset`); toast(L('Compteur remis à zéro.')); }) }, L('Remettre à zéro')), el('button', { class: 'btn', onclick: () => ruleDialog(r) }, L('Modifier')), el('button', { class: 'btn danger', 'aria-label': L('Supprimer le quota {0}', r.name || targetName(r.target)), onclick: () => removeRules([r]) }, L('Supprimer'))), el('div', { class: 'bar' }, bar), txt);
      nodes.set(r.id, { n, bar, txt, r }); return n;
    }));
  live = () => { for (const v of snap?.rules || []) { const x = nodes.get(v.id); if (!x) continue; const p = v.used / x.r.bytes; x.bar.style.width = Math.min(100, p * 100) + '%'; x.n.classList.toggle('hit', v.reached); setText(x.txt, L('{0} sur {1} ({2} %)', fmtBytes(v.used), fmtBytes(x.r.bytes), nf(p * 100, 0)) + (v.reached ? L(', atteint') : '')); } };
  live();
}

// ---------- statistiques ----------
let statQ = { range: 'day', app: '', zone: '' };
function range(k) {
  const n = new Date(), d = new Date(n.getFullYear(), n.getMonth(), n.getDate()), e = n / 1e3 + 1;
  const from = { hour: () => n - 36e5, day: () => +d, week: () => +new Date(d.getFullYear(), d.getMonth(), d.getDate() - 6), month: () => +new Date(d.getFullYear(), d.getMonth(), d.getDate() - 29), year: () => +new Date(d.getFullYear() - 1, d.getMonth() + 1, 1) }[k]();
  return [Math.floor(from / 1e3), Math.ceil(e)];
}
function slots(step, from, to) { // toutes les tranches, même vides
  const out = [], p = x => String(x).padStart(2, '0'), d = new Date(from * 1e3), end = to * 1e3;
  if (step === 'min') d.setMinutes(Math.floor(d.getMinutes() / 5) * 5, 0, 0); else if (step === 'hour') d.setMinutes(0, 0, 0); else d.setHours(0, 0, 0, 0);
  if (step === 'month') d.setDate(1);
  while (d < end && out.length < 400) {
    const day = `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
    out.push({ min: `${day}T${p(d.getHours())}:${p(d.getMinutes())}`, hour: `${day}T${p(d.getHours())}:00`, day, month: day.slice(0, 7) }[step]);
    if (step === 'min') d.setMinutes(d.getMinutes() + 5); else if (step === 'hour') d.setHours(d.getHours() + 1); else if (step === 'day') d.setDate(d.getDate() + 1); else d.setMonth(d.getMonth() + 1);
  }
  return [...new Set(out)];
}
const slotLabel = (k, step) => step === 'min' || step === 'hour' ? k.slice(11) : new Date(k + (step === 'month' ? '-01' : '') + 'T12:00').toLocaleDateString(LOC, step === 'month' ? { month: 'short', year: '2-digit' } : { day: 'numeric', month: 'short' });
async function statsPage() {
  const chart = el('div', { class: 'bars' }), tables = el('div', { class: 'two' }), sum = el('span', { class: 'row' });
  const pick = (k, o, t) => el('select', { 'aria-label': t, onchange: e => { statQ[k] = e.target.value; draw(); } }, Array.isArray(o) ? o.map(([v, n]) => el('option', { value: v, selected: v === statQ[k] }, n)) : opt(o, statQ[k]));
  let data;
  fill(page, el('div', { class: 'head' }, el('h2', {}, L('Statistiques')), pick('range', { hour: L('Dernière heure'), day: L('Aujourd’hui'), week: L('7 jours'), month: L('30 jours'), year: L('12 mois') }, L('Période')), pick('app', [['', L('Toutes les applications')], ...appChoices()], 'Application'), pick('zone', { '': L('Tous les réseaux'), internet: 'Internet', lan: L('Réseau local') }, L('Réseau')), el('span', { class: 'sp' }), el('button', { class: 'btn', onclick: () => csv() }, L('Exporter en CSV'))),
    el('div', { class: 'head' }, sum), chart, tables);
  const csv = () => {
    const cs = LANG === 'fr' ? ';' : ',', q = s => '"' + String(s).replace(/^([=+\-@])/, "'$1").replaceAll('"', '""') + '"';
    const t = '\ufeff' + [[L('Application'), L('Descente (octets)'), L('Montée (octets)')].map(q).join(cs), ...data.apps.map(a => [q(a.name), a.down, a.up].join(cs))].join('\r\n');
    save_(L('vanne-statistiques.csv'), t, 'text/csv');
  };
  const draw = tryDo(async () => {
    const [from, to] = range(statQ.range);
    data = await api('GET', `/api/stats?from=${from}&to=${to}&app=${encodeURIComponent(statQ.app)}&zone=${statQ.zone}`);
    const m = new Map(data.series.map(r => [r.key, r])), keys = slots(data.step, from, to), D = data.series.reduce((s, r) => s + r.down, 0), U = data.series.reduce((s, r) => s + r.up, 0);
    fill(sum, el('span', { class: 'key', style: '--c:var(--down)' }, DIRS.down + ' ', el('b', { class: 'num' }, fmtBytes(D))), el('span', { class: 'key', style: '--c:var(--up)' }, DIRS.up + ' ', el('b', { class: 'num' }, fmtBytes(U))));
    bars(chart, keys.map(k => ({ k, l: slotLabel(k, data.step), d: m.get(k)?.down || 0, u: m.get(k)?.up || 0 })));
    const tbl = (t, rows, click) => { const mx = Math.max(1, ...rows.map(r => r.down + r.up)); return el('table', {}, el('thead', {}, el('tr', {}, el('th', {}, t), el('th', { class: 'r' }, L('Descente')), el('th', { class: 'r' }, L('Montée')))), el('tbody', {}, rows.length ? rows.map(r => el('tr', {}, el('td', { style: 'overflow-wrap:anywhere' }, click ? el('button', { class: 'link', onclick: () => { statQ.app = r.key; go('stats'); } }, r.name) : r.name, el('div', { class: 'share', style: `width:${(r.down + r.up) / mx * 100}%` })), el('td', { class: 'r' }, fmtBytes(r.down)), el('td', { class: 'r' }, fmtBytes(r.up)))) : el('tr', {}, el('td', { colspan: '3', class: 'mute' }, L('Aucun trafic sur cette période.'))))); };
    fill(tables, tbl('Application', data.apps, true), tbl(statQ.range === 'hour' ? L('Destination (journée entière)') : 'Destination', data.hosts));
  });
  draw();
}
function bars(box, rows) {
  const W = box.clientWidth || 900, H = 240, L = 66, B = 26, T = 12, NS = 'http://www.w3.org/2000/svg', s = (t, a, x) => { const n = document.createElementNS(NS, t); for (const k in a) n.setAttribute(k, a[k]); if (x) n.textContent = x; return n; };
  const raw = Math.max(1e3, ...rows.map(r => r.d + r.u)), p = 10 ** Math.floor(Math.log10(raw)), top = [1, 2, 5, 10].map(x => x * p).find(x => x >= raw), y = v => (H - B - T) * v / top, st = (W - L - 12) / rows.length, bw = Math.min(28, st * .72);
  const svg = s('svg', { viewBox: `0 0 ${W} ${H}`, role: 'img', 'aria-label': L('Données échangées par période') }), tip = el('div', { class: 'tip', hidden: true });
  for (const f of [0, .5, 1]) { const Y = H - B - y(top * f); svg.append(s('line', { x1: L, x2: W - 12, y1: Y, y2: Y, stroke: 'var(--line)' }), s('text', { x: L - 8, y: Y + 4, 'text-anchor': 'end' }, f ? fmtBytes(top * f) : '0')); }
  const every = Math.ceil(rows.length / Math.max(1, Math.floor((W - L) / 64)));
  const cap = (x, yy, h, c) => { const r = Math.min(4, h, bw / 2); return s('path', { d: `M${x},${yy + h}V${yy + r}q0,${-r} ${r},${-r}H${x + bw - r}q${r},0 ${r},${r}V${yy + h}Z`, fill: c }); };
  rows.forEach((r, i) => {
    const x = L + st * i + (st - bw) / 2, hd = y(r.d), hu = y(r.u), b = H - B;
    if (hd > .5) svg.append(hu > .5 ? s('rect', { x, y: b - hd, width: bw, height: hd, fill: 'var(--down)' }) : cap(x, b - hd, hd, 'var(--down)'));
    if (hu > .5) svg.append(cap(x, b - hd - hu - (hd > .5 ? 2 : 0), hu, 'var(--up)'));
    if (i % every === 0) svg.append(s('text', { x: x + bw / 2, y: H - 8, 'text-anchor': 'middle' }, r.l));
    const hit = s('rect', { x: L + st * i, y: 0, width: st, height: H, fill: 'transparent' });
    hit.onpointerenter = () => { tip.textContent = `${r.l}\n${DIRS.down} ${fmtBytes(r.d)}\n${DIRS.up} ${fmtBytes(r.u)}`; tip.hidden = false; tip.style.top = '6px'; tip.style.left = Math.min(x + bw + 8, W - 160) + 'px'; };
    svg.append(hit);
  });
  svg.onpointerleave = () => tip.hidden = true;
  fill(box, svg, tip);
}
function save_(name, text, type) { const a = el('a', { href: URL.createObjectURL(new Blob([text], { type })), download: name }); a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 1e4); }

// ---------- journal ----------
function logPage() {
  let q = '', denied = false, last = 0, t;
  const body = el('tbody'), more = el('button', { class: 'btn', style: 'margin-top:12px', onclick: () => load(true) }, L('Afficher plus ancien'));
  const load = tryDo(async add => {
    const l = await api('GET', `/api/log?q=${encodeURIComponent(q)}&denied=${denied ? 1 : 0}&before=${add ? last : 0}`);
    if (!add) fill(body); if (l.length) last = l.at(-1).id; more.hidden = l.length < 200;
    body.append(...l.map(e => el('tr', { class: e.denied ? 'conn denied' : '' }, el('td', { class: 'num', style: 'white-space:nowrap;padding-left:10px' }, new Date(e.time * 1e3).toLocaleString(LOC, { dateStyle: 'short', timeStyle: 'medium' })), el('td', {}, e.name), el('td', { style: 'overflow-wrap:anywhere', title: e.remote }, e.host), el('td', {}, `${e.remote.split(':').at(-1)} ${e.proto.toUpperCase()}`), el('td', {}, e.denied ? (e.why ? L('Bloquée : {0}', e.why) : L('Bloquée')) : e.in ? L('Entrante') : L('Sortante')), el('td', { class: 'r' }, fmtBytes(e.down)), el('td', { class: 'r' }, fmtBytes(e.up)))));
    if (!body.children.length) fill(body, el('tr', {}, el('td', { colspan: '7', class: 'mute' }, q || denied ? L('Aucune connexion ne correspond.') : L('Les connexions terminées ou bloquées s’inscrivent ici.'))));
  });
  fill(page, el('div', { class: 'head' }, el('h2', {}, L('Journal des connexions')), el('span', { class: 'sp' }), el('label', { class: 'row' }, el('input', { type: 'checkbox', onchange: e => { denied = e.target.checked; load(); } }), L('Bloquées seulement')), el('input', { type: 'search', placeholder: L('Application, domaine, adresse'), 'aria-label': L('Rechercher'), style: 'width:240px', oninput: e => { q = e.target.value; clearTimeout(t); t = setTimeout(load, 250); } }), el('button', { class: 'btn', onclick: () => load() }, L('Actualiser'))),
    el('div', { class: 'scroll' }, el('table', {}, el('thead', {}, el('tr', {}, [L('Ouverte le'), 'Application', 'Destination', 'Port', L('État')].map(x => el('th', {}, x)), el('th', { class: 'r' }, L('Descente')), el('th', { class: 'r' }, L('Montée')))), body)), more);
  load();
}

// ---------- réglages ----------
const setting = tryDo(async o => { try { await api('POST', '/api/settings', o); } finally { await loadConfig(); refresh(); live(); } });
function settingsPage() {
  const s = cfg.settings, dis = !canEdit();
  const row = (t, sub, c) => el('label', { class: 'field' }, el('span', { style: 'color:var(--ink)' }, t, sub && el('small', {}, sub)), c);
  const chk = (k, v = s[k]) => el('input', { type: 'checkbox', checked: v, disabled: dis, onchange: e => setting({ [k]: e.target.checked }) });
  const sel_ = (k, o) => el('select', { disabled: dis, onchange: e => setting({ [k]: e.target.value }) }, opt(o, s[k]));
  const num = (k, min, max) => el('input', { type: 'number', min: String(min), max: String(max), value: String(s[k]), disabled: dis, style: 'width:110px', onchange: e => setting({ [k]: +e.target.value }) });
  const cap = k => { const u = unitInput(s[k], rateUnits(), { disabled: dis, placeholder: 'auto' }); u.onchange = () => setting({ [k]: u.get() }); return u; };
  const sec = (t, ...c) => el('section', { class: 'set' }, el('h3', {}, t), c);
  fill(page, el('div', { class: 'head' }, el('h2', {}, L('Réglages'))),
    sec(L('Général'), meta.local && meta.autostart !== undefined && row(L('Démarrer avec Windows'), L('Copie Vanne dans Program Files et le lance à l’ouverture de session.'), chk('autostart', meta.autostart)), row(L('Suspendre toutes les règles'), '', chk('paused')), row(L('Langue'), '', el('select', { disabled: dis, onchange: async e => { await setting({ language: e.target.value }); location.reload(); } }, opt({ '': L('Comme Windows'), fr: 'Français', en: 'English' }, s.language || ''))), row(L('Unités de débit'), '', sel_('units', { bytes: L('Octets (Ko/s, Mo/s)'), bits: 'Bits (kbit/s, Mbit/s)' }))),
    meta.local && sec(L('Mises à jour'), row(L('Chercher une nouvelle version chaque jour'), L('Interroge GitHub. Rien n’est téléchargé sans vous.'), el('input', { type: 'checkbox', checked: s.updates === 'on', disabled: dis, onchange: tryDo(async e => { const on = e.target.checked; await setting({ updates: on ? 'on' : 'off' }); if (on) await checkUpdate(); }) })),
      el('div', { class: 'row' }, !dis && el('button', { class: 'btn', onclick: tryDo(checkUpdate) }, L('Vérifier maintenant')), meta.latest && [L('Vanne {0} est disponible.', meta.latest), updateLink()])),
    sec(L('Débit de votre ligne'), el('p', { class: 'mute' }, L('Sert aux priorités. Indiquez la valeur d’un test de débit pour de meilleurs résultats ; vide, Vanne retient le plus haut débit observé.')), row(L('Descente'), snap ? L('Maximum observé : {0}', fmtRate(snap.peak[0])) : '', cap('capDown')), row(L('Montée'), snap ? L('Maximum observé : {0}', fmtRate(snap.peak[1])) : '', cap('capUp'))),
    sec(L('Pare-feu'), row(L('Connexions Internet sans règle'), L('Le DNS et le DHCP de Windows passent toujours.'), sel_('defaultAction', ACTIONS)), row(L('Demander aussi pour les connexions entrantes'), '', chk('askIncoming')), row(L('Délai pour répondre'), L('En secondes'), num('askTimeout', 5, 120)), row(L('Sans réponse'), '', sel_('askFallback', { allow: L('Autoriser cette fois'), deny: L('Bloquer cette fois') }))),
    meta.local && remoteSection(sec, row, chk, num),
    sec(L('Données'), row(L('Garder les statistiques'), L('En jours, 0 pour toujours'), num('statsDays', 0, 3650)), row(L('Garder le journal'), L('En jours, 0 pour toujours'), num('logDays', 0, 3650)),
      !dis && el('div', { class: 'row' }, el('button', { class: 'btn', onclick: tryDo(async () => save_(L('vanne-regles.json'), JSON.stringify(await api('GET', '/api/export'), null, 2), 'application/json')) }, L('Exporter les règles')), el('button', { class: 'btn', onclick: () => { const f = el('input', { type: 'file', accept: '.json' }); f.onchange = tryDo(async () => { const t = await f.files[0].text(); let j; try { j = JSON.parse(t); } catch { throw new Error(L('Ce fichier n’est pas un export de Vanne.')); } dialog(L('Remplacer vos règles ?'), [el('p', {}, L('Le fichier contient {0} règles et {1} filtres. Vos règles et filtres actuels seront remplacés.', j.rules?.length || 0, j.filters?.length || 0))], async () => { await api('POST', '/api/import', j); await loadConfig(); toast(L('Règles importées.')); }, L('Remplacer')); }); f.click(); } }, L('Importer des règles')),
        el('button', { class: 'btn danger', onclick: () => dialog(L('Effacer les statistiques et le journal ?'), [el('p', {}, L('Tout l’historique enregistré sera perdu. Vos règles restent en place.'))], async () => { await api('POST', '/api/clear'); toast(L('Historique effacé.')); }, L('Effacer l’historique')) }, L('Effacer l’historique')))),
    el('p', { class: 'mute' }, L('Vanne {0} sur {1}. Logiciel libre sous licence GNU GPL v3, fourni sans garantie. Capture réseau par WinDivert (LGPL v3).', meta.info.version || '', meta.info.host || '')));
}
function remoteSection(sec, row, chk, num) {
  const add = () => {
    const n = el('input', { required: true, autocomplete: 'off' }), p = el('input', { type: 'password', minlength: '8', required: true, autocomplete: 'new-password' }), r = el('select', {}, opt({ viewer: L('Consulter seulement'), admin: L('Tout modifier') }, 'viewer'));
    dialog(L('Nouveau compte'), [field(L('Nom'), n), field(L('Mot de passe'), p), field(L('Droits'), r)], async () => { await api('POST', '/api/user', { name: n.value, password: p.value, role: r.value }); await loadConfig(); }, L('Créer le compte'));
  };
  return sec(L('Accès à distance'), el('p', { class: 'mute' }, L('Ouvre Vanne depuis un autre appareil du réseau, à l’adresse {0}. Le navigateur signalera un certificat inconnu : c’est celui de ce PC. Le Pare-feu Windows peut demander d’autoriser Vanne.', `https://${meta.info.host || L('nom-du-pc')}:${cfg.settings.remotePort}`)),
    row(L('Autoriser l’accès à distance'), cfg.users.length ? '' : L('Créez d’abord un compte.'), chk('remote')), row('Port', '', num('remotePort', 1024, 65535)),
    cfg.users.map(u => el('div', { class: 'row' }, el('b', {}, u.name), el('span', { class: 'mute' }, u.role === 'admin' ? L('tout modifier') : L('consulter seulement')), el('button', { class: 'link', onclick: tryDo(async () => { await api('POST', '/api/user', { name: u.name, delete: true }); await loadConfig(); refresh(); }) }, L('Supprimer')))),
    el('div', {}, el('button', { class: 'btn', onclick: add }, L('Ajouter un compte'))));
}

// ---------- fenêtre « demande de connexion » ----------
function askPage() {
  let id, empty = 0;
  root.style.display = 'block';
  connect(s => {
    const p = s.pending[0];
    if (!p) { if (++empty > 1) { if (window.fermer) window.fermer(); else fill(root, el('div', { class: 'ask' }, el('p', { class: 'mute' }, L('Aucune demande en attente.')))); id = null; } return; }
    empty = 0;
    const left = Math.max(0, Math.round((new Date(p.expire) - Date.now()) / 1e3));
    if (p.id !== id) {
      id = p.id;
      const scopes = { always: L('Toujours pour cette application'), host: L('Toujours vers cette destination'), session: L('Pour cette application, jusqu’à l’arrêt de Vanne'), once: L('Cette fois seulement') };
      const go = allow => answer(p.id, allow, $('input:checked', root).value);
      fill(root, el('div', { class: 'ask' }, el('div', {}, el('div', { class: 'who' }, p.name + L(p.in ? ' reçoit une connexion' : ' veut se connecter')), el('p', { class: 'mute', style: 'overflow-wrap:anywhere' }, p.path)),
        el('div', { class: 'dest' }, el('b', {}, p.host), el('div', { class: 'mute' }, L('{0}, port {1}', p.ip, p.port) + ' ' + p.proto.toUpperCase())),
        el('div', {}, Object.entries(scopes).map(([k, t]) => el('label', {}, el('input', { type: 'radio', name: 's', value: k, checked: k === 'always' }), t))),
        el('div', { class: 'acts' }, el('button', { class: 'btn main', onclick: () => go(true) }, L('Autoriser')), el('button', { class: 'btn danger', onclick: () => go(false) }, L('Bloquer'))), el('p', { class: 'mute', id: 'left' })));
    }
    setText($('#left'), (s.pending.length > 1 ? L('{0} autre(s) en attente. ', s.pending.length - 1) : '') + L(cfg.settings.askFallback === 'allow' ? 'Sans réponse dans {0} s : autorisée cette fois.' : 'Sans réponse dans {0} s : bloquée cette fois.', left));
  });
}
start();
