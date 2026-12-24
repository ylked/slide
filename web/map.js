// Maps, loaded only once somebody opens one. Drawn by MapLibre from swisstopo's light base map, which our own server hands out.
import { t } from './i18n.js';

const $ = id => document.getElementById(id);
const BLUE = '#2f45d8';
let L, map, dot, watching, api, view;
let me = null, pins = [], box = null, lines = [];

async function load(first) {
  if (map) return;
  const css = document.createElement('link');
  css.rel = 'stylesheet';
  css.href = '/maplibre-gl.css';
  const js = document.createElement('script');
  js.src = '/maplibre-gl-csp.js';
  const ready = x => new Promise((ok, no) => { x.onload = ok; x.onerror = () => { x.remove(); no(new Error('map not loaded')); }; document.head.append(x); });
  if (!window.maplibregl) await Promise.all([ready(css), ready(js)]);
  L = window.maplibregl;
  L.setWorkerUrl('/maplibre-gl-csp-worker.js');
  const style = await api('/map/styles/ch.swisstopo.lightbasemap.vt/style.json');
  // Heights and rocks are for hikers.
  style.layers = style.layers.filter(l => !/relief/.test(l.source ?? '') && !/contour|spot_elevation|scree|hachure|peaks|hillshade/.test(l.id));
  for (const k of Object.keys(style.sources)) if (/relief/.test(k)) delete style.sources[k];
  const m = new L.Map({ container: 'map-box', style, minZoom: 6, maxZoom: 19.5, maxBounds: [[4.5, 45], [12, 48.6]], attributionControl: false, center: first ? [first.lon, first.lat] : [8.2, 46.8], zoom: first ? 14 : 7, dragRotate: false, pitchWithRotate: false, touchPitch: false, fadeDuration: 0 });
  m.touchZoomRotate.disableRotation();
  m.addControl(new L.AttributionControl({ compact: false }), 'bottom-left');
  await new Promise((ok, no) => { m.once('style.load', ok); setTimeout(() => no(new Error('map too slow')), 15000); }).catch(e => { m.remove(); throw e; });
  m.addSource('ways', { type: 'geojson', data: { type: 'FeatureCollection', features: [] } });
  const round = { 'line-cap': 'round', 'line-join': 'round' };
  m.addLayer({ id: 'way-edge', type: 'line', source: 'ways', filter: ['!', ['get', 'dashed']], layout: round, paint: { 'line-color': '#fff', 'line-width': 9 } });
  m.addLayer({ id: 'way', type: 'line', source: 'ways', filter: ['!', ['get', 'dashed']], layout: round, paint: { 'line-color': ['get', 'color'], 'line-width': 5 } });
  m.addLayer({ id: 'way-unknown', type: 'line', source: 'ways', filter: ['get', 'dashed'], layout: round, paint: { 'line-color': ['get', 'color'], 'line-width': 4, 'line-dasharray': [0.1, 2] } });
  m.on('move', tidy);
  // Safari may keep showing the frame before the last one, so a settled map is drawn twice more.
  let more = 2;
  m.on('movestart', () => { more = 2; });
  m.on('idle', () => { if (more-- > 0) m.triggerRepaint(); });
  map = m;
}

