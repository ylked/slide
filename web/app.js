import { t, setLang, lang, clock, weekday, dayName, toLocal, fromLocal } from './i18n.js';

const $ = id => document.getElementById(id);
const el = (tag, cls, ...kids) => {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  e.append(...kids.filter(k => k != null && k !== ''));
  return e;
};
const store = {
  get(k) { try { return JSON.parse(localStorage.getItem(k)); } catch { return null; } },
  set(k, v) { try { localStorage.setItem(k, JSON.stringify(v)); } catch { /* storage full or blocked */ } },
};

// --- time and network -------------------------------------------------------

let skew = 0; // server clock minus phone clock
const now = () => Math.floor(Date.now() / 1000 + skew);
const net = { feed: null, ok: 0, offline: false };

class HttpError extends Error { constructor(status) { super('HTTP ' + status); this.status = status; } }

async function api(path, { method = 'GET', body, signal } = {}) {
  let res;
  try {
    res = await fetch('/api' + path, {
      method, body: body && JSON.stringify(body), headers: body && { 'Content-Type': 'application/json' },
      signal: AbortSignal.any ? AbortSignal.any([AbortSignal.timeout(15000), ...(signal ? [signal] : [])]) : signal,
    });
  } catch (e) {
    if (e.name !== 'AbortError') { net.offline = true; banner(); }
    throw e;
  }
  net.offline = false;
  if (res.status === 401) { showLogin(); throw new HttpError(401); }
  if (res.status === 503) { net.feed = { import: 'importing' }; banner(); }
  if (!res.ok) throw new HttpError(res.status);
  if (res.status === 204) return null;
  const data = await res.json();
  if (data.now) skew = data.now - Date.now() / 1000;
  if (data.feed) { net.feed = data.feed; net.ok = now(); }
  banner();
  return data;
}

function banner() {
  const f = net.feed;
  let msg = '';
  if (net.offline) msg = net.ok ? t('offline', { t: clock(net.ok) }) : t('failed');
  else if (f && !f.timetable) msg = t('preparing');
  else if (f && !f.realtime) msg = t('noRealtime');
  else if (f?.rtTime && now() - f.rtTime > 240) msg = t('stale', { t: clock(f.rtTime) });
  for (const b of document.querySelectorAll('[data-banner]')) {
    if (b.textContent !== msg) b.textContent = msg;
    b.hidden = !msg;
  }
}

// --- shared pieces ----------------------------------------------------------

const badge = (line, mode) => {
  const b = el('span', 'badge ' + mode, line || t('m_' + mode));
  if (line.length > 4) b.classList.add('long');
  return b;
};
const minutes = s => (s >= 0 ? '+' : '−') + Math.abs(s);
/** Delay in whole minutes, or null without live data. */
const late = d => d == null ? null : Math.trunc(d / 60);

function delayTag(d) {
  if (d.status === 'canceled' || d.status === 'skipped') return el('strong', 'bad', t(d.status));
  const m = late(d.delay);
  // Realtime only covers the next hours, so its absence means little further out.
  if (m == null) return Math.abs(d.sched - now()) < 3600 ? el('span', 'quiet', t('noLive')) : '';
  if (m === 0) return el('span', 'good', t('onTime'));
  return el('strong', m > 0 ? 'bad' : 'good', minutes(m) + '′');
}

/** mode: "live" counts down, "clock" shows times, "past" shows when it left */
function departureRow(d, mode) {
  const off = d.status === 'canceled' || d.status === 'skipped';
  const a = el('a', 'dep' + (off ? ' off' : '') + (mode === 'past' ? ' past' : ''));
  a.href = `#/t/${d.trip}?s=${d.stop}`;
  const sub = el('span', 'sub');
  if (d.headway) sub.append(t('every', { n: Math.round(d.headway / 60) }));
  else sub.append(el('time', 'planned', clock(d.sched)), ' ', delayTag(d));
  if (d.platform) sub.append(el('span', d.platformChanged ? 'plat changed' : 'plat', t(d.mode === 'train' ? 'platform' : 'stopPoint', { p: d.platform })));
  if (d.status === 'added') sub.append(el('span', 'plat', t('added')));
  if (d.alert) sub.append(el('strong', 'note', t('message')));

  const wait = Math.floor((d.est - now()) / 60);
  let big;
  if (off) big = el('span', 'big struck', clock(d.sched));
  else if (mode === 'live' && wait < 1) big = el('span', 'big soon', t('now'));
  else if (mode === 'live' && wait < 60) big = el('span', 'big', String(wait), el('small', '', '′'));
  else big = el('span', 'big clock', clock(d.est));
  if (d.delay != null && !off) big.classList.add('live');
  a.append(badge(d.line, d.mode), el('span', 'to', el('span', 'dest', d.to), sub), big);
  return a;
}

