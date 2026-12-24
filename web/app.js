import { t, setLang, lang, clock, weekday, longDay, dayName, dayNames, toLocal, fromLocal } from './i18n.js';
import { makeDemo } from './demo.js';

const $ = id => document.getElementById(id);
const el = (tag, cls, ...kids) => {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  e.append(...kids.filter(k => k != null && k !== ''));
  return e;
};
const isDemo = location.pathname === '/demo';
const own = k => (isDemo && k !== 'lang' ? 'demo.' : '') + k; // apart from what a signed-in user keeps here
const store = {
  get(k) { try { return JSON.parse(localStorage.getItem(own(k))); } catch { return null; } },
  set(k, v) { try { localStorage.setItem(own(k), JSON.stringify(v)); } catch { /* storage full or blocked */ } },
};

const demo = isDemo ? makeDemo(store) : null;

// --- time and network -------------------------------------------------------

let skew = 0; // server clock minus phone clock
const now = () => Math.floor(Date.now() / 1000 + skew);
const net = { feed: null, ok: 0, offline: false };

class HttpError extends Error { constructor(status) { super('HTTP ' + status); this.status = status; } }

async function api(path, { method = 'GET', body, signal } = {}) {
  let res;
  if (demo) {
    try {
      const data = await demo.answer(path, { method, body });
      if (data?.feed) { net.feed = data.feed; net.ok = now(); }
      net.offline = false;
      return data;
    } catch (e) {
      if (!e.status) net.offline = true;
      if (e.status === 503) net.feed = { import: 'importing' };
      throw e;
    } finally { banner(); }
  }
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

const icon = path => {
  const x = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  x.setAttribute('viewBox', '0 0 24 24');
  x.setAttribute('aria-hidden', 'true');
  x.innerHTML = path;
  return x;
};
// Dot and arcs share the centre 5,19, with equal gaps at the stroke width of 3.4 used for it.
const WAVES = '<circle cx="5" cy="19" r="3.1" fill="currentColor" stroke="none"/><path d="M5 11a8 8 0 0 1 8 8M5 4.5A14.5 14.5 0 0 1 19.5 19"/>';

/** The line as it appears on signs: official logo, or number in the line's colour. */
const badge = (line, mode, look) => {
  if (look?.logo) {
    const img = el('img', 'logo');
    img.src = `/logos/${look.logo}.svg`;
    img.alt = line;
    img.width = 59; img.height = 20;
    return img;
  }
  const b = el('span', `badge ${mode}${look?.shape ? ' is-' + look.shape : ''}`, line || t('m_' + mode));
  if (look?.bg) { b.style.setProperty('--c', look.bg); b.style.setProperty('--on', look.fg); }
  if (line.length > 3) b.classList.add('long');
  return b;
};
const picto = m => {
  const img = el('img', 'picto');
  img.src = `/modes/${m}.svg`;
  img.alt = t('m_' + m);
  img.width = img.height = 24;
  return img;
};
/** Drops the town when both stops are in the same one: "Bel-Air", not "Lausanne, Bel-Air". */
const nearName = (name, here = '') => {
  const town = here.split(', ')[0];
  return here.includes(', ') && name.startsWith(town + ', ') ? name.slice(town.length + 2) : name;
};
const vehicleText = (v, here) => !v ? '' : v.waiting ? t('waiting', { s: nearName(v.at, here) }) : `${t('atStop', { s: nearName(v.at, here) })}, ${v.away === 1 ? t('away1') : t('awayN', { n: v.away })}`;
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

/** The platform, which opens the map there if the station is known. */
function platform(p, mode, station, name) {
  const cls = p.platformChanged ? 'plat changed' : 'plat', text = t(mode === 'train' ? 'platform' : 'stopPoint', { p: p.platform });
  if (!station || demo) return el('span', cls, text);
  const b = el('button', cls + ' spot', icon(PATHS.pin), text);
  b.type = 'button';
  b.setAttribute('aria-label', `${text}, ${t('map')}`);
  b.dataset.spot = JSON.stringify({ station, name, platform: p.platform, text });
  return b;
}

/** mode: "live" counts down, "clock" shows times, "past" shows when it left */
function departureRow(d, mode, here, station) {
  const off = d.status === 'canceled' || d.status === 'skipped';
  const a = el('a', 'dep' + (off ? ' off' : '') + (mode === 'past' ? ' past' : ''));
  a.href = `#/t/${d.trip}?s=${d.stop}`;
  const sub = el('span', 'sub');
  if (d.headway) sub.append(t('every', { n: Math.round(d.headway / 60) }));
  else sub.append(el('time', 'planned', clock(d.sched)), ' ', delayTag(d));
  if (d.platform) sub.append(platform(d, d.mode, station, here || d.to));
  if (d.status === 'added') sub.append(el('span', 'plat', t('added')));
  if (d.load && mode !== 'past' && !off) sub.append(load(d.load));
  if (d.alert) sub.append(el('strong', 'note', t('message')));

  a.append(badge(d.line, d.mode, d.look), el('span', 'to', el('span', 'dest', d.to), sub), countdown(d, mode));
  if (mode === 'live' && d.vehicle) a.append(el('span', 'vehicle', vehicleText(d.vehicle, here)));
  return a;
}

function countdown(d, mode) {
  const off = d.status === 'canceled' || d.status === 'skipped';
  const wait = Math.floor((d.est - now()) / 60);
  let big;
  if (off) big = el('span', 'big struck', clock(d.sched));
  else if (mode === 'live' && wait < 1) big = el('span', 'big soon', '<1', el('small', '', t('min')));
  else if (mode === 'live' && wait < 60) big = el('span', 'big', String(wait), el('small', '', t('min')));
  else big = el('span', 'big clock', clock(d.est));
  if (d.delay != null && !off) {
    big.classList.add('live');
    if (mode === 'live') big.append(icon(WAVES));
  }
  return big;
}

const calm = matchMedia('(prefers-reduced-motion: reduce)');

/** Redraws a list but keeps unchanged nodes, so a tap is never lost to a refresh.
 *  Rows glide to their new place and changed countdowns roll over. */
function patch(list, items) {
  const old = list._nodes ?? new Map();
  const animate = old.size > 0 && !calm.matches && !document.hidden;
  const tops = new Map();
  if (animate) for (const [k, n] of old) tops.set(k, n.offsetTop);
  const nodes = new Map();
  const wanted = items.map(([key, make]) => {
    const fresh = make();
    const prev = old.get(key);
    const node = prev && prev._html === fresh.outerHTML ? prev : fresh;
    node._html ??= fresh.outerHTML;
    if (animate && prev && node === fresh) {
      const a = prev.querySelector('.big'), b = fresh.querySelector('.big');
      if (a && b && a.textContent !== b.textContent) b.classList.add('roll');
    }
    nodes.set(key, node);
    return node;
  });
  list._nodes = nodes;
  wanted.forEach((n, i) => { if (list.children[i] !== n) list.insertBefore(n, list.children[i] ?? null); });
  while (list.children.length > wanted.length) list.lastChild.remove();
  if (!animate) return;
  for (const [k, n] of nodes) {
    const by = tops.has(k) ? tops.get(k) - n.offsetTop : null;
    if (by && Math.abs(by) < 400) n.animate([{ transform: `translateY(${by}px)` }, { transform: 'none' }], { duration: 380, easing: 'cubic-bezier(.2,.8,.2,1)' });
  }
}

const skeleton = n => Array.from({ length: n }, (_, i) => ['skeleton' + i, () => el('li', 'skeleton', el('i'), el('b'), el('i'))]);

/** Confirms what was just done, with a way back where there is one. */
let toastEnd;
function toast(text, action) {
  const box = $('toast');
  const b = action && el('button', '', action[0]);
  if (b) b.onclick = () => { box.hidden = true; action[1](); };
  box.replaceChildren(el('span', '', text), b || '');
  box.hidden = false;
  if (!calm.matches) box.animate([{ opacity: 0, transform: 'translateY(1rem)' }, { opacity: 1, transform: 'none' }], { duration: 260, easing: 'ease-out' });
  clearTimeout(toastEnd);
  toastEnd = setTimeout(() => { box.hidden = true; }, action ? 8000 : 4000);
}

function status(node, text) { node.textContent = text ?? ''; node.hidden = !text; }

function stationRow(s, place) {
  const meters = s.dist == null ? '' : s.dist < 1000 ? `${Math.round(s.dist / 10) * 10} m` : `${(s.dist / 1000).toFixed(1)} km`;
  const far = meters ? el('span', 'dist', el('strong', '', meters), s.dist < 3000 ? t('walk', { n: Math.max(1, Math.round(s.dist * 1.3 / 80)) }) : '') : null;
  const a = el('a', 'stop', el('span', 'pictos', ...s.modes.slice(0, 2).map(picto)), el('span', 'dest', s.name),
    place === true ? null : far,
    s.lines?.length ? el('span', 'serves', ...s.lines.map(l => badge(l.line, l.mode, l.look))) : null);
  a.href = '#/s/' + encodeURIComponent(s.id);
  if (place !== true) return el('li', '', a);
  // Nearby, the distance opens the map with the way there.
  const b = el('button', 'where', icon(PATHS.map), far);
  b.setAttribute('aria-label', [t('whereIs', { s: s.name }), meters].join(' '));
  b.dataset.map = JSON.stringify(maps.stop(s));
  return el('li', 'placed', a, b);
}

function alertBox(x) {
  const pick = m => m[lang] ?? m.en ?? m.de ?? Object.values(m)[0] ?? '';
  const box = el('article', '', el('h3', '', pick(x.header)), el('p', '', pick(x.text)));
  if (x.to) box.append(el('p', 'quiet', t('more', { t: `${weekday(x.to)}, ${clock(x.to)}` })));
  return box;
}

// --- sky ---------------------------------------------------------------------

// Every shade keeps white text readable. Listed by height of the sun, in degrees.
const SKY = [
  [-14, [6, 9, 38], [18, 22, 78], [44, 40, 118]],
  [-5, [24, 24, 84], [82, 42, 122], [160, 60, 108]],
  [3, [36, 52, 138], [118, 66, 146], [184, 78, 66]],
  [13, [10, 58, 150], [20, 88, 184], [36, 112, 190]],
];

/** Height of the sun over central Switzerland, precise enough for a backdrop. */
function sun(s) {
  const days = s / 86400 - 10957.5, rad = Math.PI / 180;
  const g = (357.53 + .98560028 * days) * rad;
  const l = (280.46 + .98564736 * days + 1.915 * Math.sin(g)) * rad;
  const dec = Math.asin(.3978 * Math.sin(l));
  const ra = Math.atan2(.9175 * Math.sin(l), Math.cos(l));
  const hour = ((18.6974 + 24.06570983 * days) * 15 + 8.2) * rad - ra;
  return Math.asin(Math.sin(46.9 * rad) * Math.sin(dec) + Math.cos(46.9 * rad) * Math.cos(dec) * Math.cos(hour)) / rad;
}

function setSky(s) {
  const h = sun(s);
  let i = SKY.findIndex(x => x[0] > h);
  if (i < 0) i = SKY.length - 1;
  const b = SKY[i], a = SKY[Math.max(0, i - 1)];
  const f = a === b ? 0 : Math.min(1, (h - a[0]) / (b[0] - a[0]));
  const root = document.documentElement.style;
  [1, 2, 3].forEach(n => root.setProperty('--sky' + n, `rgb(${a[n].map((x, k) => Math.round(x + (b[n][k] - x) * f)).join(' ')})`));
}

const weekdayIndex = s => ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'].indexOf(new Intl.DateTimeFormat('en', { weekday: 'short', timeZone: 'Europe/Zurich' }).format(s * 1000));
const TABS = ['favs', 'near', 'plan', 'follow'];
const PATHS = {
  pin: '<path d="M12 21c4.500-5 7-8.300 7-11.500a7 7 0 0 0-14 0c0 3.200 2.500 6.500 7 11.500z"/><circle cx="12" cy="9.500" r="2.300"/>',
  map: '<path d="m3.500 6.500 5.500-2 6 2 5.500-2v13l-5.500 2-6-2-5.500 2zM9 4.500v13m6-11v13"/>',
  route: '<circle cx="6" cy="18.500" r="2.300"/><circle cx="18" cy="5.500" r="2.300"/><path d="M8.300 18.500h6.200a3.250 3.250 0 0 0 0-6.500h-5a3.250 3.250 0 0 1 0-6.500h6.200"/>',
  warn: '<path d="M12 4 2.800 19.500h18.400zM12 10v4.500m0 2.300v.200"/>',
  stay: '<path d="M5 12h13m0 0-5-5m5 5-5 5"/>',
};

// --- home -------------------------------------------------------------------

const home = {
  favs: store.get('favs') ?? [], editing: false, tab: store.get('tab') ?? 'favs',

  enter() {
    this.show(this.tab);
    this.draw();
    this.refresh();
    if (store.get('located') || demo) this.locate();
  },
  show(tab) {
    this.tab = tab;
    store.set('tab', tab);
    for (const x of TABS) {
      $('tab-' + x).setAttribute('aria-pressed', x === tab);
      $('pane-' + x).hidden = x !== tab;
    }
    $('home-title').textContent = $('home').querySelector('.mini').textContent = t({ favs: 'favorites', near: demo ? 'demoStops' : 'nearby', plan: 'plan', follow: 'follow' }[tab]);
    follow.draw();
    plan.draw();
  },
  async refresh() {
    follow.refresh();
    if (this.tab === 'plan') plan.refresh();
    try {
      const r = await api('/favorites?departures=1');
      this.favs = r.favorites;
      store.set('favs', this.favs);
    } catch (e) { if (e.status) console.warn(e); }
    this.loaded = true;
    this.draw();
  },
  draw() {
    setSky(now());
    follow.draw();
    plan.draw();
    $('today').textContent = `${longDay(now())}, ${clock(now())}`;
    $('no-favs').hidden = this.favs.length > 0 || !this.loaded;
    $('edit').hidden = !this.favs.length;
    $('edit').textContent = t(this.editing ? 'done' : 'edit');
    patch($('favs'), this.favs.length || this.loaded ? this.favs.map((f, i) => [f.id, () => this.card(f, i)]) : []);
  },
  card(f, i) {
    const next = f.departures.filter(d => d.est >= now() - 60);
    const [first] = next;
    const link = el('a', 'fav-name',
      f.line ? badge(f.line, first?.mode ?? f.mode ?? 'bus', first?.look ?? f.look) : el('span', 'pictos', ...(f.modes ?? []).slice(0, 2).map(picto)),
      el('span', 'to', el('span', 'dest', f.line && f.to ? f.to : f.name), f.line ? el('span', 'fav-line', f.name) : null));
    link.href = '#/s/' + encodeURIComponent(f.station) + (f.line ? '?' + new URLSearchParams({ line: f.line, ...(f.to && { to: f.to }) }) : '');
    const li = el('li', 'card fav', link);
    if (this.editing) {
      const b = (act, sign, dis) => {
        const x = el('button', 'round flat', sign);
        x.dataset.act = act; x.dataset.id = f.id; x.disabled = dis;
        x.setAttribute('aria-label', `${t(act)}: ${f.name}`);
        return x;
      };
      li.append(el('div', 'tools', b('up', '↑', i === 0), b('down', '↓', i === this.favs.length - 1), b('remove', '×', false)));
    } else if (!first) {
      li.append(el('p', 'hint', this.loaded ? t('noDepartures') : t('loading')));
    } else if (f.line && f.to) {
      // One line, one direction: the next times side by side.
      li.append(el('div', 'times3', ...next.map(d => {
        const a = el('a', d.status === 'canceled' || d.status === 'skipped' ? 'off' : '', countdown(d, 'live'),
          el('span', 'sub', el('time', '', clock(d.sched)), ' ', d.delay == null && d.status === 'scheduled' ? '' : delayTag(d)));
        a.href = `#/t/${d.trip}?s=${d.stop}`;
        return a;
      })));
      if (first.vehicle) li.append(el('p', 'vehicle', vehicleText(first.vehicle, f.name)));
    } else li.append(...next.map(d => departureRow(d, 'live', f.name, f.station)));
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
    if (demo) { // the few stops there are, wherever the phone is
      api('/nearby').then(list => $('near').replaceChildren(...list.map(stationRow)), () => status($('near-status'), t('failed')));
      return;
    }
    if (!$('near').children.length) status($('near-status'), t('locating'));
    navigator.geolocation.getCurrentPosition(async p => {
      store.set('located', true);
      this.pos = p.coords;
      this.posAt = Date.now();
      try {
        const list = await api(`/nearby?lat=${p.coords.latitude.toFixed(5)}&lon=${p.coords.longitude.toFixed(5)}`);
        this.stops = list;
        $('near').replaceChildren(...list.map(s => stationRow(s, true)));
        $('near-map').hidden = !list.length;
        status($('near-status'), list.length ? '' : t('noNearby'));
      } catch { status($('near-status'), t('failed')); }
      $('locate').hidden = false;
    }, e => {
      status($('near-status'), t(e.code === 1 ? 'locationDenied' : 'locationFailed'));
      if (e.code === 1) store.set('located', false);
      $('locate').hidden = false;
    }, { enableHighAccuracy: true, timeout: 12000, maximumAge: 30000 });
  },
  tick() { this.draw(); },
};

// --- notifications ----------------------------------------------------------

const push = {
  key: '',
  async current() {
    const reg = await navigator.serviceWorker?.getRegistration();
    return reg?.pushManager?.getSubscription() ?? null;
  },
  async save(sub) {
    const j = sub.toJSON();
    await api('/push', { method: 'POST', body: { endpoint: j.endpoint, keys: j.keys, lang } });
  },
  /** Must be called from a tap: the permission question is refused otherwise. */
  async enable() {
    if (!('Notification' in window) || !('PushManager' in window)) return false;
    if (await Notification.requestPermission() !== 'granted') { this.draw(); return false; }
    const reg = await navigator.serviceWorker.ready;
    if (!this.key) this.key = (await api('/follows')).pushKey;
    const raw = atob(this.key.replaceAll('-', '+').replaceAll('_', '/'));
    const sub = await reg.pushManager.getSubscription() ?? await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: Uint8Array.from(raw, c => c.charCodeAt(0)) });
    await this.save(sub);
    this.draw();
    return true;
  },
  async disable() {
    const sub = await this.current();
    if (sub) {
      await api('/push', { method: 'DELETE', body: { endpoint: sub.endpoint } }).catch(() => {});
      await sub.unsubscribe();
    }
    this.draw();
  },
  async draw() {
    const can = 'Notification' in window && 'PushManager' in window;
    const ios = /iPhone|iPad/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
    const sub = can ? await this.current().catch(() => null) : null;
    this.on = !!sub && Notification.permission === 'granted';
    const text = !can ? (ios ? 'pushInstall' : 'pushNone') : Notification.permission === 'denied' ? 'pushDenied' : this.on ? 'pushOn' : 'pushOff';
    $('push-text').textContent = t(text);
    $('push-on').hidden = !can || Notification.permission === 'denied';
    $('push-on').textContent = t(this.on ? 'turnOff' : 'turnOn');
    $('push-on').classList.toggle('soft', this.on);
    $('quiet-row').hidden = $('push-test').hidden = !this.on;
  },
};

