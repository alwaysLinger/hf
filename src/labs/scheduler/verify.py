"""Controlled pause of our own timer worker while its lab-only Redis lease expires."""
from contextlib import contextmanager
from pathlib import Path
import json,os,secrets,select,signal,subprocess as sp,sys,time
if not __debug__:raise ValueError('assertions required')
go=[str(Path(sys.argv[1]).resolve())]
php=[os.environ["HYPERF_PHP_HOME"]+"/bin/php","-d","swoole.use_shortname=Off","-d","display_errors=stderr","reference.php"]
out=Path(sys.argv[2]).resolve()
out.mkdir()
def save(n,v):(out/(n+".json")).write_text(json.dumps(v,ensure_ascii=False,indent=2)+"\n")
def parse():
 a=json.loads(sp.check_output(php+['parse'],timeout=10))
 b=json.loads(sp.check_output(go+['parse'],timeout=10))
 save("php",a);save("go",b)
 d=[k for k,v in a.items() if b['native'][k]!=v]
 assert set(d)=={"only_monthday","only_weekday","list_reverse_duplicate"},d
 assert a==b['compatible']
 assert a['fall_early']==['2026-11-01T01:30:00-04:00'] and a['fall_late']==['2026-11-01T01:30:00-05:00']
 return dict(total=len(a),matched_native=len(a)-len(d),differences=d,matched_adapted=len(a))
@contextmanager
def process(cmd):
 p=sp.Popen(cmd,stdin=sp.PIPE,stdout=sp.PIPE,stderr=sp.PIPE,text=True)
 def get(msg=None):
  if msg:p.stdin.write(msg+'\n');p.stdin.flush()
  if not select.select([p.stdout],[],[],8)[0]:raise TimeoutError(cmd)
  raw=p.stdout.readline()
  if not raw:raise RuntimeError(cmd,p.stderr.read())
  return json.loads(raw)
 try:yield p,get
 finally:
  if p.poll() is None:p.kill()
  p.wait(timeout=5)
  err=p.stderr.read()
  if err:raise RuntimeError(err[-1700:])
def lease(side):
 tag='m4lab-'+secrets.token_hex(10)
 with process(php+['lease',tag] if side=='php' else go+['lease',tag,'2000']) as (a,talk):
  x=talk();assert x['acquired']
  a.send_signal(signal.SIGSTOP)
  pid,status=os.waitpid(a.pid,os.WUNTRACED)
  assert pid==a.pid and os.WIFSTOPPED(status)
  key=x['key']
  other=go+['lease',key,'15000']
  denied=json.loads(sp.check_output(other,input=b'',timeout=4))
  assert not denied['acquired']
  time.sleep(2.25)
  with process(other) as (b,talk2):
   assert talk2()['acquired']
   before=talk2('check')
   assert before=={'same_owner':True,'exists':True}
   a.send_signal(signal.SIGCONT)
   renewed=talk('renew') if side=='go' else None
   result=talk('release')
   assert a.wait(timeout=6)==0
   remaining=talk2('check')
   refresh=talk2('renew')
   release=talk2('release')
   assert b.wait(timeout=6)==0
   assert result['exists']==(side=='go') and remaining['same_owner']==(side=='go')
   assert not release['exists'] and refresh['renewed']==(side=='go') and release['released']==(side=='go')
   if side=='go':assert not renewed['renewed'] and not result['released']
   return dict(first_acquired=True,competitor_denied=True,suspended='SIGSTOP',lease_ms=2000,pause_ms=2250,new_holder=before,old_refresh=renewed,old_release=result,after_old_release=remaining,new_refresh=refresh,new_release=release)
summary=parse()
for case in ['php','go']:
 x=lease(case)
 summary[case+'_old_preserved_successor']=x['after_old_release']['same_owner']
 save('lease-'+case,x)
save('summary',summary)
print(json.dumps(summary))