const grow = (lat, lon) => { box = box ? box.extend([lon, lat]) : new L.LngLatBounds([lon, lat], [lon, lat]); };
function line(points, color, dashed) {
  lines.push({ type: 'Feature', properties: { color, dashed: !!dashed }, geometry: { type: 'LineString', coordinates: points.map(([lat, lon]) => [lon, lat]) } });
  map.getSource('ways').setData({ type: 'FeatureCollection', features: lines });
  for (const p of points) grow(...p);
}
function pin({ lat, lon, text, cls = '', tap }) {
  const e = document.createElement(tap ? 'button' : 'div'), label = document.createElement('span');
  e.className = 'pin ' + cls;
  label.textContent = text;
  e.append(label);
  if (tap) e.addEventListener('click', x => { x.stopPropagation(); tap(); });
  pins.push({ e, lat, lon, first: /start|end/.test(cls), marker: new L.Marker({ element: e, anchor: cls === 'small' ? 'center' : 'bottom', offset: cls === 'small' ? [0, 0] : [0, 7] }).setLngLat([lon, lat]).addTo(map) });
  grow(lat, lon);
}
/** A name goes above its dot, else below it, else it waits until the map is closer. It never covers another dot or name. */
function tidy() {
  const at = pins.map(p => ({ p, ...map.project([p.lon, p.lat]) })), taken = at.map(({ p, x, y }) => ({ p, x, y, w: 14, h: 14 }));
  if (me && dot) taken.push({ ...map.project([me.lon, me.lat]), w: 22, h: 22 });
  for (const { p, x, y } of at.sort((a, b) => b.p.first - a.p.first)) {
    const small = p.e.classList.contains('small'), w = p.w ??= p.e.offsetWidth, h = p.h ??= p.e.firstChild.offsetHeight;
    const places = small ? [0] : [-9 - h / 2, 9 + h / 2];
    const free = places.findIndex(d => !taken.some(o => o.p !== p && !(small && o.w === 14) && Math.abs(o.x - x) < (o.w + w) / 2 + 2 && Math.abs(o.y - y - d) < (o.h + h) / 2 + 1));
    const shown = free >= 0 || p.first;
    p.e.classList.toggle('waiting', !shown);
    p.e.classList.toggle('under', free === 1);
    if (shown) taken.push({ x, y: y + places[Math.max(0, free)], w, h });
  }
}
function clear() {
  for (const p of pins) p.marker.remove();
  pins = []; lines = []; box = null;
  map.getSource('ways').setData({ type: 'FeatureCollection', features: [] });
}

function fit() {
  if (!box) return;
  // The map lies under the texts and keeps its size: Safari may leave it blank after a change.
  const head = $('map').querySelector('header').offsetHeight, foot = $('map').querySelector('footer').offsetHeight;
  $('map').style.setProperty('--foot', foot + 'px');
  const wide = Math.min(90, $('map-box').clientWidth / 5);
  map.fitBounds(box, { padding: { top: head + 70, bottom: foot + 50, left: wide, right: wide }, maxZoom: view.zoom ?? 17.8, animate: false });
  tidy();
}

function heading() {
  $('map-title').textContent = view.title;
  $('map-sub').textContent = view.sub ?? '';
  $('map-back').hidden = !view.back;
  $('map-steps').replaceChildren();
  $('map-out').hidden = true;
  $('map-go').hidden = !view.go;
  if (view.go) $('map-go').href = '#/s/' + encodeURIComponent(view.go);
}

function position(p) {
  me = { lat: p.coords.latitude, lon: p.coords.longitude };
  if (!map) return;
  if (!dot) { const e = document.createElement('div'); e.className = 'me-dot'; dot = new L.Marker({ element: e }); }
  dot.setLngLat([me.lon, me.lat]).addTo(map);
}
/** Follows the phone while the map is open. */
function watch() {
  return new Promise((ok, no) => {
    if (watching != null && me) return ok();
    if (watching != null) navigator.geolocation.clearWatch(watching);
    watching = navigator.geolocation.watchPosition(p => { position(p); ok(); }, e => { watching = null; no(e); }, { enableHighAccuracy: true, timeout: 12000, maximumAge: 15000 });
  });
}
function unwatch() {
  if (watching != null) navigator.geolocation.clearWatch(watching);
  watching = null;
}

const words = s => s.name ?? t(`w_${s.kind}${s.kind === 'lift' ? '' : s.up ? '_up' : '_down'}`);

function apple(lat, lon) {
  $('map-out').hidden = false;
  $('map-out').href = `https://maps.apple.com/?daddr=${lat},${lon}&dirflg=w`;
}