// --- followed trips and lines -----------------------------------------------

const follow = {
  trips: [], lines: [], journeys: [], loaded: false,

  async refresh() {
    try {
      const r = await api('/follows');
      Object.assign(this, { trips: r.trips, lines: r.lines, journeys: r.journeys ?? [], loaded: true });
      push.key = r.pushKey;
      if (document.activeElement !== $('quiet')) $('quiet').checked = r.quiet;
    } catch (e) { if (e.status) console.warn(e); }
    this.draw();
    if (current?.name === 'station') station.drawBell();
    if (current?.name === 'trip') trip.drawFollow();
    if (current?.name === 'journey') journey.draw();
  },
  draw() {
    // A journey is one thing, however many rides it has.
    const items = [...journey.all().map(j => ({ id: j.chain, at: j.rides[Math.max(0, j.now)]?.next.est, over: j.over, make: () => journey.card(j) })),
      ...this.trips.filter(f => !f.chain).map(f => ({ id: f.id, at: f.next?.est, over: f.ended, make: () => this.card(f) }))].sort((a, b) => !!a.over - !!b.over || (a.at ?? Infinity) - (b.at ?? Infinity));
    patch($('coming'), items.filter(x => x.at && !x.over && x.at - now() < 5400).map(x => [x.id, x.make]));
    patch($('trips'), items.map(x => [x.id, x.make]));
    patch($('flines'), this.lines.map(l => [l.id, () => this.line(l)]));
    $('no-trips').hidden = !this.loaded || this.trips.length > 0;
    $('no-lines').hidden = !this.loaded || this.lines.length > 0;
  },
  card(f) {
    const d = f.next;
    const li = el('li', 'card fav follow');
    const button = (key, name) => { const b = el('button', 'text', t(key)); b.dataset[name] = f.id; return b; };
    if (!d) {
      li.append(el('div', 'fav-name', badge(f.line, f.mode, null), el('span', 'to', el('span', 'dest', f.to), el('span', 'fav-line', f.name))),
        el('p', 'foot', el('span', '', t('notRunning')), button('remove', 'unfollow')));
      return li;
    }
    const off = d.status === 'canceled' || d.status === 'skipped';
    // Half a minute of doubt, as predictions are not exact to the second.
    const riding = !off && f.arrive && d.est < now() - 30;
    if (f.ended || riding) this.ride(li, f, off);
    else {
      const row = departureRow(d, d.est - now() < 5400 ? 'live' : 'clock', f.name, f.station);
      row.querySelector('.to').insertBefore(el('span', 'fav-line', f.name), row.querySelector('.sub'));
      li.append(row);
      if (f.arrive && !f.arrive.terminus && !off) {
        li.append(el('p', 'arrive', el('span', '', t('arrival', { s: f.arrive.name })), el('strong', late(f.arrive.delay) > 0 ? 'bad' : '', clock(f.arrive.est))));
      }
    }
    this.others(li, f, riding);
    const days = dayNames().filter((_, i) => f.weekdays & (1 << i));
    const when = f.ended ? t('ended') : riding ? t('heading', { s: f.to })
      : (days.length === 7 ? t('everyDays', { d: lang === 'fr' ? 'jour' : 'day' }) : days.length ? t('everyDays', { d: days.join(', ') }) : dayName(d.sched, now())) + (f.lead ? ` · ${t('before', { n: f.lead })}` : '');
    li.append(el('p', 'foot', el('span', '', when), f.ended ? button('remove', 'unfollow') : button(riding && f.arrive.terminus ? 'chooseStop' : 'editFollow', 'edit')));
    return li;
  },
  /** On board, only what lies ahead matters: when it arrives, the next stop, how many are left. */
  ride(li, f, off) {
    const d = f.next, a = f.arrive;
    const row = departureRow({ ...d, to: a.name, sched: a.sched, est: a.est, delay: a.delay, platform: a.platform, platformChanged: a.platformChanged,
      status: off ? d.status : a.skipped ? 'skipped' : a.delay == null ? 'scheduled' : 'live', vehicle: null }, f.ended ? 'clock' : 'live', '', f.alight);
    row.querySelector('.to').prepend(el('span', 'fav-line', t(f.ended ? 'arrivedAt' : a.terminus ? 'terminus' : 'arrivingAt')));
    const big = row.querySelector('.big');
    if (!big.matches('.clock, .struck')) { // from an hour on, it is the time of arrival already
      const eta = el('span', 'eta');
      big.replaceWith(eta);
      eta.append(big, el('strong', late(a.delay) > 0 ? 'bad' : '', clock(a.est)));
    }
    li.append(row);
    if (f.ended) { row.classList.add('past'); return; }
    const ahead = (f.stops ?? []).filter(s => s.est > now());
    const last = ahead.length <= 1;
    const info = el('p', 'ahead', el('strong', last && !a.terminus ? 'good' : '', last ? t(a.terminus ? 'lastStop' : 'offNext') : t('towards', { s: nearName(ahead[0].name, a.name) })),
      last ? a.side && el('span', '', t('side_' + a.side)) : el('span', 'quiet', t('stopsLeft', { n: ahead.length })));
    const bar = el('span', 'progress', el('i'));
    bar.firstChild.style.width = Math.round(Math.min(1, Math.max(0, (now() - d.est) / Math.max(1, a.est - d.est))) * 100) + '%';
    li.append(info, bar);
  },
  /** The runs just before and after this one to the same place, one tap away. */
  others(li, f, riding) {
    if (f.ended || (riding && f.next.est < now() - 900)) return;
    const make = (o, key) => {
      if (!o || (key === 'after' && o.est <= now())) return null;
      const m = late(o.delay);
      const b = el('button', key, el('span', 'way', t(key) + (o.est <= now() ? ` · ${t('hasLeft')}` : '')), badge(o.line, o.mode, o.look), el('strong', m > 0 ? 'bad' : '', clock(o.est)), el('span', 'quiet', t('arrives', { t: clock(o.arrive) })));
      Object.assign(b.dataset, { switch: f.id, trip: o.trip, stop: o.stop });
      b.disabled = this.switching;
      return b;
    };
    const before = make(f.before, 'sooner'), after = make(f.after, 'after');
    if (!before && !after) return;
    if (riding && after) li.append(el('p', 'missed', t('missed')));
    li.append(el('div', 'others', before, after));
  },
  async switchTo({ switch: id, trip: to, stop }) {
    const f = this.trips.find(x => x.id === +id);
    if (!f?.next || this.switching) return;
    this.switching = true; // one tap, one step
    this.draw();
    try {
      await api(`/follows/trips/${id}/switch`, { method: 'POST', body: { from: f.next.trip, trip: to, stop: +stop } });
    } catch (e) { console.warn(e); }
    this.switching = false;
    await this.refresh();
  },
  line(l) {
    const off = el('button', 'text danger', t('remove'));
    off.dataset.unline = l.id;
    const li = el('li', 'card fav', el('div', 'fav-name', badge(l.line, l.mode, l.look), el('span', 'to', el('span', 'dest', l.name),
      el('strong', l.alerts.length ? 'bad' : 'good', l.alerts.length === 0 ? t('allGood') : l.alerts.length === 1 ? t('alerts1') : t('alertsN', { n: l.alerts.length }))), off));
    if (l.alerts.length) li.append(el('div', 'alerts open', ...l.alerts.map(alertBox)));
    return li;
  },

  // The sheet either adds a trip or edits a followed one.
  open({ trip: ref, stop, stops, line, to, item }) {
    this.sheet = { ref, item, stops };
    const pick = (id, options, value) => {
      $(id).replaceChildren(...options.map(([v, label]) => new Option(label, v)));
      $(id).value = value;
    };
    $('sheet-title').textContent = t(item ? 'editFollow' : 'followTrip');
    $('sheet-trip').textContent = `${line} → ${to}`;
    const last = stops.length - 1;
    pick('f-from', stops.slice(0, last).map((s, i) => [i, `${clock(s.dep)}  ${s.name}`]), stop);
    $('f-from').disabled = !!item;
    const offAt = () => pick('f-alight', [['', t('nowhere')], ...stops.map((s, i) => [s.station, `${clock(s.arr)}  ${s.name}`, i]).filter(x => x[2] > +$('f-from').value)], '');
    offAt();
    $('f-from').onchange = offAt;
    if (item?.alight) $('f-alight').value = item.alight;
    if ($('f-alight').selectedIndex < 0) $('f-alight').value = '';
    pick('f-lead', [[0, t('never')], ...[5, 10, 15, 20, 30, 45].map(n => [n, t('before', { n })])], item?.lead ?? store.get('lead') ?? 10);
    $('f-days').replaceChildren(...dayNames().map((n, i) => {
      const b = el('button', 'day-chip', n);
      b.type = 'button';
      b.setAttribute('aria-pressed', !!((item?.weekdays ?? 0) & (1 << i)));
      return b;
    }));
    this.daysText();
    $('f-remove').hidden = !item;
    $('f-cancel').hidden = !!item;
    $('f-save').textContent = t(item ? 'done' : 'saveFollow');
    status($('sheet-error'));
    $('sheet').showModal();
  },
  days: () => [...$('f-days').children].reduce((m, b, i) => m | (b.getAttribute('aria-pressed') === 'true' ? 1 << i : 0), 0),
  daysText() { $('f-days-text').textContent = t(this.days() ? 'weekly' : 'once'); },
  async edit(id) {
    const f = this.trips.find(x => x.id === id);
    if (!f?.next) return;
    const v = await api('/trips/' + f.next.trip);
    this.open({ stop: f.next.stop, stops: v.stops, line: f.line, to: f.to, item: f });
  },
  async save() {
    const { ref, item } = this.sheet;
    const options = { weekdays: this.days(), lead: +$('f-lead').value, alight: $('f-alight').value };
    // Asked first, while the tap still counts as one.
    const allowed = push.on ? null : push.enable().catch(e => console.warn(e));
    $('f-save').disabled = true;
    try {
      if (item) await api('/follows/trips/' + item.id, { method: 'PUT', body: options });
      else await api('/follows/trips', { method: 'POST', body: { trip: ref, stop: +$('f-from').value, ...options } });
      store.set('lead', options.lead);
      await allowed;
      $('sheet').close();
      await this.refresh();
      toast(item ? t('saved') : [t('followed'), options.lead && push.on && t('remindSet', { n: options.lead })].filter(Boolean).join(' · '), item ? null : [t('view'), () => goTo('#/follow')]);
    } catch { status($('sheet-error'), t('failed')); }
    $('f-save').disabled = false;
  },
  async drop(id) {
    await api('/follows/trips/' + id, { method: 'DELETE' });
    await this.refresh();
  },
  async remove() {
    try {
      await api('/follows/trips/' + this.sheet.item.id, { method: 'DELETE' });
      $('sheet').close();
      await this.refresh();
      toast(t('unfollowed'));
    } catch { status($('sheet-error'), t('failed')); }
  },
};