/** Redraws a list but keeps unchanged nodes, so a tap is never lost to a refresh. */
function patch(list, items) {
  const old = list._nodes ?? new Map();
  const nodes = new Map();
  const wanted = items.map(([key, make]) => {
    const fresh = make();
    const prev = old.get(key);
    const node = prev && prev.outerHTML === fresh.outerHTML ? prev : fresh;
    nodes.set(key, node);
    return node;
  });
  list._nodes = nodes;
  wanted.forEach((n, i) => { if (list.children[i] !== n) list.insertBefore(n, list.children[i] ?? null); });
  while (list.children.length > wanted.length) list.lastChild.remove();
}

function status(node, text) { node.textContent = text ?? ''; node.hidden = !text; }

function stationRow(s) {
  const a = el('a', 'stop', el('span', 'dest', s.name),
    s.dist != null ? el('span', 'dist', s.dist < 1000 ? `${Math.round(s.dist / 10) * 10} m` : `${(s.dist / 1000).toFixed(1)} km`) : null,
    el('span', 'modes', ...s.modes.map(m => el('span', 'dot ' + m, t('m_' + m)))));
  a.href = '#/s/' + encodeURIComponent(s.id);
  return el('li', '', a);
}

function alertBox(x) {
  const pick = m => m[lang] ?? m.en ?? m.de ?? Object.values(m)[0] ?? '';
  const box = el('article', '', el('h3', '', pick(x.header)), el('p', '', pick(x.text)));
  if (x.to) box.append(el('p', 'quiet', t('more', { t: `${weekday(x.to)}, ${clock(x.to)}` })));
  return box;
}

// --- home -------------------------------------------------------------------

