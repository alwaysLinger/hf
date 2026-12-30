"""Recompute the annotation inventories from four fixed, verified source archives."""
import argparse
import csv
from hashlib import sha256
import json
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
DATA = ROOT / "internal/acceptance/testdata/annotations"
# Labels refer to these commits only, never follow a moving branch or installed dependency.
SOURCES = {
    'tag': ('111f4122bbd2551726df980a01c040e88bdb4d09', '5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33'),
    'master': ('9b65aa498d8de81c1cda812338b1c60ab4164e41', 'ca42cd8fcea13e1f46175a6fe0091ac44f3d9182cb34f1cb0987b9dcf260646e'),
    'swagger4': ('7df10e8ec47db07c031db317a25bef962b4e5de1', 'f57c2e4d406da78877f1709312ad8d6dd8b505d95057a5146e41ea036486dc86'),
    'swagger6': ('cbd9d7b5d3d6cd83239ecddde103052842a2ccfb', '8cb1862b3cb188b1c1a2e45ccecc0fe17c5709d1ed3c6bc790cfe316f0ac8d4c'),
}


def require(value, message):
    if not value:
        raise SystemExit(message)


def extract(path, key, work):
    commit, digest = SOURCES[key]
    require(sha256(path.read_bytes()).hexdigest() == digest, f'{key}: archive checksum mismatch')
    with tarfile.open(path) as archive:
        require(archive.pax_headers.get('comment') == commit, f'{key}: wrong commit')
        require(all(m.isfile() or m.isdir() for m in archive), 'unexpected non-regular entry')
        archive.extractall(work / key, filter='data')
    top, = (work / key).iterdir()
    print(key, commit, digest, flush=True)
    return top


def files(root):
    return {str(p.relative_to(root)): sha256(p.read_bytes()).digest()
            for p in root.rglob('*') if p.is_file()}


def run(opts, work):
    home = Path(os.environ['HYPERF_PHP_HOME'])
    php = home / 'bin/php'
    lock = ROOT / 'archive/m2/verify/php-runtime/composer.lock'
    require(sha256(lock.read_bytes()).hexdigest() == '32f953eb50398ba16673a5846527442f906805b4dd7aa705a14d2a39e1785947'
            and lock.read_bytes() == (home / 'root/composer.lock').read_bytes(), 'unreviewed PHP lock')
    roots = {}
    for key, (commit, _) in SOURCES.items():
        if opts.archives:
            path = opts.archives / (key + '.tgz')
        elif key == 'tag':
            path = home / 'hyperf.tar.gz'
        else:
            path = work / (key + '.tgz')
            repo = 'hyperf/hyperf' if key == 'master' else 'zircote/swagger-php'
            subprocess.run(['curl', '-fsSL', '--retry', '3', '--max-time', '180', '-o', path,
                            f'https://codeload.github.com/{repo}/tar.gz/{commit}'], check=True)
        roots[key] = extract(path, key, work)
    tag, master = roots['tag'], roots['master']
    with (DATA.parent / 'components/inventory.csv').open() as f:
        expected = {r['name'] for r in csv.DictReader(f)}
    with (DATA / 'matrix.csv').open() as f:
        for row in csv.DictReader(f):
            source = row['php_source'].split('/blob/' + SOURCES['tag'][0] + '/')[1].split('#')[0]
            require((tag / source).is_file(), f'missing PHP package source: {source}')
    for tree in (tag, master):
        require({p.parent.name for p in tree.glob('src/*/composer.json')} == expected, 'package set changed')
    left, right = files(tag), files(master)
    changes = sorted(k for k in left.keys() | right.keys() if left.get(k) != right.get(k))
    require(changes == ['.github/workflows/test-components.yml', '.github/workflows/test.yml',
                        '.travis/swoole.install.sh', 'src/watcher/collector-reload.php'], f'review changes: {changes}')
    print(f'{len(left)} files per tree. Changed files:', *changes, flush=True)
    flag = ['--write'] if opts.write else []
    subprocess.run([php, HERE / 'scan-annotations.php', tag, master, *flag], check=True)
    subprocess.run([php, HERE / 'swagger-defaults.php', roots['swagger4'], roots['swagger6'], *flag], check=True)
    # The exact tree comparison above proves these inputs identical across both pins.
    sites = subprocess.check_output([php, HERE / 'annotation-references.php', tag], text=True)
    rows = [json.loads(line) for line in sites.splitlines()]
    for table in ('declarations', 'aspects', 'swagger-defaults'):
        with (DATA / (table + '.csv')).open() as f:
            for row in csv.DictReader(f):
                for field in ('source', 'constructor', 'registration'):
                    raw = row.get(field, '')
                    if '#L' not in raw:
                        continue
                    src, n = raw.split('#L')
                    base = roots['swagger' + row['version'][0]] if table == 'swagger-defaults' else tag
                    require(0 < int(n) <= len((base / src).read_bytes().splitlines()), f'unknown location {raw}')
    with (work / 'references.csv').open('w', newline='') as f:
        w = csv.writer(f, lineterminator='\n')
        w.writerow(('package', 'kind', 'owner', 'symbol', 'source'))
        w.writerows(rows)
    output = DATA / 'references.csv'
    actual = (work / output.name).read_bytes()
    if opts.write:
        output.write_bytes(actual)
    require(output.read_bytes() == actual, 'review resolved references.csv')
    print(len(rows), 'resolved sites, both revisions')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--archives', type=Path, help='local directory with tag, master, swagger4, swagger6 .tgz files')
    parser.add_argument('--write', action='store_true', help='refresh source tables after pin review')
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as directory:
        run(args, Path(directory))