// --- journeys ---------------------------------------------------------------

const WALK = '<circle cx="13" cy="4.300" r="1.600"/><path d="m9 21 2.500-6-2-2.500L11 8l3.500 3 3 1M14 21l-1-4-1.500-2M7 11.500 11 8"/>';
const SPOT = '<path d="M12 21s6.500-6 6.500-11a6.500 6.500 0 0 0-13 0c0 5 6.500 11 6.500 11z"/><circle cx="12" cy="10" r="2.300"/>';
const ARROW = '<path d="M20 4 4 10.600l7 2.400 2.400 7z"/>';
/** How full a train is, as on Swiss timetables: one to three people. */
const load = n => {
  if (!n) return null;
  const x = el('span', 'load l' + n, icon([4, 12, 20].map((x, i) => `<g class="${i < n ? 'in' : ''}"><circle cx="${x}" cy="7" r="2.600"/><path d="M${x - 3.200} 19v-4.500a3.200 3.200 0 0 1 6.400 0V19z"/></g>`).join('')));
  x.setAttribute('role', 'img');
  x.setAttribute('aria-label', t('load' + n));
  x.title = t('load' + n);
  return x;
};
const mins = s => Math.max(0, Math.floor(s / 60));
const spell = s => { const m = Math.round(s / 60); return m < 60 ? `${m} min` : `${Math.floor(m / 60)} h ${String(m % 60).padStart(2, '0')}`; };
const ME = { me: true };

// The map itself is only fetched when it is opened.
const maps = {
  ref: p => p.station ? `s:${p.station}${p.platform ? '@' + p.platform : ''}` : p.lat ? `g:${p.lat.toFixed(5)},${p.lon.toFixed(5)}` : null,
  label: (p, mode) => p.platform ? t(mode === 'train' ? 'platform' : 'stopPoint', { p: p.platform }) : nearName(p.name ?? ''),
  /** From where one gets off to where the next one leaves. */
  change(a, b) {
    const from = this.ref(a.to), to = this.ref(b.from);
    return from && to && from !== to ? { from, to, fromText: this.label(a.to, a.mode), toText: this.label(b.from, b.mode), title: b.from.name } : null;
  },
  /** A line of text that opens a map, if there is something to show. */
  line(cls, view, ...kids) {
    if (!view?.from || !view.to || demo) return el('p', cls, ...kids);
    const b = el('button', cls + ' tomap', ...kids, el('span', 'map-chip', t('map')));
    b.dataset.map = JSON.stringify(view);
    return b;
  },
  async open(view) {
    try { (await import('./map.js')).open(await view, { api, located: !!store.get('located') }); } catch (e) { console.warn(e); toast(t('mapFailed')); }
  },
  colour: look => look?.bg ?? (look?.logo && !/^(s|r)(-|$)/.test(look.logo) ? '#eb0000' : '#2f45d8'),
  /** Every ride of a journey, and where it changes. */
  async journey(j) {
    const rides = j.plan.legs.filter(l => l.kind === 'ride'), back = () => this.open(this.journey(j));
    const runs = await Promise.all(rides.map(l => api('/trips/' + l.trip)));
    const lines = [], pins = [];
    rides.forEach((l, i) => {
      const stops = runs[i].stops, end = stops.findIndex((s, n) => n > l.stop && s.station === l.to.station);
      const part = stops.slice(l.stop, end < 0 ? undefined : end + 1);
      lines.push({ points: part.map(s => [s.lat, s.lon]), color: this.colour(l.look) });
      const way = i ? this.change(rides[i - 1], l) : null;
      pins.push({ lat: part[0].lat, lon: part[0].lon, text: `${clock(l.from.est)} ${nearName(l.from.name)}`, cls: i ? '' : 'start', tap: way && (() => this.open({ ...way, back })) });
      if (i === rides.length - 1) pins.push({ lat: part.at(-1).lat, lon: part.at(-1).lon, text: `${clock(l.to.est)} ${nearName(l.to.name)}`, cls: 'end' });
    });
    return { title: j.to.name, sub: rides.length > 1 ? t('tapChange') : '', lines, pins };
  },
  stop: s => ({ title: s.name, from: 'me', to: 's:' + s.id, toText: nearName(s.name), go: s.id, pins: [{ lat: s.lat, lon: s.lon, text: nearName(s.name), cls: 'end' }] }),
  /** Where one platform is. */
  async platform({ station, name, platform, text }) {
    const s = await api(`/stations/${encodeURIComponent(station)}/platforms?platform=${encodeURIComponent(platform)}`);
    return { title: `${name}, ${text}`, note: s.platform ? '' : t('platformUnknown'), from: 'me', to: `s:${station}@${platform}`, toText: s.platform ? text : nearName(name), pins: [{ lat: s.lat, lon: s.lon, text: s.platform ? text : nearName(name), cls: 'end' }] };
  },
  /** All stops around, the closest first. */
  around(list, pos) {
    const back = () => this.open(this.around(list, pos));
    return { title: t('nearby'), sub: t('tapStation'), list: true, here: pos && { lat: pos.latitude, lon: pos.longitude },
      pins: list.map(s => ({ lat: s.lat, lon: s.lon, name: s.name, text: s.name.split(', ').slice(1).join(', ') || s.name, tap: () => this.open({ ...this.stop(s), back }) })) };
  },
  /** The platforms of a stop, and the way to each. */
  async station(info) {
    const list = await api(`/stations/${encodeURIComponent(info.id)}/platforms`), mode = info.modes?.[0];
    const back = () => this.open(this.station(info)), to = 's:' + info.id;
    if (list.length < 2) return { title: info.name, from: 'me', to: list.length ? `${to}@${list[0].platform}` : to, toText: nearName(info.name), pins: [{ lat: info.lat, lon: info.lon, text: nearName(info.name), cls: 'end' }] };
    return { title: info.name, sub: t('tapPlatform'), list: true, pins: list.sort((a, b) => a.platform.localeCompare(b.platform, 'en', { numeric: true })).map(p => ({ ...p, text: p.platform, cls: 'small',
      tap: () => this.open({ title: `${nearName(info.name)}, ${t(mode === 'train' ? 'platform' : 'stopPoint', { p: p.platform })}`, from: 'me', to: `${to}@${p.platform}`, toText: p.platform, pins: [{ lat: p.lat, lon: p.lon, text: p.platform, cls: 'end' }], back }) })) };
  },
  /** Where a vehicle goes, with the way to the stop it is taken at. */
  trip(d, from) {
    const s = d.stops[Math.max(0, from)], last = d.stops.at(-1), back = () => this.open(this.trip(d, from));
    const name = this.label(s, d.mode);
    return { title: `${d.line} → ${d.to}`, sub: t('tapStop'), lines: [{ points: d.stops.map(x => [x.lat, x.lon]), color: this.colour(d.look) }], pins: [
      { lat: s.lat, lon: s.lon, text: `${clock(s.dep + (s.depDelay ?? 0))} ${nearName(s.name)}`, cls: 'start', tap: () => this.open({ title: [s.name, s.platform && name].filter(Boolean).join(', '), from: 'me', to: this.ref(s), toText: name, pins: [{ lat: s.lat, lon: s.lon, text: name, cls: 'end' }], back }) },
      { lat: last.lat, lon: last.lon, text: nearName(last.name), cls: 'end' }] };
  },
};