const home = {
  favs: store.get('favs') ?? [], editing: false, timer: 0, query: null,

  enter() { this.draw(); this.refresh(); if (store.get('located')) this.locate(); },
  async refresh() {
    try {
      const r = await api('/favorites?departures=1');
      this.favs = r.favorites;
      store.set('favs', this.favs);
    } catch (e) { if (e.status) console.warn(e); }
    this.loaded = true;
    this.draw();
  },
  draw() {
    $('no-favs').hidden = this.favs.length > 0 || !this.loaded;
    $('edit').hidden = !this.favs.length;
    $('edit').textContent = t(this.editing ? 'done' : 'edit');
    patch($('favs'), this.favs.map((f, i) => [f.id, () => this.card(f, i)]));
  },
  card(f, i) {
    const link = el('a', 'fav-name', el('span', 'dest', f.name),
      f.line ? el('span', 'fav-line', f.line, f.to ? ' → ' + f.to : '') : null);
    link.href = '#/s/' + encodeURIComponent(f.station) + (f.line ? '?' + new URLSearchParams({ line: f.line, ...(f.to && { to: f.to }) }) : '');
    const li = el('li', 'fav', link);
    if (this.editing) {
      const b = (act, sign, dis) => {
        const x = el('button', 'icon', sign);
        x.dataset.act = act; x.dataset.id = f.id; x.disabled = dis;
        x.setAttribute('aria-label', `${t(act)}: ${f.name}`);
        return x;
      };
      li.append(el('div', 'tools', b('up', '↑', i === 0), b('down', '↓', i === this.favs.length - 1), b('remove', '×', false)));
    } else {
      const next = f.departures.filter(d => d.est >= now() - 60);
      li.append(...(next.length ? next.map(d => departureRow(d, 'live')) : [el('p', 'hint', this.loaded ? t('noDepartures') : t('loading'))]));
    }
    return li;
  },
  async tool(act, id) {
    const i = this.favs.findIndex(f => f.id === id);
    if (i < 0) return;
    const [f] = this.favs.splice(i, 1);
    if (act !== 'remove') this.favs.splice(i + (act === 'up' ? -1 : 1), 0, f);
    if (!this.favs.length) this.editing = false;
    store.set('favs', this.favs);
    this.draw();
    if (act === 'remove') await api('/favorites/' + id, { method: 'DELETE' });
    else await api('/favorites/order', { method: 'PUT', body: this.favs.map(x => x.id) });
  },
  locate() {
    $('ask-location').hidden = true;
    if (!$('near').children.length) status($('near-status'), t('locating'));
    navigator.geolocation.getCurrentPosition(async p => {
      store.set('located', true);
      this.pos = p.coords;
      try {
        const list = await api(`/nearby?lat=${p.coords.latitude.toFixed(5)}&lon=${p.coords.longitude.toFixed(5)}`);
        $('near').replaceChildren(...list.map(stationRow));
        status($('near-status'), list.length ? '' : t('noNearby'));
      } catch { status($('near-status'), t('failed')); }
      $('locate').hidden = false;
    }, e => {
      status($('near-status'), t(e.code === 1 ? 'locationDenied' : 'locationFailed'));
      if (e.code === 1) store.set('located', false);
      $('locate').hidden = false;
    }, { enableHighAccuracy: true, timeout: 12000, maximumAge: 30000 });
  },
  async search(q) {
    this.query?.abort();
    q = q.trim();
    $('start').hidden = !!q;
    $('results').hidden = !q;
    if (!q) { $('results').replaceChildren(); status($('search-status')); return; }
    this.query = new AbortController();
    try {
      const near = this.pos ? `&lat=${this.pos.latitude.toFixed(3)}&lon=${this.pos.longitude.toFixed(3)}` : '';
      const list = await api('/stations?q=' + encodeURIComponent(q) + near, { signal: this.query.signal });
      $('results').replaceChildren(...list.map(stationRow));
      status($('search-status'), list.length ? '' : t('noResults', { q }));
    } catch (e) { if (e.name !== 'AbortError') status($('search-status'), t('failed')); }
  },
  tick() { this.draw(); },
};

// --- station ----------------------------------------------------------------

const HOUR = 96; // pixels per hour on the rail
const SPAN = 48; // hours in each direction
const PAGE = 25;

