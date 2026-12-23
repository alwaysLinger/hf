#!/usr/bin/env bash
set -euo pipefail
cd "${1:?usage: bash stop.sh LAB_DIR}"
[[ -f .m3-root ]] || exit 2
python3 - <<'PY'
import os,pathlib,signal,time
p=pathlib.Path
for name,binary in [('redis','base/usr/bin/redis-server'),('mysqld','base/usr/sbin/mysqld'),('tidb','tidb-server')]:
    target=p(name+'.pid')
    if not target.exists():continue
    n=int(target.read_text().strip())
    path=p('/proc')/str(n)
    if n<2 or not path.exists():continue
    prog=path/'exe'
    if not prog.exists():continue
    if not prog.samefile(binary) or (path/'cwd').resolve() not in [p.cwd(),p.cwd()/'mysql']:
        raise SystemExit('Refuse to stop other process '+str(n))
    fd=os.pidfd_open(n)
    signal.pidfd_send_signal(fd,signal.SIGTERM)
    import select
    if not select.select([fd],[],[],20)[0]:
        raise SystemExit('Timeout stopping '+name)
    os.close(fd)
    print(name,'stopped')
PY
