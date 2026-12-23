"""Fail on either unexpected behavior or mismatched scalar types."""
import json
import pathlib
import sys

out = pathlib.Path(sys.argv[1])
def read(name):
    return json.loads((out / (name + '.json')).read_text())
def same(left, right):
    return json.dumps(left, sort_keys=True) == json.dumps(right, sort_keys=True)

first = {'id': 1, 'title': "订购 O'Neil", 'note': None}
rows = [first, {'id': 2, 'title': 'second', 'note': ''}]
expected = {
    'memory_tables': [1, 0],
    'missing_refused': True,
    'during_ddl': [4, 2],
    'after_ddl': [3, 1],
    'other_reads': [first],
    'busy_code': 5,
    'after_retry': rows,
}
php, go = read('php'), read('go')
checks = {key: same(php['cases'][key], value) and same(go['cases'][key], value)
          for key, value in expected.items()}
for key in ('go-to-php', 'php-to-go'):
    checks[key] = same(read(key), rows)
summary = {'hyperf': php['hyperf'], 'php': php['php'], 'go': go['go'],
           'php_sqlite': php['sqlite'], 'go_sqlite': go['sqlite'],
           'go_default_created_missing': go.get('default_created_missing'),
           'matched': sum(checks.values()), 'total': len(checks), 'checks': checks}
(out / 'summary.json').write_text(json.dumps(summary, indent=2) + '\n')
print(json.dumps(summary))
if not all(checks.values()) or php['hyperf'] != '3.2.9' or go.get('default_created_missing') is not True:
    raise SystemExit('SQLite differential check failed')