const station = {
  enter(id, params) {
    const same = this.id === id && this.line === (params.get('line') ?? '') && this.to === (params.get('to') ?? '');
    if (!same || !this.at) {
      const sameStop = this.id === id;
      Object.assign(this, { id, line: params.get('line') ?? '', to: params.get('to') ?? '', later: PAGE, earlier: 0, past: [], next: [], loaded: false });
      if (!sameStop) {
        Object.assign(this, { at: null, info: null });
        $('s-name').textContent = home.favs.find(f => f.station === id)?.name ?? '';
        $('lines').replaceChildren();
        $('heads').hidden = true;
        this.loadInfo();
      }
    }
    this.buildRail();
    this.draw();
    this.refresh();
  },
  async loadInfo() {
    const id = this.id;
    try {
      const info = await api('/stations/' + encodeURIComponent(id));
      if (id !== this.id) return;
      this.info = info;
      $('s-name').textContent = info.name;
      this.chips();
    } catch (e) { if (e.status === 404 && id === this.id) status($('deps-status'), t('gone')); }
  },
  async refresh() {
    this.req?.abort();
    const { signal } = this.req = new AbortController();
    const q = new URLSearchParams();
    if (this.line) q.set('line', this.line);
    if (this.to) q.set('to', this.to);
    const base = `/stations/${encodeURIComponent(this.id)}/departures?${q}`;
    const at = this.at ? '&at=' + this.at : '';
    try {
      const [next, past] = await Promise.all([
        api(`${base}&limit=${this.later}${at}`, { signal }),
        this.earlier ? api(`${base}&dir=earlier&limit=${this.earlier}${at}`, { signal }) : null,
      ]);
      if (signal.aborted) return;
      Object.assign(this, { next: next.departures, past: past?.departures ?? [], alerts: next.alerts, loaded: true, failed: false });
    } catch (e) {
      if (signal.aborted) return;
      this.failed = true;
    }
    this.draw();
  },
  draw() {
    const seen = new Set();
    const rows = [];
    let day = dayName(this.at ?? now(), now());
    const add = (d, mode) => {
      if (seen.has(d.id)) return;
      seen.add(d.id);
      const name = dayName(d.est, now());
      if (name !== day) { day = name; rows.push(['day' + name + rows.length, () => el('li', 'day', name)]); }
      rows.push([d.id, () => el('li', '', departureRow(d, mode))]);
    };
    if (this.past.length) day = '';
    for (const d of this.past) if (!this.next.some(n => n.id === d.id)) add(d, 'past');
    if (this.past.length) rows.push(['cut', () => el('li', 'cut', this.at ? clock(this.at) : t('now'))]);
    // Between two refreshes, vehicles that just left drop off the live list.
    for (const d of this.next) if (this.at || d.est >= now() - 75 || d.status === 'canceled') add(d, this.at ? 'clock' : 'live');
    patch($('deps'), rows);
    status($('deps-status'), this.failed && !this.loaded ? t('failed') : !this.loaded ? t('loading') : this.next.length ? '' : t('noDepartures'));
    $('later').hidden = !this.loaded || this.next.length < this.later || this.later >= 100;
    $('earlier').hidden = !this.loaded || this.earlier >= 100;
    this.drawAlerts();
    this.drawStar();
    this.drawTime();
  },
  drawAlerts() {
    const list = this.alerts ?? [];
    const box = $('alerts');
    box.hidden = !list.length || !this.loaded;
    const key = lang + list.map(x => x.id).join();
    if (box.dataset.key === key) return;
    box.dataset.key = key;
    box.open = false;
    box.firstElementChild.textContent = list.length === 1 ? t('alerts1') : t('alertsN', { n: list.length });
    box.lastElementChild.replaceChildren(...list.map(alertBox));
  },
  chips() {
    const chip = (label, on, value, group) => {
      const b = el('button', 'chip', ...[label].flat());
      b.setAttribute('aria-pressed', on);
      b.dataset[group] = value;
      return b;
    };
    const lines = this.info?.lines ?? [];
    $('lines').hidden = lines.length < 2 && !this.line;
    $('lines').replaceChildren(chip(t('all'), !this.line, '', 'line'),
      ...lines.map(l => chip(badge(l.line, l.mode), l.line === this.line, l.line, 'line')));
    const heads = [...new Set(lines.filter(l => l.line === this.line).flatMap(l => l.heads))];
    $('heads').hidden = !this.line || heads.length < 2;
    $('heads').replaceChildren(chip(t('everyDirection'), !this.to, '', 'to'), ...heads.map(h => chip(h, h === this.to, h, 'to')));
    for (const g of [$('lines'), $('heads')]) {
      const on = g.querySelector('[aria-pressed=true]');
      if (on) g.scrollLeft = on.offsetLeft - g.clientWidth / 2 + on.offsetWidth / 2;
    }
    this.drawStar();
  },
  choose(line, to) {
    const q = new URLSearchParams();
    if (line) q.set('line', line);
    if (to) q.set('to', to);
    history.replaceState(null, '', `#/s/${encodeURIComponent(this.id)}${q.size ? '?' + q : ''}`);
    Object.assign(this, { line, to, later: PAGE, earlier: 0, past: [], next: [], loaded: false });
    this.chips();
    this.draw();
    this.refresh();
  },
  favorite() { return home.favs.find(f => f.station === this.id && f.line === this.line && f.to === this.to); },
  drawStar() {
    const on = !!this.favorite();
    const x = [$('s-name').textContent, this.line, this.to].filter(Boolean).join(' ');
    $('star').setAttribute('aria-pressed', on);
    $('star').setAttribute('aria-label', t(on ? 'unsave' : 'save', { x }));
  },
  async toggleStar() {
    const f = this.favorite();
    const { id: stop, line, to } = this;
    $('star').disabled = true;
    try {
      if (f) {
        await api('/favorites/' + f.id, { method: 'DELETE' });
        home.favs = home.favs.filter(x => x !== f);
      } else {
        const { id } = await api('/favorites', { method: 'POST', body: { station: stop, line, to } });
        home.favs.push({ id, station: stop, name: $('s-name').textContent, line, to, departures: this.next.slice(0, 3) });
      }
      store.set('favs', home.favs);
    } catch (e) { console.warn(e); }
    $('star').disabled = false;
    this.drawStar();
  },

  // The rail shows two days each way. Its centre is the chosen time.
  buildRail() {
    const start = Math.floor(now() / 3600) * 3600 - SPAN * 3600;
    if (this.railStart !== start || this.railLang !== lang) {
      this.railStart = start;
      this.railLang = lang;
      $('ticks').replaceChildren(...Array.from({ length: 2 * SPAN + 1 }, (_, i) => {
        const s = start + i * 3600;
        const h = clock(s);
        return el('span', h === '00:00' ? 'midnight' : '', h === '00:00' ? weekday(s).replace(/ \S+$/, '') : h);
      }));
    }
    this.moveRail();
  },
  moveRail() {
    if (this.dragging) return;
    const x = ((this.at ?? now()) - this.railStart) / 3600 * HOUR;
    if (Math.abs($('rail').scrollLeft - x) > 1) $('rail').scrollLeft = x;
  },
  railTime() {
    const s = this.railStart + $('rail').scrollLeft / HOUR * 3600;
    return Math.abs(s - now()) < 240 ? null : Math.round(s / 300) * 300;
  },
  drawTime(at = this.at) {
    const s = at ?? now();
    $('when-text').textContent = at ? `${dayName(s, now())} ${clock(s)}` : `${t('now')} ${clock(s)}`;
    $('to-now').hidden = !at;
    if (document.activeElement !== $('when')) $('when').value = toLocal(s);
    const r = $('rail');
    r.setAttribute('aria-valuemin', 0);
    r.setAttribute('aria-valuemax', 2 * SPAN);
    r.setAttribute('aria-valuenow', Math.round((s - this.railStart) / 3600));
    r.setAttribute('aria-valuetext', $('when-text').textContent);
  },
  setTime(at) {
    this.dragging = false;
    this.moveAfter = true;
    if (at !== this.at) {
      Object.assign(this, { at, later: PAGE, earlier: 0, past: [], next: [], loaded: false });
      this.draw();
      this.refresh();
    }
    this.drawTime();
    this.moveRail();
  },
  tick() { if (!this.at && !this.dragging) this.buildRail(); if (!this.dragging) this.draw(); },
};