const plan = {
  from: ME, to: null, at: null, by: 'dep', trips: [], open: new Set(), state: 'idle', got: 0,

  /** From a link or a notification: #/p?from=s:8503000&to=s:8507000 */
  async load(params) {
    const key = String(params);
    if (key === this.key) return;
    this.key = key;
    const end = async v => {
      if (!v) return null;
      const [, id] = v.match(/^s:(.+)$/) ?? [];
      if (!id) return null;
      const known = [...home.favs.map(f => ({ id: f.station, name: f.name, modes: f.modes })), ...(store.get('recent') ?? [])].find(x => x.id === id) ?? await api('/stations/' + encodeURIComponent(id)).catch(() => null);
      return known && { id, name: known.name, modes: known.modes };
    };
    const [from, to] = await Promise.all([end(params.get('from')), end(params.get('to'))]);
    Object.assign(this, { from: from ?? ME, to, at: +params.get('at') || null, by: params.get('by') === 'arr' ? 'arr' : 'dep' });
    this.search();
  },
  title: p => !p ? '' : p.me ? t('myPlace') : p.name,
  async param(p) {
    if (!p.me) return p.id ? 's:' + p.id : `g:${p.lat.toFixed(5)},${p.lon.toFixed(5)}`;
    if (!home.pos || Date.now() - home.posAt > 120000) {
      await new Promise((ok, no) => navigator.geolocation.getCurrentPosition(x => { home.pos = x.coords; home.posAt = Date.now(); store.set('located', true); ok(); }, no, { enableHighAccuracy: true, timeout: 12000, maximumAge: 60000 }));
    }
    return `g:${home.pos.latitude.toFixed(4)},${home.pos.longitude.toFixed(4)}`;
  },
  /** Starts over, after any change of the question. */
  search() {
    Object.assign(this, { trips: [], got: 0, state: this.to ? 'loading' : 'idle', more: true });
    this.open.clear();
    this.draw();
    if (this.to) this.fetch();
  },
  async fetch(way) {
    if (!this.to || !this.from) return;
    this.req?.abort();
    const { signal } = this.req = new AbortController();
    const list = this.trips;
    try {
      const q = new URLSearchParams({ from: await this.param(this.from), to: await this.param(this.to) });
      if (signal.aborted) return;
      this.asked = { from: q.get('from'), to: q.get('to') };
      let at = this.at, by = this.by;
      if (way === 'later') { at = Math.max(...list.map(x => x.dep)) + 60; by = 'dep'; }
      if (way === 'earlier') { at = Math.min(...list.map(x => x.dep)); by = 'dep'; q.set('dir', 'earlier'); }
      if (at) q.set('at', at);
      if (by === 'arr') q.set('by', by);
      const r = await api('/plan?' + q, { signal });
      if (signal.aborted) return;
      const all = new Map(this.trips.map(x => [x.id, x]));
      for (const x of r.trips) all.set(x.id, x);
      this.trips = [...all.values()].sort((a, b) => a.dep - b.dep || a.arr - b.arr);
      if (way && !r.trips.length) this.more = false;
      if (!way) {
        this.got = now();
        const same = (a, b) => this.title(a) === this.title(b);
        const pair = { from: this.from, to: this.to };
        store.set('plans', [pair, ...(store.get('plans') ?? []).filter(x => !(same(x.from, pair.from) && same(x.to, pair.to)))].slice(0, 6));
      }
      this.state = this.trips.length ? 'ok' : 'none';
    } catch (e) {
      if (signal.aborted) return;
      if (!list.length) this.state = e.code === 1 ? 'denied' : e.code ? 'lost' : e.status === 429 ? 'busy' : e.status === 501 ? 'off' : 'failed';
      this.got = now(); // not again before the next round
    }
    this.draw();
  },
  refresh() { if (this.to && this.state !== 'loading' && now() - this.got > 55) this.fetch(); },
  draw() {
    if ($('pane-plan').hidden) return;
    for (const k of ['from', 'to']) {
      const b = $('p-' + k);
      b.lastElementChild.textContent = this.title(this[k]) || t(k === 'to' ? 'whereTo' : 'whereFrom');
      b.classList.toggle('blank', !this[k]);
    }
    $('p-dep').setAttribute('aria-pressed', this.by === 'dep');
    $('p-arr').setAttribute('aria-pressed', this.by === 'arr');
    $('p-when').textContent = this.at ? [dayName(this.at, now()), clock(this.at)].filter(x => x !== t('today')).join(' ') : t('now');
    $('p-now').hidden = !this.at;
    if (document.activeElement !== $('p-at')) $('p-at').value = toLocal(this.at ?? now());
    const list = this.trips.filter(x => this.at || x.dep > now() - 90 || this.open.has(x.id));
    patch($('plans'), this.state === 'loading' ? skeleton(4) : list.map(x => [x.id, () => this.card(x)]));
    $('plans').classList.toggle('card', this.state === 'loading');
    const text = { idle: 'planEmpty', none: 'noPlans', busy: 'planBusy', off: 'planOff', failed: 'planFailed', denied: 'locationDenied', lost: 'locationFailed' }[this.state];
    status($('p-status'), text ? t(text) : '');
    for (const x of ['earlier', 'later']) $('p-' + x).hidden = this.state !== 'ok' || !this.more;
    const recent = this.state === 'idle' ? store.get('plans') ?? [] : [];
    $('p-recent').hidden = $('p-recent-title').hidden = !recent.length;
    $('p-recent').replaceChildren(...recent.map((x, i) => {
      const b = el('button', 'stop', icon(PATHS.route), el('span', 'to', el('span', 'fav-line', this.title(x.from)), el('span', 'dest', this.title(x.to))));
      b.dataset.recent = i;
      return el('li', '', b);
    }));
  },
  when(p, cls = '') {
    const m = late(p.delay);
    return el('span', 'at ' + cls, el('time', '', clock(p.sched)), m ? el('strong', m > 0 ? 'bad' : 'good', minutes(m) + '′') : null);
  },
  plat: (p, mode) => p.platform ? platform(p, mode) : null,
  rides: x => x.legs.filter(l => l.kind === 'ride'),
  followed(x) { const r = this.rides(x); return r.length && follow.trips.find(f => f.chain && f.next?.trip === r[0].trip); },
  /** What happens between two rides: how long there is, and how long it takes. */
  changes(x) {
    const out = [];
    let prev = null, walk = 0, stay = false;
    for (const l of x.legs) {
      if (l.kind !== 'ride') { walk += l.secs; stay ||= !!l.stay; continue; }
      if (prev) {
        const left = l.from.est - prev.to.est, planned = l.from.sched - prev.to.sched;
        out.push({ to: l, walk, stay, left, state: stay ? '' : left < Math.min(60, planned) ? 'missed' : left < walk && left <= planned - 60 ? 'tight' : '' });
      }
      prev = l; walk = 0; stay = false;
    }
    return out;
  },
  card(x) {
    const open = this.open.has(x.id), rides = this.rides(x), first = rides[0], last = rides.at(-1), ch = this.changes(x);
    const missed = x.broken || ch.some(c => c.state === 'missed'), tight = ch.some(c => c.state === 'tight');
    const li = el('li', 'card journey' + (x.canceled ? ' off' : ''));
    const wait = Math.floor((x.dep - now()) / 60);
    const strip = el('span', 'strip', ...x.legs.flatMap(l => l.kind === 'ride' ? [badge(l.line, l.mode, l.look)]
      : l.kind === 'walk' && l.secs >= 60 ? [el('span', 'foot-leg', icon(WALK), String(mins(l.secs)))] : []));
    // From door to door. When and where the first vehicle leaves is told below.
    const start = first && first === x.legs[0] ? this.when(first.from, 'main') : el('span', 'at main', el('time', '', clock(x.dep)));
    const end = first && last === x.legs.at(-1) ? this.when(last.to, 'main') : el('span', 'at main', el('time', '', clock(x.arr)));
    const head = el('button', 'jhead', el('span', 'span', start, el('i'), end),
      !this.at && wait >= 0 && wait < 60 && !x.canceled ? el('span', 'go-in', el('small', 'quiet', t('goIn')), el('span', 'big', wait < 1 ? '<1' : String(wait), el('small', '', t('min')))) : el('span', ''),
      strip,
      first && first !== x.legs[0] ? el('span', 'sub', el('span', '', t('startAt', { t: clock(first.from.sched), s: first.from.name })), late(first.from.delay) ? delayTag({ ...first.from, status: 'live' }) : null, this.plat(first.from, first.mode)) : null,
      el('span', 'sub', el('span', '', spell(x.arr - x.dep)), el('span', '', !first ? t('noRide') : ch.length === 0 ? t('direct') : ch.length === 1 ? t('change1') : t('changeN', { n: ch.length })),
        first && first === x.legs[0] ? this.plat(first.from, first.mode) : null, load(Math.max(0, ...rides.map(l => l.load ?? 0))),
        x.canceled ? el('strong', 'bad', t('canceled')) : missed || tight ? el('strong', 'bad', t(missed ? 'missedChange' : 'broken')) : null));
    head.dataset.open = x.id;
    head.setAttribute('aria-expanded', open);
    li.append(head);
    if (open) li.append(this.detail(x, ch));
    return li;
  },
  /** The steps of a journey, planned or followed. */
  timeline(x, ch, { to, ends, after, change }) {
    const box = el('div', 'legs');
    const spot = (p, l, side) => el('div', 'leg-stop', this.when(p), el('span', 'dest', p.name), p.platform && platform(p, l.mode, p.station, p.name), side && el('span', 'side', t('side_' + side)));
    x.legs.forEach((l, i) => {
      if (l.kind === 'ride') {
        const c = ch.find(c => c.to === l);
        if (c) {
          const prev = x.legs.slice(0, i).findLast(o => o.kind === 'ride'), from = prev.to;
          const moved = from.station !== l.from.station;
          box.append(maps.line('leg-change' + (c.state ? ' bad' : ''), c.stay ? null : maps.change(prev, l), icon(c.stay ? PATHS.stay : WALK), el('span', '', c.stay ? t('stay')
            : [t(moved ? 'walkTo' : 'changeAt', { s: l.from.name }), c.state === 'missed' ? t('missedChange') : t('changeTime', { n: mins(c.left) }), c.state !== 'missed' && c.walk >= 60 && (c.state || c.walk <= c.left) && t('needs', { n: Math.ceil(c.walk / 60) })].filter(Boolean).join(' · '))), change?.(c) ?? '');
        }
        const ride = el(l.trip ? 'a' : 'div', 'leg-ride', badge(l.line, l.mode, l.look), el('span', 'to', el('span', '', '→ ' + l.head),
          el('span', 'sub', l.canceled ? el('strong', 'bad', t('canceled')) : null, el('span', '', l.between ? t(l.between === 1 ? 'between1' : 'betweenN', { n: l.between }) : t('between0')), load(l.load))));
        if (l.trip) ride.href = `#/t/${l.trip}?s=${l.stop}`;
        box.append(el('div', `leg ${l.mode}${l.ride && journey.over(l.ride) ? ' gone' : ''}`, spot(l.from, l), ride, spot(l.to, l, l.side)), after?.(l) ?? '');
      } else if ((i === 0 || i === x.legs.length - 1) && l.secs >= 60) {
        const last = i > 0, name = last && !l.to.station ? this.title(to) : l.to.name;
        const near = x.legs[last ? i - 1 : i + 1], stop = last ? near.to : near.from;
        const a = maps.line('leg-change', { from: last ? maps.ref(stop) : ends?.from, to: last ? ends?.to : maps.ref(stop), fromText: last ? maps.label(stop, near.mode) : t('from'), toText: last ? name : maps.label(stop, near.mode), title: t('walkTo', { s: name }) },
          icon(WALK), el('span', '', `${i === 0 ? clock(x.dep) + ' · ' : ''}${t('walkTo', { s: name })} · ${mins(l.secs)} min`));
        box.append(a);
      }
    });
    return box;
  },
  detail(x, ch) {
    const box = this.timeline(x, ch, { to: this.to, ends: this.asked });
    const rides = this.rides(x), can = rides.length && rides.every(l => l.trip) && !x.canceled;
    const acts = el('div', 'leg-acts');
    if (can) {
      const on = this.followed(x), b = el('button', 'primary' + (on ? ' soft' : ''), t(on ? 'seeFollowed' : 'followJourney'));
      b.dataset.go = x.id;
      b.disabled = !!this.busy;
      acts.append(b);
    }
    if (navigator.share) { const b = el('button', 'text', t('share')); b.dataset.share = x.id; acts.append(b); }
    box.append(acts);
    return box;
  },
  async toggleFollow(id) {
    const x = this.trips.find(o => o.id === id), on = this.followed(x);
    if (on) return goTo('#/j/' + on.chain);
    // Asked first, while the tap still counts as one.
    const allowed = push.on ? null : push.enable().catch(e => console.warn(e));
    this.busy = true;
    this.draw();
    try {
      const r = toRides(x), remind = store.get('lead') ?? 10;
      r.legs[0].lead = remind ? Math.min(90, remind + mins(r.walkIn)) : 0;
      const end = (p, at, near) => ({ name: p.me ? near : this.title(p), at });
      const { chain } = await api('/journeys', { method: 'POST', body: wireJourney({ from: end(this.from, this.asked.from, r.legs[0].show.name), to: end(this.to, this.asked.to, this.rides(x).at(-1).to.name) }, r) });
      await allowed;
      await follow.refresh();
      goTo('#/j/' + chain);
      toast([t('journeyFollowed'), push.on ? remind && t('remindSet', { n: remind }) : t('noPushYet')].filter(Boolean).join(' · '));
    } catch (e) { console.warn(e); toast(t('notSaved')); }
    this.busy = false;
    this.draw();
  },
  async share(id) {
    const x = this.trips.find(o => o.id === id);
    const text = [`${this.title(this.from)} → ${this.title(this.to)}`, ...this.rides(x).map(l => `${clock(l.from.est)} ${l.from.name}${l.from.platform ? ` (${t(l.mode === 'train' ? 'platform' : 'stopPoint', { p: l.from.platform })})` : ''} · ${l.line} · ${clock(l.to.est)} ${l.to.name}`)].join('\n');
    await navigator.share({ text }).catch(() => {});
  },
  setTime(at, by = this.by) { Object.assign(this, { at, by }); this.search(); },
  swap() { [this.from, this.to] = [this.to, this.from]; this.search(); },

  // --- choosing a place
  pick(end) {
    this.end = end;
    $('picker-title').textContent = t(end === 'to' ? 'whereTo' : 'whereFrom');
    $('p-q').value = '';
    this.find('');
    $('picker').showModal();
  },
  options(list) {
    this.found = list;
    $('p-results').replaceChildren(...list.map((p, i) => {
      const b = el('button', 'stop', p.modes ? el('span', 'pictos', ...p.modes.slice(0, 1).map(picto)) : el('span', 'spot', icon(p.me ? ARROW : SPOT)), el('span', 'dest', this.title(p)));
      b.dataset.place = i;
      return el('li', '', b);
    }));
  },
  async find(q) {
    this.finding?.abort();
    clearTimeout(this.waiting);
    q = q.trim();
    status($('p-hint'));
    const { signal } = this.finding = new AbortController();
    // A favorite has an id of its own, next to that of its stop.
    const short = s => ({ id: s.station ?? s.id, name: s.name, modes: s.modes ?? [] });
    if (!q) {
      const used = (store.get('plans') ?? []).flatMap(x => [x.to, x.from]).filter(p => p && !p.me);
      const all = [ME, ...used, ...home.favs.map(short), ...(store.get('recent') ?? []).map(short)];
      return this.options(all.filter((p, i) => all.findIndex(o => this.title(o) === this.title(p)) === i).slice(0, 12));
    }
    try {
      const at = home.pos ? `&lat=${home.pos.latitude.toFixed(3)}&lon=${home.pos.longitude.toFixed(3)}` : '';
      const stops = (await api('/stations?q=' + encodeURIComponent(q) + at, { signal })).slice(0, 8).map(short);
      if (signal.aborted) return;
      this.options(stops);
      if (q.length < 4) return stops.length || status($('p-hint'), t('noResults', { q }));
      // Addresses cost a call elsewhere, so they wait for a pause in typing.
      await new Promise(ok => { this.waiting = setTimeout(ok, 450); });
      if (signal.aborted) return;
      const places = await api('/places?q=' + encodeURIComponent(q), { signal }).catch(e => { if (signal.aborted) throw e; return []; });
      if (signal.aborted) return;
      const spots = places.filter(p => !stops.some(s => s.name === p.name)).slice(0, /\d/.test(q) ? 8 : 4);
      this.options(/\d/.test(q) ? [...spots, ...stops] : [...stops.slice(0, spots.length ? 5 : 8), ...spots]); // a number means an address
      if (!this.found.length) status($('p-hint'), t('noResults', { q }));
    } catch (e) { if (!signal.aborted) status($('p-hint'), t('failed')); }
  },
  choose(p) {
    const other = this.end === 'to' ? 'from' : 'to';
    if (this[other] && this.title(this[other]) === this.title(p)) this[other] = this[this.end] ?? (p.me ? null : ME);
    this[this.end] = p;
    $('picker').close();
    document.activeElement?.blur(); // the field it returns to needs no outline
    this.search();
  },
};

