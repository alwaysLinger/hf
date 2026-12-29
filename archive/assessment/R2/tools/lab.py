"""Local Linux test runner. Only touches its own temporary DB and server process group."""
from pathlib import Path
import os, signal, sqlite3, subprocess as sp, tempfile, json, time, http.client, socket, contextlib
ROOT=Path(__file__).resolve().parents[1]
RESULTS=ROOT/'results'
TICK=os.sysconf("SC_CLK_TCK")
CPUS=sorted(os.sched_getaffinity(0))
def prefix(cpu):
 return ['taskset','-c',str(cpu)]
def request(base,route,payload=None,timeout=10):
 c=http.client.HTTPConnection(base[7:],timeout=timeout)
 try:
  body=None if payload is None else json.dumps(payload).encode()
  c.request('GET' if payload is None else 'POST',route,body,{'Content-Type':'application/json'})
  r=c.getresponse(); b=r.read()
  try: v=json.loads(b)
  except ValueError: v=b[:240].decode(errors="replace")
  return r.status,v
 finally: c.close()
@contextlib.contextmanager
def server(mode,db,log):
 assert mode in ('php','manual','generated')
 with socket.socket() as sk:
  sk.bind(('127.0.0.1',0));port=sk.getsockname()[1]
 base='http://127.0.0.1:'+str(port)
 env={**os.environ,'MODE':mode,'PORT':str(port),'DB_PATH':str(db),'GOMAXPROCS':'1'}
 cmd=['bash','php/start.sh'] if mode=='php' else ['bin/server']
 with open(log,'a') as f:
  p=sp.Popen(prefix(CPUS[0])+cmd,env=env,cwd=ROOT,stdout=f,stderr=sp.STDOUT,start_new_session=True)
  try:
   for _ in range(250):
    if p.poll() is not None: raise RuntimeError(f'{mode} server exited {p.returncode}: '+Path(log).read_text()[-1200:])
    try:
     if request(base,'/ping',timeout=.4)==(200,{'ok':True}): break
    except (OSError,http.client.HTTPException): pass
    time.sleep(.04)
   else:raise RuntimeError(f'{mode} not ready. '+Path(log).read_text()[-1600:])
   yield base,p
  finally:
   if p.poll() is None:
    p.terminate()
    try:p.wait(timeout=10)
    except sp.TimeoutExpired: pass
   try:os.killpg(p.pid,signal.SIGKILL)
   except ProcessLookupError:pass
   p.wait()
def resources(p):
 tick=rss=pss=0; procs=[]
 for fp in Path('/proc').glob('[0-9]*/stat'):
  try:
   a=fp.read_text().rsplit(')',1)[1].split()
   if int(a[2])!=p.pid:continue
   tick+=int(a[11])+int(a[12]);procs.append(int(fp.parent.name))
   mem=(fp.parent/'smaps_rollup').read_text().splitlines()
   rss+=sum(int(l.split()[1]) for l in mem if l.startswith('Rss:'))
   pss+=sum(int(l.split()[1]) for l in mem if l.startswith('Pss:'))
  except (OSError, ValueError): pass
 if not procs:raise RuntimeError("missing process group")
 return tick,rss,pss,len(procs)
def counts(path):
 with sqlite3.connect(path,timeout=6) as c:
  return c.execute('SELECT (SELECT COUNT(*) FROM leads), (SELECT COUNT(*) FROM outbox WHERE done=0), (SELECT COUNT(*) FROM notifications), (SELECT COUNT(*) FROM outbox WHERE attempts>1)').fetchone()