// --- trip -------------------------------------------------------------------

const trip = {
  enter(ref, params) {
    const s = params.get('s');
    if (ref !== this.ref) {
      Object.assign(this, { ref, data: null, scrolled: false });
      $('t-title').replaceChildren();
      $('t-sub').textContent = '';
      $('t-stops').replaceChildren();
      $('t-stops')._nodes = null;
      $('t-alerts').replaceChildren();
      status($('t-status'), t('loading'));
    }
    this.from = s == null ? -1 : +s;
    this.refresh();
  },
  async refresh() {
    const { ref } = this;
    try {
      const d = await api('/trips/' + ref);
      if (ref !== this.ref) return;
      this.data = d;
      status($('t-status'), d.canceled ? t('canceled') : '');
      this.draw();
    } catch (e) {
      if (!this.data) status($('t-status'), t(e.status === 404 ? 'tripGone' : 'failed'));
    }
  },
  draw() {
    const d = this.data;
    if (!d) return;
    $('t-title').replaceChildren(badge(d.line, d.mode), ' ', d.to);
    $('t-sub').textContent = [d.operator, d.mode === 'train' && d.number, d.added && t('added')].filter(Boolean).join(' · ');
    const last = d.stops.length - 1;
    const time = (s, delay) => {
      const m = late(delay);
      const box = el('span', 'times', el('time', m ? 'planned moved' : 'planned', clock(s)));
      if (m) box.append(el('strong', m > 0 ? 'bad' : 'good', clock(s + delay)));
      return box;
    };
    // Position follows predictions: Switzerland does not publish vehicle positions.
    const leaves = d.stops.map((s, i) => i === last ? s.arr + (s.arrDelay ?? 0) : s.dep + (s.depDelay ?? s.arrDelay ?? 0));
    let next = leaves.findIndex(x => x > now());
    if (next < 0) next = d.stops.length;
    patch($('t-stops'), d.stops.map((s, i) => [i, () => {
      const useArr = i === last;
      const a = el('a', '', time(useArr ? s.arr : s.dep, useArr ? s.arrDelay : s.depDelay ?? s.arrDelay), el('span', 'node'),
        el('span', 'to', el('span', 'dest', s.name), s.skipped || s.platform ? el('span', 'sub',
          s.skipped ? el('strong', 'bad', t('skipped')) : el('span', s.platformChanged ? 'plat changed' : 'plat', t(d.mode === 'train' ? 'platform' : 'stopPoint', { p: s.platform }))) : null));
      a.href = '#/s/' + encodeURIComponent(s.station);
      return el('li', [i < next && !d.canceled && 'done', i === next && i > 0 && !d.canceled && 'next', i === this.from && 'mine', (s.skipped || d.canceled) && 'off'].filter(Boolean).join(' '), a);
    }]));
    $('t-alerts').replaceChildren(...d.alerts.map(alertBox));
    if (!this.scrolled) {
      this.scrolled = true;
      $('t-stops').children[Math.max(0, Math.min(this.from, next) - 1)]?.scrollIntoView({ block: 'center' });
    }
  },
  tick() { this.draw(); },
};

