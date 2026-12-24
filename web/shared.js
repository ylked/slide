// Behind a shared link there is a single answer: its rides, with live times. The pages ask
// for parts of it as they would ask the server. A ride is known by its place in the list.

const FRESH = 10000;

export function makeShared(token) {
  let at = 0, req = null;
  function load() {
    if (req && Date.now() - at < FRESH) return req;
    at = Date.now();
    const mine = req = fetch('/api/shared/' + encodeURIComponent(token), { signal: AbortSignal.timeout(15000) }).then(async res => {
      if (!res.ok) throw Object.assign(new Error('HTTP ' + res.status), { status: res.status });
      const data = await res.json();
      document.documentElement.classList.toggle('single', data.legs.length === 1);
      return data;
    });
    mine.catch(() => { if (req === mine) req = null; });
    return mine;
  }
  return {
    has: () => false,
    async answer(path) {
      const [, kind, id] = path.split('/');
      if (kind === 'follows') return { trips: [], journeys: [], lines: [], quiet: true, pushKey: '' };
      if (!['me', 'shared', 'trips'].includes(kind)) return null;
      const { legs, feed } = await load();
      if (kind === 'me') return { name: '', feed };
      if (kind === 'shared') return { legs, feed };
      if (!legs[id]) throw Object.assign(new Error('HTTP 404'), { status: 404 });
      const { now, ...trip } = legs[id].trip; // as old as the answer, so not a clock
      return { ...trip, feed };
    },
  };
}
