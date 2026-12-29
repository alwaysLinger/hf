"""Validate the complete M3 archive's recorded assertions. Standard library only."""
from pathlib import Path
import csv,json,subprocess,sys
base=Path(__file__).resolve().parents[1]
def read(path):return json.loads((base/path).read_text())
def require(ok,where):
 if not ok:raise ValueError(where)
def equal(a,b):return json.dumps(a,sort_keys=True)==json.dumps(b,sort_keys=True)
for ver,root,alt,suffix in [('go1.26.12','primary','evidence',''),('go1.27.0','go127','evidence-go127','go127/')]:
 r=base/'evidence'/root
 subprocess.run([sys.executable,base/'verify/audit.py',r],check=True)
 for engine in ('mysql','tidb'):
  d=r/engine
  require(read(d/'environment.json')['go']==ver,engine)
  require(read(d/'schema-live.json')['m3_phpcopy']['value'].endswith('.000000'),engine)
  require(read(d/'schema-live.json')['m3_gocopy']['value'].endswith('.123456'),engine)
  require('--- PASS: TestLostCommitReply' in (d/'live.log').read_text(),'driver test')
  require('FAIL' not in (d/'live.log').read_text(),'live tests')
 for db,n in [('sqlite',9),('pgsql',14)]:
  a=read(f'dialects/{db}/{alt}/summary.json')
  require(a['matched']==a['total']==n and all(a['checks'].values()),db)
 for path in ['idcheck','dialects/sqlserver','lightdb']:
  require(read(f'{path}/evidence/{suffix}summary.json')['ok'],path)
 sess=read(f'sessioncheck/evidence/{ver}.json')
 require(sess['passed'] and not sess['native']['json_valid'] and sess['native']['ttl_after_ms']==-2,'session')
 require(equal(read(f'ormcheck/{alt}/php.json')['result'],read(f'ormcheck/{alt}/go.json')['result']),'orm')
 print(ver,'supplemental results OK')
checks=list(csv.DictReader((base/'fixtures/sources.csv').open(encoding='utf-8-sig')))
require(sum(r['结果']=='一致' for r in checks)==15,'source snapshots')
print('Recorded checks passed; expected differences retained. No external service accessed.')