// --- search -----------------------------------------------------------------

const search = {
  enter() { setSky(now()); this.run($('q').value); },
  refresh() {},
  tick() {},
  async run(q) {
    this.query?.abort();
    q = q.trim();
    $('results-title').textContent = t(q ? 'results' : 'recent');
    if (!q) {
      const recent = store.get('recent') ?? [];
      $('results-title').hidden = !recent.length;
      $('results').replaceChildren(...recent.map(stationRow));
      status($('search-status'));
      return;
    }
    this.query = new AbortController();
    try {
      const at = home.pos ? `&lat=${home.pos.latitude.toFixed(3)}&lon=${home.pos.longitude.toFixed(3)}` : '';
      const list = await api('/stations?q=' + encodeURIComponent(q) + at, { signal: this.query.signal });
      $('results-title').hidden = !list.length;
      $('results').replaceChildren(...list.map(stationRow));
      status($('search-status'), list.length ? '' : t(demo ? 'demoOnly' : 'noResults', { q }));
    } catch (e) { if (e.name !== 'AbortError') status($('search-status'), t('failed')); }
  },
};

// --- station ----------------------------------------------------------------

const HOUR = 96; // pixels per hour on the rail
const SPAN = 48; // hours in each direction
const PAGE = 25;

const station = {
  group: store.get('group') === true,
  enter(id, params) {
    const same = this.id === id && this.line === (params.get('line') ?? '') && this.to === (params.get('to') ?? '');
    if (!same || !this.at) {
      const sameStop = this.id === id;
      Object.assign(this, { id, line: params.get('line') ?? '', to: params.get('to') ?? '', later: PAGE, earlier: 0, past: [], next: [], loaded: false });
      if (!sameStop) {
        Object.assign(this, { at: null, info: null, walk: 0 });
        $('walk').hidden = true;
        const known = home.favs.find(f => f.station === id) ?? (store.get('recent') ?? []).find(r => r.id === id);
        this.name(known?.name ?? '');
        $('go-there').href = '#/p?' + new URLSearchParams({ to: 's:' + id });
        $('s-modes').replaceChildren(...(known?.modes ?? []).map(picto));
        $('deps')._nodes = null;
        $('deps').replaceChildren();
        $('lines').replaceChildren();
        $('heads').hidden = true;
        this.loadInfo();
      }
    }
    this.buildRail();
    this.draw();
    this.refresh();
  },
  name(x) { $('s-name').textContent = $('station').querySelector('.mini').textContent = x; },
  /** Walking time from where the phone is, if it may be known. */
  drawWalk() {
    const { info } = this, p = home.pos;
    if (!info) return;
    if (store.get('located') && (!p || Date.now() - home.posAt > 120000) && !this.asking) {
      this.asking = true;
      navigator.geolocation.getCurrentPosition(x => { this.asking = false; home.pos = x.coords; home.posAt = Date.now(); this.drawWalk(); this.draw(); }, () => { this.asking = false; home.posAt = Date.now(); }, { timeout: 10000, maximumAge: 60000 });
    }
    const rad = Math.PI / 180;
    const meters = p ? Math.hypot((info.lon - p.longitude) * Math.cos(info.lat * rad), info.lat - p.latitude) * rad * 6371000 : Infinity;
    this.walk = meters < 3000 ? Math.max(1, Math.round(meters * 1.3 / 80)) : 0;
    $('walk').hidden = !!demo && !this.walk;
    $('walk').lastElementChild.textContent = this.walk ? t('directions', { n: this.walk }) : t('map');
    $('walk').href = `https://maps.apple.com/?daddr=${info.lat},${info.lon}&dirflg=w`;
  },
  followedLine() { return follow.lines.find(l => l.station === this.id && l.line === this.line); },
  drawBell() {
    const on = !!this.followedLine();
    $('follow-line').hidden = !this.line;
    $('follow-line').setAttribute('aria-pressed', on);
    $('follow-line').lastElementChild.textContent = t(on ? 'lineAlertsOn' : 'lineAlerts', { l: this.line });
  },
  async toggleLine() {
    const f = this.followedLine();
    const allowed = f || push.on ? null : push.enable().catch(e => console.warn(e));
    $('follow-line').disabled = true;
    try {
      if (f) await api('/follows/lines/' + f.id, { method: 'DELETE' });
      else await api('/follows/lines', { method: 'POST', body: { station: this.id, line: this.line, mode: this.info?.lines.find(l => l.line === this.line)?.mode } });
      await allowed;
      await follow.refresh();
    } catch (e) { console.warn(e); }
    $('follow-line').disabled = false;
  },
  async loadInfo() {
    const id = this.id;
    try {
      const info = await api('/stations/' + encodeURIComponent(id));
      if (id !== this.id) return;
      this.info = info;
      this.drawWalk();
      this.name(info.name);
      $('s-modes').replaceChildren(...info.modes.map(picto));
      const { lines, ...rest } = info;
      store.set('recent', [{ ...rest, lines: lines.slice(0, 8).map(({ heads, ...l }) => l) }, ...(store.get('recent') ?? []).filter(r => r.id !== id)].slice(0, 8));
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
        api(`${base}&limit=${this.group ? 100 : this.later}${at}`, { signal }),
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
    setSky(this.at ?? now());
    $('by-time').setAttribute('aria-pressed', !this.group);
    $('by-line').setAttribute('aria-pressed', this.group);
    $('deps').hidden = this.group;
    $('groups').hidden = !this.group;
    if (this.group) this.drawGroups(); else this.drawList();
    const none = this.loaded && !this.next.length;
    if (demo && !demo.has(this.id)) {
      $('deps').replaceChildren();
      $('deps')._nodes = null;
      for (const x of ['deps', 'later', 'earlier']) $(x).hidden = true;
      return status($('deps-status'), t('demoOnly'));
    }
    status($('deps-status'), this.failed && !this.loaded ? t('failed') : none ? t('noDepartures') : '');
    $('later').hidden = this.group || !this.loaded || this.next.length < this.later || this.later >= 100;
    $('earlier').hidden = this.group || !this.loaded || this.earlier >= 100;
    this.drawAlerts();
    this.drawBell();
    this.drawStar();
    this.drawTime();
  },
  drawGroups() {
    const by = new Map();
    for (const d of this.next) {
      if (!this.at && d.est < now() - 75) continue;
      const k = [d.mode, d.line, d.to].join('|');
      if (!by.has(k)) by.set(k, []);
      by.get(k).push(d);
    }
    const mode = this.at ? 'clock' : 'live';
    patch($('groups'), !this.loaded ? skeleton(6) : [...by].map(([k, list]) => [k, () => {
      const rest = list.slice(1, 4).map(d => el('time', d.status === 'canceled' ? 'struck' : '', clock(d.est)));
      const li = el('li', 'card', departureRow(list[0], mode, $('s-name').textContent, this.id));
      if (rest.length) li.append(el('p', 'then', t('then'), ...rest));
      return li;
    }]));
  },
  drawList() {
    const seen = new Set();
    const rows = [];
    let day = dayName(this.at ?? now(), now());
    let told = this.walk < 2; // tell when to leave for the first vehicle within reach
    const add = (d, mode) => {
      if (seen.has(d.id)) return;
      seen.add(d.id);
      const name = dayName(d.est, now());
      if (name !== day) { day = name; rows.push(['day' + name + rows.length, () => el('li', 'day', name)]); }
      const spare = Math.floor((d.est - now()) / 60) - this.walk;
      const go = !told && mode === 'live' && d.status !== 'canceled' && d.status !== 'skipped' && spare >= 0 && spare <= 20;
      if (go) told = true;
      rows.push([d.id, () => {
        const row = departureRow(d, mode, $('s-name').textContent, this.id);
        if (go) row.querySelector('.sub').append(el('strong', 'go', spare ? t('leaveIn', { n: spare }) : t('leaveNow')));
        return el('li', '', row);
      }]);
    };
    if (this.past.length) day = '';
    for (const d of this.past) if (!this.next.some(n => n.id === d.id)) add(d, 'past');
    if (this.past.length) rows.push(['cut', () => el('li', 'cut', this.at ? clock(this.at) : t('now'))]);
    // Between two refreshes, vehicles that just left drop off the live list.
    for (const d of this.next) if (this.at || d.est >= now() - 75 || d.status === 'canceled') add(d, this.at ? 'clock' : 'live');
    patch($('deps'), this.loaded ? rows : skeleton(8));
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
      ...lines.map(l => chip(badge(l.line, l.mode, l.look), l.line === this.line, l.line, 'line')));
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
    if (this.dragging) setSky(s);
    $('station').classList.toggle('elsewhen', !!at);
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

// Codes of the national timetable worth telling, the most useful first.
const SERVICES = ['FL', 'WR', 'MP', 'NF', 'PH', 'FA', 'FZ', 'RZ', 'BZ', 'VR', 'VB', 'R', 'FS', 'FW', '2'];

const trip = {
  enter(ref, params) {
    setSky(now());
    const s = params.get('s');
    if (ref !== this.ref) {
      Object.assign(this, { ref, data: null, scrolled: false, placed: false });
      $('t-title').textContent = '';
      $('t-line').replaceChildren();
      $('marker').hidden = true;
      $('t-now').hidden = true;
      document.documentElement.style.removeProperty('--tint');
      $('t-sub').textContent = '';
      $('t-stops').replaceChildren();
      $('t-stops')._nodes = null;
      $('t-alerts').replaceChildren();
      $('t-services').hidden = true;
      status($('t-status'), t('loading'));
    }
    this.from = s == null ? -1 : +s;
    this.drawFollow();
    if (!follow.loaded) follow.refresh();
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
    $('t-title').textContent = $('trip').querySelector('.mini').textContent = d.to;
    $('t-line').replaceChildren(badge(d.line, d.mode, d.look));
    document.documentElement.style.setProperty('--tint', d.look.bg ?? (d.look.logo && !/^(s|r)(-|$)/.test(d.look.logo) ? '#eb0000' : 'var(--accent)'));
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
        el('span', 'to', el('span', 'dest', s.name), s.skipped || s.platform || s.load ? el('span', 'sub',
          s.skipped ? el('strong', 'bad', t('skipped')) : s.platform && platform(s, d.mode, s.station, s.name), i >= next && !s.skipped && !d.canceled ? load(s.load) : null) : null));
      if (!demo || demo.has(s.station)) a.href = '#/s/' + encodeURIComponent(s.station);
      return el('li', [i < next && !d.canceled && 'done', i === next && i > 0 && !d.canceled && 'next', i === this.from && 'mine', (s.skipped || d.canceled) && 'off'].filter(Boolean).join(' '), a);
    }]));
    $('t-alerts').replaceChildren(...d.alerts.map(alertBox));
    const services = SERVICES.filter(s => d.services?.includes(s));
    $('t-services').hidden = !services.length;
    $('t-services').replaceChildren(...services.map(s => el('li', '', t('s_' + s))));
    this.drawVehicle(d, leaves, next);
    if (!this.scrolled) {
      this.scrolled = true;
      $('t-stops').children[Math.max(0, Math.min(this.from, next) - 1)]?.scrollIntoView({ block: 'center' });
    }
  },
  drawVehicle(d, leaves, next) {
    const marker = $('marker'), card = $('t-now'), li = $('t-stops').children;
    const running = !d.canceled && next > 0 && next < d.stops.length;
    marker.hidden = !running;
    const s = d.stops[Math.min(next, d.stops.length - 1)];
    const m = late(s.depDelay ?? s.arrDelay);
    const how = m == null ? '' : m === 0 ? t('onTime') : t(m > 0 ? 'late' : 'early', { n: Math.abs(m) });
    card.hidden = d.canceled || (next === 0 && m == null);
    card.replaceChildren(el('strong', '', next === d.stops.length ? t('arrived') : next === 0 ? t('waiting', { s: d.stops[0].name }) : t('towards', { s: s.name })),
      how && el('span', m > 0 ? 'bad' : 'good', how));
    if (!running) return;
    // Glide between two stops in proportion to the time left. This is an estimate.
    const arrives = s.arr + (s.arrDelay ?? s.depDelay ?? 0);
    const part = Math.min(1, Math.max(0, (now() - leaves[next - 1]) / Math.max(1, arrives - leaves[next - 1])));
    const a = li[next - 1].offsetTop, b = li[next].offsetTop;
    const move = `translateY(${a + (b - a) * part}px)`;
    if (this.placed) marker.style.transform = move;
    else {
      marker.style.transition = 'none';
      marker.style.transform = move;
      marker.offsetTop; // apply the position before transitions come back
      marker.style.transition = '';
      this.placed = true;
    }
  },
  followed() { return follow.trips.find(f => f.next?.trip === this.ref); },
  drawFollow() {
    const on = !!this.followed();
    $('t-follow').setAttribute('aria-pressed', on);
    $('t-follow').lastElementChild.textContent = t(on ? 'following' : 'followThis');
  },
  openFollow() {
    const d = this.data, item = this.followed();
    if (!d) return;
    if (item?.chain) return goTo('#/j/' + item.chain);
    const stop = item ? item.next.stop : Math.min(Math.max(this.from, 0), d.stops.length - 2);
    follow.open({ trip: this.ref, stop, stops: d.stops, line: d.line, to: d.to, item });
  },
  async share() {
    const d = this.data;
    if (!d) return;
    const s = d.stops[Math.max(this.from, 0)];
    const m = late(s.depDelay);
    const text = `${d.line} → ${d.to}, ${s.name}, ${clock(s.dep)}${m ? ` (${minutes(m)} min)` : ''}`;
    await navigator.share({ text, url: location.origin + location.pathname + location.hash }).catch(() => {});
  },
  tick() { this.draw(); },
};

