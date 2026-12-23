"""Downloads SBB's timetable logos and public transport pictograms, unmodified.

  python3 tools/fetchlogos.py routes.tsv

Usage terms: https://digital.sbb.ch/en/foundation/brand/copyrights (Swiss public
transport projects, unmodified, non-commercial).
"""
import json, re, sys, urllib.request
from pathlib import Path

get = lambda u: urllib.request.urlopen(urllib.request.Request(u, headers={'User-Agent': 'logo-fetch/1.0'}), timeout=30).read()
known = {i['name'] for i in json.loads(get('https://icons.app.sbb.ch/icons/index.json'))['icons']}
web = Path(__file__).parent.parent / 'web'
lines = {l.split('\t')[4] for l in open(sys.argv[1], encoding='utf-8') if l.split('\t')[3] in ('train', 'bus')}
got = []
for line in sorted(lines):
    m = re.fullmatch(r'(IC|IR|RE|PE|EC|ICE|TGV|NJ|EN|RJX|RJ|BEX|GEX|VAE|S|SN|R)\s?(\d*)', line)
    if m and (name := '-'.join(filter(None, m.groups())).lower()) in known:
        svg = get(f'https://icons.app.sbb.ch/icons/{name}.svg')
        assert svg.lstrip().startswith(b'<svg') and b'<script' not in svg.lower()
        (web / 'logos' / f'{name}.svg').write_bytes(svg)
        got.append(name)
print(len(got), 'logos:', *got)
for mode, name in dict(train='Zug_r', tram='Tram_r', bus='Bus_r', boat='Schiff_r', cable='Luftseilbahn_r', metro='Metro_r_fr').items():
    svg = get(f'https://raw.githubusercontent.com/sbb-design-systems/picto-library/master/pictos/svg-digital/{name}.svg')
    assert b'<svg' in svg and b'<script' not in svg.lower()
    (web / 'modes' / f'{mode}.svg').write_bytes(svg)