// --- navigation -------------------------------------------------------------

const views = { home, station, trip };
let current = null;
let depth = 0;
const scrolls = new Map();

function route() {
  const [path, query = ''] = location.hash.slice(1).split('?');
  const [, kind, id] = path.split('/');
  const name = kind === 's' && id ? 'station' : kind === 't' && id ? 'trip' : 'home';
  if (current) scrolls.set(current.hash, scrollY);
  $('login').hidden = true;
  for (const v of Object.keys(views)) $(v).hidden = v !== name;
  const known = current && scrolls.has(location.hash) && navigatingBack;
  navigatingBack = false;
  current = { name, hash: location.hash };
  scrollTo(0, known ? scrolls.get(location.hash) : 0);
  views[name].enter(id && decodeURIComponent(id), new URLSearchParams(query));
}
let navigatingBack = false;
addEventListener('popstate', () => { navigatingBack = true; });
document.addEventListener('click', e => {
  const a = e.target.closest('a[href^="#"]');
  if (a) { depth++; setTimeout(() => { navigatingBack = false; }); }
  if (e.target.closest('[data-back]')) {
    if (depth > 0) { depth--; history.back(); } else location.hash = '#/';
  }
}, true);
addEventListener('hashchange', route);

function showLogin() {
  current = null;
  for (const v of Object.keys(views)) $(v).hidden = true;
  $('login').hidden = false;
  const code = new URLSearchParams(location.search).get('login');
  status($('login-error'), code ? t('login_' + (['expired', 'denied', 'unavailable'].includes(code) ? code : 'failed')) : '');
}

// --- events -----------------------------------------------------------------

$('search-form').addEventListener('submit', e => { e.preventDefault(); $('q').blur(); });
let typing;
$('q').addEventListener('input', () => { clearTimeout(typing); typing = setTimeout(() => home.search($('q').value), 120); });
$('edit').addEventListener('click', () => { home.editing = !home.editing; home.draw(); });
$('favs').addEventListener('click', e => {
  const b = e.target.closest('[data-act]');
  if (b) home.tool(b.dataset.act, +b.dataset.id).catch(() => home.refresh());
});
$('ask-location').addEventListener('click', () => home.locate());
$('locate').addEventListener('click', () => home.locate());