// --- followed journeys --------------------------------------------------------

/** Journeys the planner proposes that can really be taken and followed. */
const findJourneys = async q => (await api('/plan?' + new URLSearchParams(q))).trips.filter(x => !x.canceled && !x.broken && plan.rides(x).every(l => l.trip));

/** The rides of a planned journey as they are sent to the server, with the walks around them. */
function toRides(x, margin = 0) {
  const legs = [], changes = plan.changes(x);
  let walkIn = 0, walkOut = 0;
  for (const l of x.legs) {
    if (l.kind !== 'ride') { walkOut += l.secs; continue; }
    if (!legs.length) walkIn = walkOut;
    walkOut = 0;
    const c = changes.find(c => c.to === l);
    // No time at all means that the vehicle goes on under another name.
    legs.push({ trip: l.trip, stop: l.stop, alight: l.to.station, walk: !c ? walkIn + margin : c.stay ? 0 : Math.max(1, c.walk), show: { line: l.line, mode: l.mode, look: l.look, est: l.from.est, name: l.from.name } });
  }
  return { legs, walkIn: legs.length ? walkIn : 0, walkOut };
}
const slim = ({ show, ...leg }) => leg;
const wireJourney = (j, x) => ({ from: j.from, to: j.to, walkIn: x.walkIn, walkOut: x.walkOut, keep: x.keep ?? [], legs: x.legs.map(slim) });

