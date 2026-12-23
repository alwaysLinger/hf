#!/usr/bin/env bash
# Unpack pinned binaries in a new private directory. No system package install.
set -euo pipefail
umask 077
manifest=$(cd "$(dirname "$0")"; pwd)/packages.sha256
if [[ $# -lt 1 || $# -gt 2 || ( $# -eq 2 && "$2" != --tidb ) ]];then
    echo 'usage: bash setup.sh NEW_LAB_DIR [--tidb]' >&2
    exit 2
fi
[[ $(uname -m) == x86_64 && $(uname -s) == Linux && $(id -u) -ne 0 ]] || { echo 'Use a non-root account under Debian 13 x86-64.' >&2;exit 2; }
for tool in curl sha256sum python3 dpkg-deb tar;do command -v "$tool" >/dev/null; done
mkdir -m 700 -- "$1"
cd "$1"
mkdir pkg base
python3 - "$manifest" "${2:-}" <<'PY'
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
import subprocess as sh,sys
def fetch(line):
    h,u=line.split()
    if not (len(h)==64 and u.startswith('https://')):raise ValueError('Bad manifest')
    f='pkg/'+u.rsplit('/',1)[-1]
    sh.run(['curl','-fsSL','--max-time','300','--retry','3','--proto','=https','-o',f,u],check=True)
    sh.run(['sha256sum','--check','-'],input=(h+'  '+f+'\n').encode(),check=True)
    return f
parts=[line for line in Path(sys.argv[1]).read_text().splitlines() if line.endswith('.deb') or sys.argv[2]=='--tidb']
with ThreadPoolExecutor(4) as pool:
    for f in pool.map(fetch,parts):
        if f.endswith('.deb'):
            sh.run(['dpkg-deb','-x',f,'base'],check=True)
        else:
            sh.run(['tar','-xzf',f,'tidb-server'],check=True)
PY
export LD_LIBRARY_PATH="$PWD/base/usr/lib/x86_64-linux-gnu"
base/usr/sbin/mysqld --version
base/usr/bin/redis-server --version
if [[ -x ./tidb-server ]];then ./tidb-server -V;fi
touch .m3-root