$('star').addEventListener('click', () => station.toggleStar());
$('lines').addEventListener('click', e => { const b = e.target.closest('.chip'); if (b) station.choose(b.dataset.line === station.line ? '' : b.dataset.line, ''); });
$('heads').addEventListener('click', e => { const b = e.target.closest('.chip'); if (b) station.choose(station.line, b.dataset.to); });
$('later').addEventListener('click', () => { station.later = Math.min(100, station.later + PAGE); station.refresh(); });
$('earlier').addEventListener('click', async () => {
  const before = $('deps').offsetHeight;
  station.earlier = Math.min(100, station.earlier + 10);
  await station.refresh();
  scrollBy(0, $('deps').offsetHeight - before); // keep the current row under the thumb
});
$('to-now').addEventListener('click', () => station.setTime(null));
$('when').addEventListener('change', e => { if (e.target.value) station.setTime(fromLocal(e.target.value)); });

const rail = $('rail');
let settle;
for (const type of ['pointerdown', 'touchstart', 'wheel']) rail.addEventListener(type, () => { station.dragging = true; }, { passive: true });
const settled = () => { if (station.dragging) station.setTime(station.railTime()); };
rail.addEventListener('scroll', () => {
  if (!station.dragging) return;
  station.drawTime(station.railTime());
  clearTimeout(settle);
  settle = setTimeout(settled, 220);
}, { passive: true });
for (const type of ['pointerup', 'touchend']) rail.addEventListener(type, () => { clearTimeout(settle); settle = setTimeout(settled, 220); });
rail.addEventListener('keydown', e => {
  const step = { ArrowLeft: -900, ArrowDown: -900, ArrowRight: 900, ArrowUp: 900, PageUp: 3600, PageDown: -3600 }[e.key];
  if (step) { e.preventDefault(); station.setTime(Math.round(((station.at ?? now()) + step) / 300) * 300); }
  if (e.key === 'Home') { e.preventDefault(); station.setTime(null); }
});

$('open-settings').addEventListener('click', () => $('settings').showModal());
if (!('closedBy' in HTMLDialogElement.prototype)) {
  $('settings').addEventListener('click', e => {
    const r = $('settings').getBoundingClientRect();
    if (e.target === $('settings') && (e.clientY < r.top || e.clientY > r.bottom || e.clientX < r.left || e.clientX > r.right)) $('settings').close();
  });
}
$('lang').addEventListener('change', e => { store.set('lang', e.target.value); applyLang(); views[current.name].enter(...currentArgs()); });
const currentArgs = () => {
  const [path, query = ''] = location.hash.slice(1).split('?');
  const id = path.split('/')[2];
  return [id && decodeURIComponent(id), new URLSearchParams(query)];
};
$('logout').addEventListener('click', async () => {
  const res = await fetch('/auth/logout', { method: 'POST' }).catch(() => null);
  if (!res?.ok) return;
  localStorage.removeItem('favs');
  location.replace('/');
});

let account = null;
function applyLang() {
  setLang(store.get('lang'));
  $('lang').value = store.get('lang') ?? '';
  $('q').placeholder = t('search');
  $('q').setAttribute('aria-label', t('search'));
  if (account) {
    $('account').textContent = t('signedAs', { n: account.name });
    const v = account.feed?.timetable;
    $('version').textContent = v ? t('version', { v: `${v.slice(6)}.${v.slice(4, 6)}.${v.slice(0, 4)}` }) : '';
  }
  if (station.info) station.chips();
  banner();
}

// Refresh every 15 s and count down in between, only while visible.
let beat = 0;
setInterval(() => {
  if (document.hidden || !current) return;
  const v = views[current.name];
  if (++beat % 3 === 0) v.refresh(); else v.tick();
  banner();
}, 5000);
document.addEventListener('visibilitychange', () => {
  if (document.hidden || !current) return;
  beat = 0;
  const v = views[current.name];
  v.tick();
  v.refresh();
  if (v === home && store.get('located')) home.locate();
});
addEventListener('online', () => { if (current) views[current.name].refresh(); });

applyLang();
$('install').hidden = matchMedia('(display-mode: standalone)').matches || navigator.standalone === true;
if (new URLSearchParams(location.search).has('login')) {
  showLogin();
  history.replaceState(null, '', '/');
} else {
  if (location.hash.length > 2) depth = 0;
  route();
  api('/me').then(me => { account = me; applyLang(); }).catch(() => {});
}
navigator.serviceWorker?.register('/sw.js');