const journey = {
  /** Followed rides that belong together, first one first. */
  all() {
    const chains = Map.groupBy ? Map.groupBy(follow.trips.filter(f => f.chain), f => f.chain) : follow.trips.reduce((m, f) => f.chain ? m.set(f.chain, [...(m.get(f.chain) ?? []), f]) : m, new Map());
    return [...chains].map(([chain, list]) => {
      const rides = list.filter(f => f.next && f.arrive).sort((a, b) => a.next.sched - b.next.sched);
      const [first] = list, end = list.at(-1);
      const meta = follow.journeys.find(x => x.chain === chain) ?? { from: { name: first.name, at: 's:' + first.station }, to: { name: rides.at(-1)?.arrive.name ?? end.name, at: 's:' + end.alight }, walkIn: 0, walkOut: 0 };
      const j = { ...meta, chain, rides, lost: rides.length < list.length };
      j.arr = rides.length ? rides.at(-1).arrive.est + j.walkOut : null;
      j.now = rides.findIndex(f => !this.over(f)); // on board, or the next one to take
      j.over = j.now < 0;
      j.plan = this.view(j);
      j.changes = plan.changes(j.plan);
      j.risk = j.over ? null : j.changes.find((c, i) => i + 1 >= j.now && c.state && !this.left(rides[i + 1]));
      j.off = j.over ? -1 : rides.findIndex((f, i) => i >= j.now && this.off(f));
      j.stuck = j.off >= 0 || j.risk?.state === 'missed'; // it does not get there as planned
      return j;
    });
  },
  get: chain => journey.all().find(j => j.chain === chain),
  off: f => ['canceled', 'skipped'].includes(f.next.status) || !!f.arrive.skipped,
  // Half a minute of doubt, as predictions are not exact to the second.
  left(f) { return !this.off(f) && f.next.est < now() - 30; },
  over: f => f.ended || f.arrive.est < now() - 30,
  /** In the form of a planned journey, so that both look the same. */
  view(j) {
    const legs = [], n = j.rides.length;
    if (n && j.walkIn >= 60) legs.push({ kind: 'walk', secs: j.walkIn, from: {}, to: { name: j.rides[0].name } });
    j.rides.forEach((f, i) => {
      if (i) legs.push({ kind: 'change', secs: f.walk ?? 0, stay: !f.walk });
      const d = f.next, a = f.arrive;
      legs.push({ kind: 'ride', ride: f, line: f.line, mode: f.mode, look: d.look, head: f.to, trip: d.trip, stop: d.stop, load: d.load, side: a.side, canceled: this.off(f), between: Math.max(0, (f.stops?.length ?? 1) - 1),
        from: { name: f.name, station: f.station, sched: d.sched, est: d.est, delay: d.delay, platform: d.platform, platformChanged: d.platformChanged },
        to: { name: a.name, station: f.alight, sched: a.sched, est: a.est, delay: a.delay, platform: a.platform, platformChanged: a.platformChanged } });
    });
    if (n && j.walkOut >= 60) legs.push({ kind: 'walk', secs: j.walkOut, from: {}, to: { name: j.to.name } });
    return { legs, dep: n ? j.rides[0].next.est - j.walkIn : 0, arr: j.arr };
  },
  strip(j) { return el('span', 'strip', ...j.rides.map((f, i) => { const b = badge(f.line, f.mode, f.next.look); if (j.over || i < j.now) b.classList.add('gone'); return b; })); },
  trouble(j) {
    if (j.off < 0 && !j.risk) return null;
    return j.off >= 0 ? t('rideOff', { l: j.rides[j.off].line }) : `${t(j.risk.state === 'missed' ? 'missedChange' : 'broken')} · ${j.risk.to.from.name}`;
  },

  /** In the lists: only the ride that matters now. Everything else is one tap away. */
  card(j) {
    const li = el('li', 'card fav follow trip-card'), href = '#/j/' + j.chain;
    const link = (cls, ...kids) => { const a = el('a', cls, ...kids); a.href = href; return a; };
    const bad = this.trouble(j);
    if (bad) li.append(link('change risk', icon(PATHS.warn), el('span', '', bad), el('strong', '', t('adapt'))));
    li.append(link('trip-head', el('span', 'to', el('span', 'dest', j.to.name), j.arr && !j.stuck ? el('span', 'fav-line', t(j.over ? 'ended' : 'arriveAt', { t: clock(j.arr) })) : null), j.rides.length > 1 ? this.strip(j) : null));
    if (!j.rides.length) li.append(el('p', 'foot', el('span', '', t('notRunning'))));
    if (j.over || !j.rides.length) return li;
    const f = j.rides[j.now], d = f.next;
    if (this.left(f)) follow.ride(li, f, false);
    else {
      const row = departureRow(d, d.est - now() < 5400 ? 'live' : 'clock', f.name, f.station);
      row.querySelector('.to').insertBefore(el('span', 'fav-line', f.name), row.querySelector('.sub'));
      li.append(row);
    }
    for (const a of li.querySelectorAll('a.dep')) a.href = href;
    return li;
  },

  enter(chain) {
    setSky(now());
    this.editing = false;
    this.chain = chain;
    this.draw();
    follow.refresh();
  },
  refresh() { follow.refresh(); },
  tick() { this.draw(); },
  draw() {
    const j = this.get(this.chain);
    for (const id of ['j-now', 'j-legs', 'j-end']) $(id).hidden = !j;
    status($('j-status'), j ? j.lost ? t('notRunning') : '' : t(follow.loaded ? 'journeyGone' : 'loading'));
    if (!j) { $('j-title').textContent = $('j-sub').textContent = ''; return; }
    $('j-title').textContent = $('journey').querySelector('.mini').textContent = j.to.name;
    $('j-sub').textContent = [t('fromX', { s: j.from.name }), j.arr && !j.stuck && t(j.over ? 'arrivedT' : 'arriveAt', { t: clock(j.arr) })].filter(Boolean).join(' · ');
    const [what, when] = this.next(j);
    $('j-now').replaceChildren(el('strong', '', what), when ? el('span', '', when) : '');
    const box = plan.timeline(j.plan, j.changes, { to: { name: j.to.name }, ends: { from: j.from.at, to: j.to.at }, after: l => this.shift(j, j.rides.indexOf(l.ride)), change: c => this.fix(j, c) });
    box.className = 'legs card';
    patch($('j-legs'), [['legs', () => box]]);
    $('j-edit').hidden = j.over || !j.rides.length;
    $('j-edit').setAttribute('aria-pressed', this.editing);
    $('j-edit').lastElementChild.textContent = t(this.editing ? 'done' : 'editTrip');
    const f = j.rides[0];
    $('j-remind').hidden = !f || this.left(f) || this.over(f);
    if (f && document.activeElement !== $('j-lead')) {
      const lead = f.lead ? Math.max(5, f.lead - mins(j.walkIn)) : 0;
      $('j-lead').replaceChildren(...[...new Set([0, 5, 10, 15, 20, 30, 45, lead])].sort((a, b) => a - b).map(n => new Option(n ? t('beforeLeaving', { n }) : t('never'), n)));
      $('j-lead').value = lead;
    }
  },
  /** What to do now, in a few words. */
  next(j) {
    const wait = s => s - now() >= 3600 ? clock(s) : s - now() < 60 ? t('nowShort') : t('inMin', { n: mins(s - now()) });
    if (!j.rides.length) return [t('notRunning')];
    if (j.over) return [t('ended')];
    const f = j.rides[j.now], d = f.next;
    if (this.left(f)) return [t('getOff', { s: f.arrive.name }), wait(f.arrive.est)];
    if (!j.now && j.walkIn >= 60 && d.est - j.walkIn > now() - 60) return [t('leaveFor', { s: f.name }), wait(d.est - j.walkIn)];
    return [[t('takeLine', { l: f.line }), d.platform ? t(f.mode === 'train' ? 'platform' : 'stopPoint', { p: d.platform }) : f.name].join(' · '), wait(d.est)];
  },
  /** Sooner and later, for a ride that has not left. */
  shift(j, i) {
    const f = j.rides[i];
    if (i < 0 || f.ended || this.left(f) && f.next.est < now() - 900) return null;
    const prev = j.rides[i - 1], fixed = prev && (this.left(prev) || this.over(prev));
    const make = (o, key) => {
      if (!o || o.est <= now() || fixed && o.est - prev.arrive.est < 60) return null;
      const b = el('button', key, el('span', '', t(key === 'before' ? 'takeSooner' : 'takeLater')), badge(o.line, o.mode, o.look), el('strong', late(o.delay) > 0 ? 'bad' : '', clock(o.est)));
      Object.assign(b.dataset, { shift: i, way: key });
      b.disabled = !!this.busy;
      return b;
    };
    const a = make(f.before, 'before'), b = make(f.after, 'after');
    if (this.off(f)) return this.fixButton(i);
    return this.editing && (a || b) ? el('div', 'shift', a, b) : null;
  },
  fixButton(i) {
    const b = el('button', 'primary fix', t('adaptLong'));
    b.dataset.fix = i;
    b.disabled = !!this.busy;
    return b;
  },
  fix(j, c) {
    const i = j.rides.indexOf(c.to.ride);
    return c.state && i >= j.now && !this.left(j.rides[i]) && !this.off(j.rides[i]) ? this.fixButton(i) : null;
  },

  // --- changing it
  row: (f, i) => ({ keep: f.id, show: { line: f.line, mode: f.mode, look: f.next.look, est: f.next.est, name: f.name }, i }),
  whole: j => ({ from: j.from, to: j.to, walkIn: j.walkIn, walkOut: j.walkOut, keep: [], legs: j.rides.map(f => ({ trip: f.next.trip, stop: f.next.stop, alight: f.alight, walk: f.walk ?? 0, lead: f.lead })) }),
  lead: (f, before, walk) => f.lead ? Math.min(90, Math.max(5, f.lead - mins(before)) + mins(walk)) : 0,
  /** The best way on from ride n, for someone who gets there at a given time. */
  async onward(j, n, at) {
    const prev = j.rides[n - 1];
    const here = prev && j.rides[n]?.station === prev.alight;
    const margin = here ? Math.max(120, j.rides[n].walk ?? 0) : 0; // the planner does not know that a change is needed
    const from = prev ? 's:' + prev.alight : j.from.at;
    if (from === j.to.at) return { legs: [], walkIn: 0, walkOut: 0, arr: at };
    const list = (await findJourneys({ from, to: j.to.at, at: Math.max(at, now()) + margin })).filter(x => x.dep >= at);
    const [best] = list.sort((a, b) => a.arr - b.arr || b.dep - a.dep);
    return best && { ...toRides(best, margin), arr: best.arr };
  },
  /** The best way to be at ride n by a given time, from where the user is by then. */
  async upTo(j, n, by) {
    const k = j.rides.findIndex(f => !this.left(f) && !this.over(f)), prev = j.rides[k - 1];
    const margin = Math.min(300, Math.max(120, j.rides[n].station === j.rides[n - 1].alight ? j.rides[n].walk ?? 0 : 0));
    const from = prev ? 's:' + prev.alight : j.from.at, start = prev ? prev.arrive.est + 60 : now();
    const list = (await findJourneys({ from, to: 's:' + j.rides[n].station, at: by - margin, by: 'arr' })).filter(x => x.dep >= start && x.arr <= by - 60);
    const [best] = list.sort((a, b) => b.dep - a.dep || b.arr - a.arr);
    return best && { ...toRides(best, prev ? 60 : 0), k, margin };
  },
  async change(i, way) {
    const j = this.get(this.chain), f = j?.rides[i], o = f?.[way];
    if (!o || this.busy) return;
    const ride = { trip: o.trip, stop: o.stop, alight: f.alight, walk: f.walk ?? 0, lead: f.lead, show: { line: o.line, mode: o.mode, look: o.look, est: o.est, name: f.name } };
    const short = (from, to, need, planned) => to - from < Math.max(60, need) && to - from < planned;
    const before = j.rides[i - 1], after = j.rides[i + 1];
    const early = before && !this.left(before) && !this.over(before) && short(before.arrive.est, o.est, f.walk ?? 0, f.next.sched - before.arrive.sched);
    const lateOn = after && short(o.arrive, after.next.est, after.walk ?? 0, after.next.sched - f.arrive.sched);
    const only = { list: j.rides.map((x, n) => n === i ? ride : this.row(x, n)), walkIn: j.walkIn, walkOut: j.walkOut, arr: after ? j.arr : o.arrive + j.walkOut };
    if (!early && !lateOn) return this.save(j, only, t('nowTaking', { l: o.line, t: clock(o.est) }));
    const at = lateOn ? after : f, left = lateOn ? after.next.est - o.arrive : o.est - before.arrive.est;
    const why = t(left < 60 ? 'wouldMiss' : 'wouldTight', { l: o.line, t: clock(o.est), s: at.name, n: mins(left), m: Math.ceil((at.walk ?? 0) / 60) });
    await this.propose(j, why, left >= 60 && !(early && lateOn) ? only : null, async () => {
      const [head, tail] = await Promise.all([early ? this.upTo(j, i, o.est) : null, lateOn ? this.onward(j, i + 1, o.arrive) : null]);
      if (early && !head || lateOn && !tail) return null;
      const list = [...only.list];
      let { walkIn, walkOut, arr } = only;
      if (lateOn) { list.splice(i + 1, list.length, ...tail.legs); ({ walkOut, arr } = tail); }
      if (early) {
        const { k } = head;
        list[i] = { ...ride, lead: 0, walk: head.walkOut || head.margin };
        list.splice(k, i - k, ...head.legs);
        if (!k) {
          if (head.legs.length) ({ walkIn } = head); else walkIn = head.walkOut;
          list[0] = { ...list[0], lead: this.lead(j.rides[0], j.walkIn, walkIn) };
        }
      }
      return { list, walkIn, walkOut, arr };
    });
  },
  /** A connection that no longer works out: another way on from there. */
  async repair(n) {
    const j = this.get(this.chain);
    if (!j?.rides[n] || this.busy) return;
    const prev = j.rides[n - 1], at = prev ? prev.arrive.est : Math.max(now(), j.rides[0].next.est - j.walkIn - 600);
    await this.propose(j, this.trouble(j) ?? t('broken'), null, async () => {
      const tail = await this.onward(j, n, at);
      if (!tail) return null;
      if (!n && tail.legs[0]) tail.legs[0].lead = this.lead(j.rides[0], j.walkIn, tail.walkIn);
      return { list: [...j.rides.slice(0, n).map(this.row), ...tail.legs], walkIn: n ? j.walkIn : tail.walkIn, walkOut: tail.walkOut, arr: tail.arr };
    });
  },
  /** Shows what would change and asks, before anything is saved. */
  async propose(j, why, only, make) {
    const turn = this.turn = {}, old = new Set(j.rides.map(f => f.next.trip));
    this.offer = null;
    $('a-why').textContent = why;
    status($('a-status'), t('searching'));
    $('a-list').replaceChildren();
    $('a-arr').textContent = '';
    $('a-yes').hidden = false;
    $('a-yes').disabled = true;
    $('a-only').hidden = !only;
    $('a-only').onclick = () => { $('adapt').close(); this.save(j, only, t('tripUpdated')); };
    if (!$('adapt').open) $('adapt').showModal();
    let x, text = 'noOther';
    try { x = await make(); } catch (e) { console.warn(e); text = e.status === 429 ? 'planBusy' : 'planFailed'; }
    if (turn !== this.turn || !$('adapt').open) return;
    if (x && !x.list.length) x = null;
    if (x?.list.every(l => l.keep || old.has(l.trip)) && x.list.length === j.rides.length) x = null;
    status($('a-status'), x ? '' : t(text));
    $('a-yes').hidden = !x;
    if (!x) return;
    $('a-list').replaceChildren(...x.list.filter(l => !(l.keep && this.over(j.rides[l.i]))).map(l => el('li', l.keep ? '' : 'fresh', el('time', '', clock(l.show.est)), badge(l.show.line, l.show.mode, l.show.look), el('span', 'dest', l.show.name), l.keep ? null : el('small', '', t('changed')))));
    const by = j.stuck ? 0 : Math.round((x.arr - j.arr) / 60);
    $('a-arr').replaceChildren(el('span', '', t('arriveAt', { t: clock(x.arr) })), by ? el('strong', by > 0 ? 'bad' : 'good', t(by > 0 ? 'laterBy' : 'soonerBy', { n: Math.abs(by) })) : j.stuck ? '' : el('span', 'good', t('sameArrival')));
    $('a-yes').disabled = false;
    this.offer = () => this.save(j, x, t('tripUpdated'));
  },
  async save(j, x, text) {
    const undo = j.lost ? null : this.whole(j);
    const body = wireJourney(j, { ...x, keep: x.list.filter(l => l.keep).map(l => l.keep), legs: x.list.filter(l => !l.keep) });
    if (await this.put(j.chain, body)) toast(text, undo && [t('undo'), () => this.put(j.chain, undo).then(ok => ok && toast(t('undone')))]);
  },
  async put(chain, body) {
    if (this.busy) return false;
    this.busy = true;
    this.draw();
    let ok = true;
    try { await api('/journeys/' + chain, { method: 'PUT', body }); } catch (e) { ok = false; console.warn(e); toast(t('notSaved')); }
    await follow.refresh();
    this.busy = false;
    this.draw();
    return ok;
  },
  async setLead(n) {
    const j = this.get(this.chain), f = j?.rides[0];
    if (!f) return;
    try {
      await api('/follows/trips/' + f.id, { method: 'PUT', body: { weekdays: 0, alight: f.alight, lead: n ? Math.min(90, n + mins(j.walkIn)) : 0 } });
      store.set('lead', n);
      toast(n ? t('remindSet', { n }) : t('never'));
    } catch { toast(t('notSaved')); }
    follow.refresh();
  },
  async stop() {
    const j = this.get(this.chain);
    if (!j) return;
    const undo = j.lost || j.over ? null : this.whole(j);
    try { await api('/journeys/' + j.chain, { method: 'DELETE' }); } catch { return toast(t('notSaved')); }
    await follow.refresh();
    if (depth > 0) { depth--; history.back(); } else location.hash = '#/follow';
    toast(t('unfollowed'), undo && [t('undo'), async () => {
      try { const { chain } = await api('/journeys', { method: 'POST', body: undo }); await follow.refresh(); goTo('#/j/' + chain); } catch { toast(t('notSaved')); }
    }]);
  },
};

// --- navigation -------------------------------------------------------------

const views = { home, search, station, trip, journey };
function goTo(hash) { if (location.hash === hash) return; depth++; forward = true; location.hash = hash; }
let current = null;
let depth = 0;
const scrolls = new Map();

function route() {
  const back = navigatingBack;
  const go = () => show(back);
  const from = current?.name;
  navigatingBack = false;
  // The keyboard only opens if the field is focused right away, so search skips the animation.
  if (!from || !document.startViewTransition || calm.matches || nativeSwipe || location.hash === '#/search') return go();
  let move;
  try {
    move = document.startViewTransition({ update: go, types: [back ? 'back' : 'forward'] });
  } catch { move = document.startViewTransition(go); }
  move.ready.catch(() => {}); // skipped by a newer navigation
  setTimeout(() => move.skipTransition(), 600); // never leave a slow phone on the old page
}

