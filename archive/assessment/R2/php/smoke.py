"""Exercise the installed Hyperf HTTP application against an isolated SQLite database."""
from pathlib import Path
from tempfile import TemporaryDirectory
from http.client import HTTPConnection
import json
import os
import socket
import sqlite3
import subprocess
import time

src = Path(__file__).resolve().parent
checks = {}


def check(name, observed, expected):
    checks[name] = {'observed': observed, 'expected': expected,
                    'passed': json.dumps(observed, sort_keys=True) == json.dumps(expected, sort_keys=True)}


def request(method, path, body=None):
    conn = HTTPConnection('127.0.0.1', port, timeout=10)
    try:
        conn.request(method, path, None if body is None else json.dumps(body),
                     {'Content-Type': 'application/json'})
        resp = conn.getresponse()
        data = resp.read()
        if 'application/json' in resp.getheader('Content-Type', '') and data:
            data = json.loads(data)
        else:
            data = data.decode()
        return [resp.status, data]
    finally:
        conn.close()


with TemporaryDirectory(prefix='hfphp-smoke-') as tmp:
    db_path = str(Path(tmp) / 'test.sqlite')
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        port = sock.getsockname()[1]
    with (Path(tmp) / 'server.log').open('w+') as log:
        proc = subprocess.Popen(['bash', str(src / 'start.sh')], env={**os.environ, 'PORT': str(port),
                                'DB_PATH': db_path}, stdout=log, stderr=subprocess.STDOUT)
        try:
            for attempt in range(150):
                if proc.poll() is not None:
                    log.seek(0)
                    raise RuntimeError(log.read())
                try:
                    ping = request('GET', '/ping')
                    break
                except ConnectionRefusedError:
                    time.sleep(0.1)
            else:
                raise RuntimeError('Hyperf did not start in 15 s')
            check('ping', ping, [200, {'ok': True}])
            check('head', request('HEAD', '/ping'), [200, ''])
            check('unknown_path', request('GET', '/missing')[0], 404)
            check('wrong_method', request('GET', '/submit')[0], 405)
            check('invalid', request('POST', '/submit', {'tenant': ' ', 'id': '1'})[0], 400)
            for name, tenant, created in [('create', 't1', True), ('duplicate', 't1', False), ('other_tenant', 't2', True)]:
                body = {'tenant': tenant, 'id': '1'}
                check(name, request('POST', '/submit', body), [200, {**body, 'created': created}])
            check('forced_check_failure', request('POST', '/submit', {'tenant': 't1', 'id': '2', 'fail': True})[0], 500)
            for n, state in enumerate([True, True, False]):
                check('consume_' + str(n + 1), request('POST', '/consume'), [200, {'handled': state}])
            db = sqlite3.connect(db_path)
            try:
                check('journal_mode', db.execute('PRAGMA journal_mode').fetchone()[0], 'wal')
                for table in ('leads', 'outbox', 'notifications'):
                    rows = db.execute(f'SELECT tenant,id FROM {table} ORDER BY tenant,id').fetchall()
                    check(table, [list(row) for row in rows], [['t1','1'],['t2','1']])
                check('pending', db.execute('SELECT count(*) FROM outbox WHERE done=0').fetchone()[0], 0)
            finally:
                db.close()
        finally:
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(5)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()

passed = sum(x['passed'] for x in checks.values())
print(json.dumps({'checks': checks, 'passed': passed, 'total': len(checks)}, indent=2))
raise SystemExit(0 if passed == len(checks) == 17 else 1)
