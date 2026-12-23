"""Start with the unmodified official archive. All builds run in an isolated temporary copy."""
from pathlib import Path
import argparse,csv,hashlib,json,os,re,subprocess,shutil,tarfile,tempfile,time,sys
from s1 import variants as v
ROOT=Path(__file__).resolve().parent
def sha(data):return hashlib.sha256(data).hexdigest()
def local():
 e={k:os.environ[k] for k in ('PATH','HOME','GOCACHE','GOMODCACHE','GOPATH','GOROOT','TMPDIR','CGO_ENABLED') if k in os.environ}
 e.update(GOWORK='off',GOPROXY='off',GOENV='off',GOMAXPROCS='2',GOMEMLIMIT='850MiB',GOTOOLCHAIN='go1.26.12',GOFLAGS='-mod=readonly -buildvcs=false -p=1')
 return e
def expand(arch,d):
 assert sha(arch.read_bytes())==v.ARCHIVE, 'wrong archive'
 with tarfile.open(arch) as f:f.extractall(d,filter='data')
 src=d/'new-api-1.0.0-rc.53'
 assert sha((src/v.TARGET).read_bytes())==v.SOURCE and sha((src/'model/channel_priority_test.go').read_bytes())==v.SUITE
 return src
def run(src,d,out,which):
 dbfile=src/v.TARGET
 raw=dbfile.read_bytes()
 test=src/'model/g0_s1_test.go'
 watcher=src/'model/g0_watch_test.go'
 env=local()
 def execute(key,cmd,cwd=src,watch=False):
  start=time.monotonic()
  p=subprocess.run(cmd,env={**env,'G0_OBSERVE':str(int(watch))},cwd=cwd,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True,timeout=480)
  txt=p.stdout.replace(str(d),'<temp>').replace(str(Path.home()),'<home>').replace(str(ROOT),'<kit>')
  (out/(key+'.log')).write_text(txt)
  return p.returncode,txt,round(time.monotonic()-start,3)
 def assert_base(label):
  rc,txt,sec=execute(label,['go','test','-count=1','-timeout=20s','-v','-run',v.BASE,'./model'])
  assert rc==0 and 'PASS: TestChannelPriorityDatabaseMatrix/sqlite' in txt,(label,txt[-800:])
  return sec
 info={'go':subprocess.check_output(['go','version'],env=env,text=True).strip(),'original':sha(raw),'before_s':assert_base('baseline')}
 watcher.write_text((ROOT/'tools/watch.go.in').read_text().replace('REPLACEPKG','model'))
 start='result, err := ReorderChannelPriority(move)'
 oracle=(ROOT/'s1/g0_s1_test.go').read_text()
 assert oracle.count(start)==1
 test.write_text(oracle.replace('import (','import (\n    "os"',1).replace(start,'if os.Getenv("G0_OBSERVE")=="1" { g0Watch(t, db, "channels", "abilities") }\n            '+start))
 rows=[]
 for c in v.CASES:
  key,truth,fam,note,*_=c
  if which and key not in which:continue
  data=v.variant(raw,c);dbfile.write_bytes(data)
  rc,txt,bt=execute(key+'.compile',['go','test','-c','-vet=off','-o',str(d/'s1.test'),'./model'])
  assert not rc,(key,txt[-700:])
  def call(label,expr,watch=False,repeat=1,timeout=10):
   return execute(key+'.'+label,[str(d/'s1.test'),'-test.v',f'-test.run={expr}',f'-test.timeout={timeout}s',f'-test.count={repeat}'],src/'model',watch)
  r,b,st=call('official',v.BASE,timeout=5)
  base='timeout' if 'test timed out after' in b else 'failed' if r else 'pass'
  assert 'TestChannelPriorityDatabaseMatrix/sqlite' in b and (base=='pass' or 'FAIL' in b or base=='timeout')
  def observe(label,watch):
   r,a,at=call(label,v.ORACLE,watch,3)
   rec=[json.loads(x[7:]) for x in a.splitlines() if x.startswith('G0JSON ')]
   assert len(rec)==15 and r in [0,1] and ('test timed out' not in a),(key,a[-1300:])
   assert rec[:5]==rec[5:10]==rec[10:],('inconsistent runs',key)
   assert all(x['pass'] is True for x in rec)==(r==0)
   return rec[:5],re.findall('G0WATCH (.*)',a),at
  a,_,ot=observe('oracle',False); o,w,wt=observe('watch',True)
  assert a==o and not _ and len(w)>0,(key,'watch interference or no observation')
  failures=','.join(x['case'] for x in a if x['pass']==False)
  bad=sum(x.endswith('tx=false') for x in w)
  row=dict(id=key,truth=truth,family=fam,note=note,upstream=base,upstream_sync_errors=b.count('failed to bump sync topic channels'),blackbox='failed' if failures else 'pass',differences=failures,watch='alert' if bad else 'clean',write_events=len(w),outside_events=bad,build_s=bt,base_s=st,oracle_3_s=ot,watch_3_s=wt,sha=sha(data))
  print(key,base,failures,bad,len(w),bt,flush=True)
  rows.append(row)
  (out/'cases.json').write_text(json.dumps(rows,ensure_ascii=False,indent=2))
 dbfile.write_bytes(raw);test.unlink();watcher.unlink()
 info.update(restored=sha(dbfile.read_bytes()),after_s=assert_base('uninstall'),test_files_removed=not test.exists() and not watcher.exists())
 (out/'recovery.json').write_text(json.dumps(info,indent=2))
if __name__=='__main__':
 p=argparse.ArgumentParser()
 p.add_argument('archive',type=Path);p.add_argument('out',type=Path);p.add_argument('--only',nargs='*')
 args=p.parse_args();o=args.out.resolve();o.mkdir(parents=True,exist_ok=False)
 with tempfile.TemporaryDirectory() as d:
  d=Path(d);run(expand(args.archive,d),d,o,args.only)

