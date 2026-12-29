"""Capture the unmodified PHP service over HTTP with two private SQLite databases."""
import argparse
import json
import os
import shutil
import socket
import sqlite3
import subprocess
import time
from contextlib import closing, contextmanager
from http.client import HTTPConnection
from pathlib import Path
from tempfile import TemporaryDirectory

SRC = Path(__file__).resolve().parent
HOST = '127.0.0.1'


def exact(label, got, want):
    # Python treats True == 1. Compare serialized JSON so that this would fail.
    if json.dumps(got, sort_keys=True) != json.dumps(want, sort_keys=True):
        raise AssertionError(f'{label}: received {got!r}, expected {want!r}')


def encode(obj):
    return json.dumps(obj, ensure_ascii=False, separators=(',', ':'))


def submit(name, tenant, key, created=True, **fields):
    pair = {'tenant': tenant, 'id': key}
    return name, encode({**pair, **fields}), 200, {**pair, 'created': created}


def invalid(name, obj):
    return name, encode(obj), 400, {'error': 'invalid'}


# Expected responses are fixed before executing PHP. The output uses actual responses.
CASES = [
    submit('first', 'shop', 'X', fail=False),
    submit('duplicate', 'shop', 'X', created=False),
    submit('duplicate-skips-second-write', 'shop', 'X', created=False, fail=True),
    submit('other-tenant', 'other', 'X'),
    submit('case-tenant', 'Shop', 'X'),
    submit('case-id', 'shop', 'x'),
    submit('leading-space', ' shop', 'X'),
    submit('trailing-space', 'shop', 'X '),
    submit('unicode', '租户甲', '单号🍵'),
    submit('zero-strings', '0', '0'),
    submit('null-fail', 'shop', 'null', fail=None),
    submit('ignored-field', 'shop', 'extra', metadata=['extra']),
    submit('nonbreaking-space', '\u00a0', 'X'),
    submit('form-feed', 'shop', '\f'),
    submit('128-bytes', 'x' * 128, '🍵' * 32),
    ('rollback', '{"tenant":"shop","id":"retry","fail":true}', 500, {'error': 'write failed'}),
    submit('retry-after-rollback', 'shop', 'retry'),
    ('rollback-without-retry', '{"tenant":"shop","id":"gone","fail":true}', 500, {'error': 'write failed'}),
    invalid('empty', {'tenant': 'shop', 'id': ''}),
    invalid('ascii-blank', {'tenant': ' \t\r\n', 'id': 'X'}),
    invalid('vertical-tab', {'tenant': 'shop', 'id': '\v'}),
    invalid('nul', {'tenant': '\0', 'id': 'X'}),
    invalid('129-byte-tenant', {'tenant': 'x' * 129, 'id': 'X'}),
    invalid('129-byte-id', {'tenant': 'shop', 'id': '🍵' * 32 + 'x'}),
    invalid('missing-id', {'tenant': 'shop'}),
    invalid('field-case', {'Tenant': 'shop', 'id': 'X'}),
    invalid('null-tenant', {'tenant': None, 'id': 'X'}),
    invalid('number-id', {'tenant': 'shop', 'id': 1}),
    invalid('list-tenant', {'tenant': ['shop'], 'id': 'X'}),
    invalid('object-id', {'tenant': 'shop', 'id': {'id': 'X'}}),
    invalid('bool-id', {'tenant': 'shop', 'id': False}),
    invalid('string-fail', {'tenant': 'shop', 'id': 'X', 'fail': 'true'}),
    invalid('number-fail', {'tenant': 'shop', 'id': 'X', 'fail': 1}),
    invalid('array-body', []),
    invalid('missing-tenant', {'id': 'X'}),
    invalid('null-id', {'tenant': 'shop', 'id': None}),
]
MALFORMED = [
    ('truncated-json', '{"tenant":'),
    ('trailing-object', '{"tenant":"shop","id":"tail"}{}'),
]
SEED = [
    submit('first', 't1', '1'),
    submit('other-tenant', 't2', '1'),
    submit('second', 't1', '2'),
    submit('unicode', '租户甲', '订单-42'),
    submit('third', 't3', '3'),
]


