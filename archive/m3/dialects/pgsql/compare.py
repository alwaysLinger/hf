"""Check individual typed observations against a common oracle and each other."""
import json
import pathlib
import sys

out = pathlib.Path(sys.argv[1])
def read(name):
    return json.loads((out / (name + '.json')).read_text())
def same(left, right):
    return json.dumps(left, sort_keys=True) == json.dumps(right, sort_keys=True)

first = {'id': 1, 'title': "订购 O'Neil", 'note': None, 'price': '12345678901234.5600',
         'kind': 'object', 'local_time': '2026-12-23 17:02:03.123456+00'}
rows = [dict(first, note='outer'), dict(first, id=3)]
expected = {
    'returning': 1,
    'utc': [first],
    'shanghai': [dict(first, local_time='2026-12-24 01:02:03.123456+08')],
    'isolation': 'read committed',
    'uncommitted': ['outer', None],
    'nested': 'inner',
    'after_savepoint': 'outer',
    'other_after_commit': 'outer',
    'rolled_back_id': 2,
    'rows_after_rollback': 1,
    'next_id': 3,
    'final': rows,
}
php, go = read('php'), read('go')
checks = {key: same(php['cases'][key], value) and same(go['cases'][key], value)
          for key, value in expected.items()}
for key in ('go-to-php', 'php-to-go'):
    checks[key] = same(read(key), rows)
summary = {'hyperf_database': php['hyperf_database'], 'php': php['php'], 'go': go['go'],
           'postgres': php['postgres'], 'matched': sum(checks.values()),
           'total': len(checks), 'checks': checks}
(out / 'summary.json').write_text(json.dumps(summary, indent=2) + '\n')
print(json.dumps(summary))
if (not all(checks.values()) or php['hyperf_database'] != '3.2.9'
        or go['postgres'] != php['postgres']
        or php['connector_sha256'] != 'b1c407340e245564f32735ca8e3f5aa236e0cda7105ab01361a8f239a1f123a8'):
    raise SystemExit('PostgreSQL differential or baseline check failed')