/** A way on foot. from and to are places as the server knows them, or "me". */
async function walk(v) {
  if (v.from === 'me') {
    $('map-sub').textContent = t('locating');
    try { await watch(); } catch (e) { if (view === v) $('map-sub').textContent = t(e.code === 1 ? 'locationDenied' : 'locationFailed'); return; }
    if (view !== v) return;
  }
  const goal = v.pins?.[0];
  if (v.from === 'me' && goal) {
    // From another town, only the place itself is of interest.
    const far = new L.LngLat(me.lon, me.lat).distanceTo(new L.LngLat(goal.lon, goal.lat));
    if (far > 5000) { $('map-sub').textContent = [v.note, t('farAway', { n: Math.round(far / 1000) })].filter(Boolean).join(' '); return; }
  }
  const from = v.from === 'me' ? `g:${me.lat.toFixed(4)},${me.lon.toFixed(4)}` : v.from;
  $('map-sub').textContent = t('loading');
  let r;
  try { r = await api('/walk?' + new URLSearchParams({ from, to: v.to })); } catch { if (view === v) $('map-sub').textContent = t('mapFailed'); return; }
  if (view !== v) return;
  const a = [r.from.lat, r.from.lon], b = [r.to.lat, r.to.lon], near = new L.LngLat(a[1], a[0]).distanceTo(new L.LngLat(b[1], b[0])) < 6;
  const known = r.points?.length > 1;
  clear();
  if (!near) line(known ? r.points : [a, b], BLUE, !known);
  if (!near && v.from !== 'me') pin({ lat: a[0], lon: a[1], text: v.fromText, cls: 'start' });
  pin({ lat: b[0], lon: b[1], text: v.toText, cls: 'end' });
  $('map-sub').textContent = near ? t('samePlace') : known ? `${Math.max(1, Math.round(r.secs / 60))} min · ${r.meters < 1000 ? r.meters + ' m' : (r.meters / 1000).toFixed(1) + ' km'}` : t('wayUnknown');
  $('map-steps').replaceChildren(...(r.steps ?? []).slice(0, 8).map(s => { const li = document.createElement('li'); li.textContent = words(s); return li; }));
  if (v.note) $('map-sub').textContent = `${v.note} ${$('map-sub').textContent}`;
  apple(...b);
  fit();
}

/** Shows a view: { title, sub, lines, pins, from, to, fromText, toText, back }. It may be given as a promise. */
export async function open(what, tools) {
  ({ api } = tools);
  const turn = view = await Promise.resolve(what);
  heading();
  if (!$('map').open) $('map').showModal();
  $('map').classList.toggle('bare', !view.to && !view.list);
  if (!map) $('map-sub').textContent = t('loading');
  try { await load(view.here ?? view.pins?.[0] ?? me); } catch (e) { console.warn(e); $('map-sub').textContent = t('mapFailed'); return; }
  if (view !== turn) return;
  $('map-sub').textContent = view.sub ?? '';
  clear();
  if (view.here) { if (watching == null) me = view.here; grow(view.here.lat, view.here.lon); }
  if (me) position({ coords: { latitude: me.lat, longitude: me.lon } });
  if (tools.located && navigator.geolocation) watch().catch(() => {});
  for (const x of view.lines ?? []) line(x.points, x.color, x.dashed);
  for (const p of view.pins ?? []) pin(p);
  // At a large station, a list finds a platform faster than the map.
  if (view.list) $('map-steps').replaceChildren(...view.pins.map(p => { const li = document.createElement('li'), b = document.createElement('button'); b.textContent = p.name ?? p.text; b.addEventListener('click', p.tap); li.append(b); return li; }));
  $('map-steps').classList.toggle('choice', !!view.list);
  if (view.to && view.pins?.length) apple(view.pins[0].lat, view.pins[0].lon);
  fit();
  if (view.to) await walk(view);
}

addEventListener('resize', () => { if (map && view) { map.resize(); fit(); } });
$('map-close').addEventListener('click', () => $('map').close());
$('map-go').addEventListener('click', () => $('map').close());
$('map-back').addEventListener('click', () => view.back());
$('map').addEventListener('close', () => { view = null; unwatch(); });
$('map-me').addEventListener('click', async () => {
  try { await watch(); map.easeTo({ center: [me.lon, me.lat], zoom: Math.max(map.getZoom(), 15.5) }); } catch (e) { $('map-sub').textContent = t(e.code === 1 ? 'locationDenied' : 'locationFailed'); }
});
