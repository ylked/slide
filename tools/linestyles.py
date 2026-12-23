"""Builds linestyles.csv: official line colours, matched to timetable routes.

  python3 tools/linestyles.py line-colors-CH.csv osm.json routes.tsv > linestyles.csv

line-colors-CH.csv  github.com/Traewelling/line-colors (CC0), preferred
osm.json            Overpass: Swiss type=route relations with ref and colour, "out tags bb" (ODbL)
routes.tsv          route_id, agency_id, agency, mode, line, departures, minlat, minlon, maxlat, maxlon

Rows are "route,<id without year>,…" and, when all routes agree, "line,<agency>|<line>,…",
which still works when ids change with a new timetable year.
"""
import collections, csv, json, re, sys

base = lambda i: re.sub(r'-j\d+-\d+$', '', i)
squash = lambda s: s.replace(' ', '').upper()
MODES = {'bus': 'bus', 'trolleybus': 'bus', 'tram': 'tram', 'light_rail': 'train', 'train': 'train', 'subway': 'metro', 'funicular': 'cable', 'ferry': 'boat'}
NAMES = {'red': '#ff0000', 'blue': '#0000ff', 'green': '#008000', 'yellow': '#ffff00', 'orange': '#ffa500', 'black': '#000000', 'white': '#ffffff', 'purple': '#800080', 'brown': '#a52a2a', 'grey': '#808080', 'gray': '#808080', 'pink': '#ffc0cb'}
AGENCY = {'3849': '849', '15300': '153'}  # renamed since the list was made


def colour(c):
    c = NAMES.get((c or '').strip().lower(), (c or '').strip().lower())
    if re.fullmatch('#[0-9a-f]{3}', c):
        c = '#' + ''.join(x * 2 for x in c[1:])
    return c if re.fullmatch('#[0-9a-f]{6}', c) else None


def lum(c):
    v = [int(c[i:i + 2], 16) / 255 for i in (1, 3, 5)]
    v = [x / 12.92 if x <= .04045 else ((x + .055) / 1.055) ** 2.4 for x in v]
    return .2126 * v[0] + .7152 * v[1] + .0722 * v[2]


def text_on(bg, wanted=None):
    ratio = lambda a, b: (max(lum(a), lum(b)) + .05) / (min(lum(a), lum(b)) + .05)
    if wanted and ratio(bg, wanted) >= 3:
        return wanted
    return '#ffffff' if ratio(bg, '#ffffff') >= 3.2 else '#000000'


def overlap(a, b):
    h, w = min(a[2], b[2]) - max(a[0], b[0]), min(a[3], b[3]) - max(a[1], b[1])
    if h <= 0 or w <= 0:
        return 0
    size = lambda r: max(r[2] - r[0], .002) * max(r[3] - r[1], .002)
    return h * w / (size(a) + size(b) - h * w)


listed = {}
for r in csv.DictReader(open(sys.argv[1])):
    a = AGENCY.get(r['GTFSAgencyID'], r['GTFSAgencyID'])
    bg = colour(r['backgroundColor'])
    if bg:
        shape = {'pill': 'pill', 'hexagon': 'hexagon', 'rectangle': 'rect'}.get(r['shape'], '')
        listed[a, squash(r['lineName'])] = (bg, text_on(bg, colour(r['textColor'])), shape)

by_id, by_ref = {}, collections.defaultdict(list)
for x in json.load(open(sys.argv[2]))['elements']:
    t, b = x['tags'], x.get('bounds')
    bg = colour(t['colour'].split(';')[0])
    if not bg or not b or t['route'] not in MODES:
        continue
    item = ((b['minlat'], b['minlon'], b['maxlat'], b['maxlon']), (bg, text_on(bg, colour(t.get('colour:text') or t.get('text_colour'))), ''))
    ref = squash(t['ref'])
    for i in re.split('[; ]+', t.get('gtfs:route_id', '')):
        if i:
            by_id[base(i), ref] = item
    by_ref[MODES[t['route']], ref].append(item)

out, agree, stats = {}, collections.defaultdict(collections.Counter), collections.Counter()
for l in open(sys.argv[3], encoding='utf-8'):
    rid, agency, _, mode, line, n, *box = l.rstrip('\n').split('\t')
    n, box, ref = int(n), tuple(map(float, box)), squash(line)
    if re.fullmatch(r'RL\d+', ref):
        ref = ref[1:]  # Léman Express, signed as L1 to L6
    style, how = listed.get((agency, ref)), 'list'
    if not style:
        hit = by_id.get((base(rid), ref))
        if hit and overlap(box, hit[0]) > .1:
            style, how = hit[1], 'osm id'
    if not style:
        best = max(((overlap(box, b), s) for b, s in by_ref[mode, ref]), default=(0, None), key=lambda x: x[0])
        if best[0] > .5:
            style, how = best[1], 'osm area'
    stats[mode, how if style else 'none'] += n
    if style:
        out[base(rid)] = style
        agree[agency, line][style] += n
    else:
        agree[agency, line][None] += 0
w = csv.writer(sys.stdout, lineterminator='\n')
for k, s in sorted(out.items()):
    w.writerow(['route', k, *s])
for (a, line), c in sorted(agree.items()):
    real = [s for s in c if s]
    if len(real) == 1:
        w.writerow(['line', a + '|' + line, *real[0]])
for m in sorted({m for m, _ in stats}):
    tot = sum(v for (x, _), v in stats.items() if x == m)
    print(m, {h: f'{100 * v / tot:.0f}%' for (x, h), v in stats.items() if x == m}, file=sys.stderr)