def verify_install(home):
    root = home / 'root'
    if not (home / 'bin/php').is_file() or not (root / 'vendor/autoload.php').is_file():
        raise RuntimeError(f'Install first with bash setup.sh (HYPERF_PHP_HOME={home})')
    files = ['composer.json', 'composer.lock', 'initialize.php', 'app/**/*.php',
             'config/**/*.php', 'sql/*.sql']
    for glob in files:
        for path in SRC.glob(glob):
            installed = root / (path.name if path.suffix == '.sql' else path.relative_to(SRC))
            if path.read_bytes() != installed.read_bytes():
                raise RuntimeError(f'Installed file differs from fixture: {installed}')
    version = subprocess.check_output([
        str(home / 'bin/php'), '-r',
        """echo json_encode(['php'=>PHP_VERSION,'swoole'=>SWOOLE_VERSION,
        'pdo_sqlite'=>(new PDO('sqlite::memory:'))->query('select sqlite_version()')->fetchColumn()]);"""
    ])
    return json.loads(version)


def request(port, method, path, body='', mime='application/json'):
    with closing(HTTPConnection(HOST, port, timeout=10)) as conn:
        conn.request(method, path, body.encode('utf-8'), {'Content-Type': 'application/json'})
        response = conn.getresponse()
        raw = response.read().decode('utf-8')
        content_type = response.getheader('Content-Type', '')
        exact('content-type', content_type.split(';')[0], mime)
        return response.status, raw, content_type


@contextmanager
def service(home, run):
    # Copy only the entry point so BASE_PATH, runtime cache and PID file are private.
    root = run / 'root'
    (root / 'bin').mkdir(parents=True)
    (root / 'runtime').mkdir()
    shutil.copyfile(home / 'root/bin/hyperf.php', root / 'bin/hyperf.php')
    (run / 'bin').symlink_to(home / 'bin')
    for name in ('vendor', 'config', 'app', 'composer.lock', 'composer.json',
                 'initialize.php', 'queries.sql', 'schema.sql'):
        (root / name).symlink_to(home / 'root' / name)
    with socket.socket() as sock:
        sock.bind((HOST, 0))
        port = sock.getsockname()[1]
    env = dict(os.environ, HYPERF_PHP_HOME=str(run), PORT=str(port),
               DB_PATH=str(run / 'test.sqlite'), SCAN_CACHEABLE='false')
    log = run / 'service.log'
    pid = root / 'runtime/hyperf.pid'
    with log.open('w') as stream:
        proc = subprocess.Popen(['bash', str(SRC / 'start.sh')], env=env,
                                stdout=stream, stderr=subprocess.STDOUT)
        try:
            for _ in range(200):
                if proc.poll() is not None:
                    raise RuntimeError(log.read_text())
                if (pid.is_file() and pid.read_text().strip() == str(proc.pid)
                        and f'listening at {HOST}:{port}' in log.read_text()):
                    status, raw, _ = request(port, 'GET', '/ping')
                    exact('ping', [status, json.loads(raw)], [200, {'ok': True}])
                    break
                time.sleep(0.1)
            else:
                raise RuntimeError('Startup timeout: ' + log.read_text())
            yield port
            if proc.poll() is not None:
                raise RuntimeError('Early service exit: ' + log.read_text())
        finally:
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(5)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()
                    raise RuntimeError('Hyperf required forced shutdown')


