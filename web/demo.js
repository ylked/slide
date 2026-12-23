// The demo answers the app's own requests from a few ready-made stops, which are the
// same for everybody. Favorites stay on the phone. The server is never asked for more.

const FRESH = 25000;
const plain = s => s.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase();
const missing = () => Object.assign(new Error('HTTP 404'), { status: 404 });

export function makeDemo(store) {
  const kept = new Map();

  function load(id = '') {
    const old = kept.get(id);
    if (old && Date.now() - old.at < FRESH) return old.req;
    const req = fetch('/api/demo' + (id && '/' + encodeURIComponent(id)), { signal: AbortSignal.timeout(15000) }).then(async res => {
      if (!res.ok) throw Object.assign(new Error('HTTP ' + res.status), { status: res.status });
      return kept.get(id).data = await res.json();
    });
    const entry = { at: Date.now(), req, data: old?.data };
    kept.set(id, entry);
    req.catch(() => { entry.at = 0; });
    return req;
  }

  const left = d => d.est < Date.now() / 1000 - 60;
  const all = s => [...new Map([...s.past, ...s.next].map(d => [d.id, d])).values()].sort((a, b) => a.est - b.est);
  const matching = (s, line, to) => all(s).filter(d => (!line || d.line === line) && (!to || d.to === to));

  /** Only the lines and directions that have a departure to show. */
  function info(s) {
    const lines = s.info.lines.map(l => ({ ...l, heads: l.heads.filter(h => s.next.some(d => d.line === l.line && d.mode === l.mode && d.to === h)) }));
    return { ...s.info, lines: lines.filter(l => l.heads.length) };
  }

  const favs = () => store.get('mine') ?? [{ id: 1, station: '8591988', line: '', to: '' }, { id: 2, station: '8507000', line: '', to: '' }, { id: 3, station: '8503000', line: '', to: '' }];

  async function favorites() {
    const list = await Promise.all(favs().map(async f => {
      const s = await load(f.station);
      const line = s.info.lines.find(l => l.line === f.line);
      const seen = new Set();
      const departures = matching(s, f.line, f.to).filter(d => !left(d) && !seen.has(d.trip) && seen.add(d.trip)).slice(0, 3);
      return { ...f, name: s.info.name, modes: s.info.modes, mode: line?.mode, look: line?.look, departures };
    }));
    return { favorites: list };
  }

  async function findTrip(ref) {
    const known = () => [...kept.values()].find(k => k.data?.trips?.[ref])?.data.trips[ref];
    // Refresh the stop it was opened from; look everywhere only for a shared link.
    const at = [...kept].find(([, k]) => k.data?.trips?.[ref])?.[0];
    if (at) await load(at);
    else for (const s of (await load()).stations) { await load(s.id); if (known()) break; }
    const found = known();
    if (!found) throw missing();
    const { now, ...trip } = found; // as old as the bundle, so not a clock
    return trip;
  }

  return {
    has: id => kept.get('')?.data?.stations.some(s => s.id === id) ?? true,
    async answer(path, { method = 'GET', body } = {}) {
      const url = new URL(path, location.origin);
      const [, kind, id, part] = url.pathname.split('/').map(decodeURIComponent);
      const q = url.searchParams;
      const { feed, stations } = await load();
      if (kind === 'me') return { name: '', feed };
      if (kind === 'follows') return { trips: [], lines: [], quiet: true, pushKey: '' };
      if (kind === 'nearby') return stations;
      if (kind === 'trips') return { ...await findTrip(id), feed };
      if (kind === 'favorites') {
        const list = favs();
        if (method === 'GET') return { ...await favorites(), feed };
        if (method === 'DELETE') store.set('mine', list.filter(f => f.id !== +id));
        if (method === 'PUT') store.set('mine', body.map(x => list.find(f => f.id === x)).filter(Boolean));
        if (method !== 'POST') return null;
        const fav = { id: Date.now(), ...body };
        store.set('mine', [...list, fav]);
        return { id: fav.id };
      }
      if (kind === 'stations' && !id) return stations.filter(s => plain(q.get('q')).split(/[\s,]+/).every(w => plain(s.name).includes(w)));
      if (kind === 'stations') {
        if (!stations.some(s => s.id === id)) throw missing();
        const s = await load(id);
        if (!part) return info(s);
        const list = matching(s, q.get('line'), q.get('to')), limit = +q.get('limit');
        return { departures: q.get('dir') === 'earlier' ? list.filter(left).slice(-limit) : list.filter(d => !left(d)).slice(0, limit), alerts: s.alerts, feed: s.feed };
      }
      return null;
    },
  };
}