function show(back) {
  const [path, query = ''] = location.hash.slice(1).split('?');
  const [, kind, id] = path.split('/');
  const name = kind === 's' && id ? 'station' : kind === 't' && id ? 'trip' : kind === 'j' && id && !demo ? 'journey' : kind === 'search' ? 'search' : 'home';
  if (current) scrolls.set(current.hash, scrollY);
  $('login').hidden = true;
  for (const v of Object.keys(views)) $(v).hidden = v !== name;
  if (kind === 'follow' && !demo) home.tab = 'follow'; // from a notification
  if (kind === 'p' && !demo) { home.tab = 'plan'; plan.load(new URLSearchParams(query)); }
  current = { name, hash: location.hash };
  views[name].enter(id && decodeURIComponent(id), new URLSearchParams(query));
  scrollTo(0, back ? scrolls.get(location.hash) ?? 0 : 0);
  if (name === 'search' && !back) $('q').focus({ preventScroll: true });
  scrolled();
}

/** The page title moves into the top bar once it scrolls away. */
function scrolled() {
  if (!current) return;
  $(current.name).classList.toggle('scrolled', scrollY > 70);
}
addEventListener('scroll', scrolled, { passive: true });
addEventListener('touchend', scrolled, { passive: true });
setInterval(scrolled, 500); // some scroll events never arrive, notably right after loading
let nativeSwipe = false;
let navigatingBack = false;
addEventListener('popstate', e => { navigatingBack = !forward; forward = false; nativeSwipe = !!e.hasUAVisualTransition; });
let forward = false;
// Platforms are inside rows that lead elsewhere, so they come before every other handler.
document.addEventListener('click', e => {
  const b = e.target.closest('[data-spot]');
  if (!b) return;
  e.preventDefault();
  e.stopImmediatePropagation();
  maps.open(maps.platform(JSON.parse(b.dataset.spot)));
}, true);
document.addEventListener('click', e => {
  const a = e.target.closest('a[href^="#"]');
  if (a) { depth++; forward = a.hash !== location.hash; }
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
  drawPreview();
}

/** A few real departures on the welcome page, from the same bundle as the demo. */
const PREVIEW = '8591988';
let sample = null;
async function drawPreview() {
  sample ??= makeDemo(store);
  try {
    const [{ name }, { departures }] = await Promise.all([sample.answer('/stations/' + PREVIEW), sample.answer(`/stations/${PREVIEW}/departures?limit=3`)]);
    $('preview-name').textContent = name;
    patch($('preview-list'), departures.map(d => [d.id, () => {
      const row = departureRow(d, 'live', name);
      row.href = '/demo' + row.hash;
      return el('li', '', row);
    }]));
    $('preview').hidden = !departures.length;
  } catch { $('preview').hidden = true; }
}

// --- events -----------------------------------------------------------------

$('search-form').addEventListener('submit', e => { e.preventDefault(); $('q').blur(); });
$('go-search').addEventListener('click', () => { $('q').value = ''; });
let typing;
$('q').addEventListener('input', () => { clearTimeout(typing); typing = setTimeout(() => search.run($('q').value), 120); });
$('edit').addEventListener('click', () => { home.editing = !home.editing; home.draw(); });
$('favs').addEventListener('click', e => {
  const b = e.target.closest('[data-act]');
  if (b) home.tool(b.dataset.act, +b.dataset.id).catch(() => home.refresh());
});
$('ask-location').querySelector('button').addEventListener('click', () => home.locate());
for (const x of TABS) $('tab-' + x).addEventListener('click', () => { home.show(x); if (x === 'follow') push.draw(); scrollTo(0, 0); });
const setGroup = on => { station.group = on; store.set('group', on); station.loaded = station.loaded && !on; station.draw(); station.refresh(); };
$('by-time').addEventListener('click', () => setGroup(false));
$('by-line').addEventListener('click', () => setGroup(true));
$('locate').addEventListener('click', () => home.locate());

$('push-on').addEventListener('click', async () => {
  status($('push-result'));
  try { await (push.on ? push.disable() : push.enable()); } catch (e) { console.warn(e); status($('push-result'), t('testFailed')); }
});
$('push-test').addEventListener('click', () => api('/push/test', { method: 'POST' }).then(() => status($('push-result'), t('testSent')), () => status($('push-result'), t('testFailed'))));
$('quiet').addEventListener('change', e => api('/prefs', { method: 'PUT', body: { quiet: e.target.checked } }).catch(() => { e.target.checked = !e.target.checked; }));
for (const list of ['coming', 'trips']) $(list).addEventListener('click', e => {
  const b = e.target.closest('button');
  if (b?.dataset.edit) follow.edit(+b.dataset.edit).catch(console.warn);
  else if (b?.dataset.unfollow) follow.drop(b.dataset.unfollow).catch(console.warn);
  else if (b?.dataset.switch) follow.switchTo(b.dataset);
});
$('flines').addEventListener('click', e => {
  const b = e.target.closest('[data-unline]');
  if (b) api('/follows/lines/' + b.dataset.unline, { method: 'DELETE' }).then(() => follow.refresh(), console.warn);
});
for (const x of ['from', 'to']) $('p-' + x).addEventListener('click', () => plan.pick(x));
$('p-swap').addEventListener('click', () => plan.swap());
$('p-dep').addEventListener('click', () => plan.setTime(plan.at, 'dep'));
$('p-arr').addEventListener('click', () => plan.setTime(plan.at ?? Math.ceil(now() / 300) * 300 + 3600, 'arr'));
$('p-now').addEventListener('click', () => plan.setTime(null, 'dep'));
$('p-at').addEventListener('change', e => { if (e.target.value) plan.setTime(fromLocal(e.target.value)); });
$('p-later').addEventListener('click', () => plan.fetch('later'));
$('p-earlier').addEventListener('click', () => plan.fetch('earlier'));
$('p-q').addEventListener('input', e => plan.find(e.target.value));
$('p-q').addEventListener('keydown', e => { if (e.key === 'Enter' && !e.isComposing && plan.found?.length) { e.preventDefault(); plan.choose(plan.found[0]); } });
$('p-results').addEventListener('click', e => { const b = e.target.closest('[data-place]'); if (b) plan.choose(plan.found[+b.dataset.place]); });
$('picker').querySelector('[data-close]').addEventListener('click', () => $('picker').close());
$('p-recent').addEventListener('click', e => {
  const b = e.target.closest('[data-recent]');
  if (b) { Object.assign(plan, store.get('plans')[+b.dataset.recent], { at: null, by: 'dep' }); plan.search(); }
});
$('plans').addEventListener('click', e => {
  const b = e.target.closest('button');
  if (b?.dataset.open) { if (!plan.open.delete(b.dataset.open)) plan.open.add(b.dataset.open); plan.draw(); }
  else if (b?.dataset.go) plan.toggleFollow(b.dataset.go);
  else if (b?.dataset.share) plan.share(b.dataset.share);
});
document.addEventListener('click', e => {
  const b = e.target.closest('[data-map]');
  if (b) maps.open(JSON.parse(b.dataset.map));
});
$('walk').addEventListener('click', e => { if (!demo && station.info) { e.preventDefault(); maps.open(maps.station(station.info)); } });
$('near-map').addEventListener('click', () => maps.open(maps.around(home.stops, home.pos)));
$('t-map').addEventListener('click', () => { if (trip.data) maps.open(maps.trip(trip.data, trip.from)); });
$('j-map').addEventListener('click', () => { const j = journey.get(journey.chain); if (j?.rides.length) maps.open(maps.journey(j)); });
$('j-legs').addEventListener('click', e => {
  const b = e.target.closest('button');
  if (b?.dataset.way) journey.change(+b.dataset.shift, b.dataset.way);
  else if (b?.dataset.fix) journey.repair(+b.dataset.fix);
});
$('j-lead').addEventListener('change', e => { e.target.blur(); journey.setLead(+e.target.value); });
$('j-edit').addEventListener('click', () => { journey.editing = !journey.editing; journey.draw(); });
$('j-stop').addEventListener('click', () => journey.stop());
$('a-yes').addEventListener('click', () => { $('adapt').close(); journey.offer?.(); });
$('a-no').addEventListener('click', () => $('adapt').close());
$('t-follow').addEventListener('click', () => trip.openFollow());
$('t-share').hidden = !navigator.share;
$('t-share').addEventListener('click', () => trip.share());
$('follow-line').addEventListener('click', () => station.toggleLine());
$('f-days').addEventListener('click', e => {
  const b = e.target.closest('.day-chip');
  if (!b) return;
  // The first day chosen brings the day of this trip along, as it is the one being looked at.
  if (!follow.days()) {
    const { stops, item } = follow.sheet;
    if (!item) $('f-days').children[weekdayIndex(stops[+$('f-from').value].dep)].setAttribute('aria-pressed', 'true');
    b.setAttribute('aria-pressed', 'true');
  } else b.setAttribute('aria-pressed', b.getAttribute('aria-pressed') !== 'true');
  follow.daysText();
});
$('f-save').addEventListener('click', () => follow.save());
$('f-cancel').addEventListener('click', () => $('sheet').close());
$('f-remove').addEventListener('click', () => follow.remove());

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
  for (const box of document.querySelectorAll('dialog')) {
    box.addEventListener('click', e => {
      const r = box.getBoundingClientRect();
      if (e.target === box && (e.clientY < r.top || e.clientY > r.bottom || e.clientX < r.left || e.clientX > r.right)) box.close();
    });
  }
}
$('lang').addEventListener('change', e => { store.set('lang', e.target.value); applyLang(); views[current.name].enter(...currentArgs()); });
const currentArgs = () => {
  const [path, query = ''] = location.hash.slice(1).split('?');
  const id = path.split('/')[2];
  return [id && decodeURIComponent(id), new URLSearchParams(query)];
};
$('logout').addEventListener('click', async () => {
  if (demo) return location.assign('/auth/login');
  await push.disable().catch(() => {});
  const res = await fetch('/auth/logout', { method: 'POST' }).catch(() => null);
  if (!res?.ok) return;
  for (const k of ['favs', 'recent', 'plans']) localStorage.removeItem(k);
  location.replace('/');
});

let account = null;
function applyLang() {
  setLang(store.get('lang'));
  $('lang').value = store.get('lang') ?? '';
  $('q').placeholder = t('search');
  $('q').setAttribute('aria-label', t('search'));
  $('p-q').placeholder = t('placeHint');
  $('p-q').setAttribute('aria-label', t('placeHint'));
  if (account) {
    $('account').textContent = demo ? t('demoNote') : t('signedAs', { n: account.name });
    const v = account.feed?.timetable;
    $('version').textContent = v ? t('version', { v: `${v.slice(6)}.${v.slice(4, 6)}.${v.slice(0, 4)}` }) : '';
  }
  if (station.info) station.chips();
  station.railStart = 0;
  push.draw();
  banner();
}

// Refresh every 15 s and count down in between, only while visible.
let beat = 0;
setInterval(() => {
  if (!document.hidden && !$('login').hidden) drawPreview();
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

if (demo) {
  document.documentElement.classList.add('demo');
  $('demo-note').hidden = false;
  $('tab-near').lastElementChild.dataset.t = 'demoStops';
  $('logout').dataset.t = 'signIn';
  $('logout').classList.remove('danger');
  if (['follow', 'plan'].includes(store.get('tab'))) home.tab = 'favs';
}
applyLang();
$('install').hidden = !!demo || matchMedia('(display-mode: standalone)').matches || navigator.standalone === true;
if (new URLSearchParams(location.search).has('login')) {
  showLogin();
  history.replaceState(null, '', '/');
} else {
  if (location.hash.length > 2) depth = 0;
  route();
  api('/me').then(async me => {
    account = me;
    applyLang();
    // Phones renew their address now and then, and the language may have changed.
    const sub = await push.current();
    if (sub && Notification.permission === 'granted') await push.save(sub);
  }).catch(() => {});
}
navigator.serviceWorker?.register('/sw.js').then(() => push.draw());
navigator.serviceWorker?.addEventListener('message', e => { if (e.data?.go) location.hash = e.data.go.replace(/^\/?#?/, ''); });

// Some iOS versions report no status bar height although the page lies under it.
function fixTop() {
  if (navigator.standalone !== true) return;
  const probe = el('div');
  probe.style.cssText = 'position:fixed;height:env(safe-area-inset-top)';
  document.body.append(probe);
  const known = probe.offsetHeight;
  probe.remove();
  const tall = Math.max(screen.width, screen.height);
  const covers = innerHeight > innerWidth && innerHeight >= tall - 4;
  document.documentElement.style.setProperty('--top-min', known < 20 && covers ? (tall >= 852 ? '59px' : tall >= 812 ? '47px' : '20px') : '0px');
}
fixTop();
addEventListener('resize', fixTop);