def inspect(db, state, label):
    # Compare sorted lists, not just counts. A leaked rollback or wrong tenant fails here.
    with closing(sqlite3.connect(db.as_uri() + '?mode=ro', uri=True)) as con:
        con.execute('BEGIN')
        exact('journal mode', con.execute('PRAGMA journal_mode').fetchone()[0], 'wal')
        exact('foreign keys', con.execute('PRAGMA foreign_key_check').fetchall(), [])
        rows = {}
        for table in ('leads', 'outbox', 'notifications'):
            columns = 'tenant,id,done,version,lease_us,attempts' if table == 'outbox' else 'tenant,id'
            rows[table] = con.execute(f'SELECT {columns} FROM {table} ORDER BY tenant,id').fetchall()
    keys = sorted(state)
    exact(label + ' leads', rows['leads'], keys)
    exact(label + ' outbox', rows['outbox'],
          [(*k, int(state[k]), 1, 0, int(state[k])) for k in keys])
    exact(label + ' notifications', rows['notifications'], [k for k in keys if state[k]])
    return rows


def capture(home, dst, cases, drain):
    state, replay, trace, non_json = {}, [], [], []
    with TemporaryDirectory(dir=dst, prefix='.hyperf-') as tmp:
        run = Path(tmp)
        db = run / 'test.sqlite'
        with service(home, run) as port:
            inspect(db, {}, 'initial')

            def post(label, path, body, code, expected):
                status, raw, content_type = request(port, 'POST', path, body)
                observed = json.loads(raw)
                exact(label, [status, observed], [code, expected])
                replay.append(dict(path=path, body=body, status=status, response=observed))
                if expected.get('created'):
                    state[(expected['tenant'], expected['id'])] = False
                if expected.get('handled'):
                    key = next(k for k in state if not state[k])
                    state[key] = True
                rows = inspect(db, state, label)
                trace.append(dict(case=label, path=path, body=body, status=status,
                                  content_type=content_type, raw=raw,
                                  counts={t: len(items) for t, items in rows.items()},
                                  pending=sum(1 for r in rows['outbox'] if not r[2])))

            for name, body, code, expected in cases:
                post(name, '/submit', body, code, expected)
            for i in range(len(state) if drain else 2):
                post(f'consume-{i+1}', '/consume', '', 200, {'handled': True})
            if drain:
                post('empty', '/consume', '', 200, {'handled': False})
                # Hyperf rejects these two requests before the controller returns JSON.
                for label, body in MALFORMED:
                    status, raw, content_type = request(port, 'POST', '/submit', body, 'text/html')
                    exact(label, [status, raw], [400, 'Invalid JSON data in request body: Syntax error'])
                    inspect(db, state, label)
                    non_json.append(dict(case=label, path='/submit', body=body, status=status,
                                         content_type=content_type, raw=raw))
        # Export only after wait() has confirmed that the original writer exited.
        rows = inspect(db, state, 'stopped')
        exported = [dict(tenant=t, id=i, done=bool(done)) for t, i, done, *_ in rows['outbox']]
        return replay, exported, dict(requests=trace, non_json=non_json, tables_after_stop=rows)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--out', type=Path, required=True)
    dst = parser.parse_args().out.resolve()
    dst.mkdir(parents=True, exist_ok=True)
    home = Path(os.environ.get('HYPERF_PHP_HOME', '/tmp/hfphp-app')).resolve()
    runtime = verify_install(home)
    replay, final, baseline = capture(home, dst, CASES, True)
    _, snapshot, offline = capture(home, dst, SEED, False)
    stats = dict(submits=len(CASES), consumes=len(replay) - len(CASES),
                 final_done=sum(r['done'] for r in final),
                 snapshot_done=sum(r['done'] for r in snapshot),
                 snapshot_pending=sum(not r['done'] for r in snapshot))
    exact('summary', stats, dict(submits=36, consumes=15, final_done=14,
                                 snapshot_done=2, snapshot_pending=3))
    audit = dict(runtime=runtime, summary=stats, baseline=baseline, offline=offline)
    for name, payload in [('replay', replay), ('final', final), ('snapshot', snapshot), ('raw', audit)]:
        (dst / (name + '.json')).write_text(
            json.dumps(payload, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    print(encode(stats))


if __name__ == '__main__':
    main()
