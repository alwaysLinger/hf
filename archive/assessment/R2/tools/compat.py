"""Preserve the original server. Apply an experimental PHP input adapter only to an isolated copy."""
from lab import *
import shutil, argparse, difflib
ap=argparse.ArgumentParser()
ap.add_argument('--out',type=Path,required=True)
out=ap.parse_args().out.resolve()
out.mkdir(exist_ok=True,parents=True)
cases=[
 ('standard',{'tenant':'A','id':'1'}),('blank',{'tenant':' ','id':'2'}),
 ('wide_space',{'tenant':'　','id':'3'}),('capital_keys',{'Tenant':'A','ID':'4'}),
 ('nul',{'tenant':'\0','id':'5'}),('form_feed',{'tenant':'\f','id':'6'}),
 ('null',{'tenant':'A','id':'7','fail':None}),('fail_type',{'tenant':'A','id':'8','fail':'true'}),
 ('unknown',{'tenant':'A','id':'9','extra':1}),('constraint',{'tenant':'A','id':'10','fail':True}),
 ('case_override',{'tenant':'A','Tenant':'B','id':'11'}),('byte_limit',{'tenant':'A','id':'甲'*43}),
 ('mixed',{'tenant':'A','id':'13','Fail':True})]
def probe(mode):
 with tempfile.TemporaryDirectory() as t:
  with server(mode,Path(t)/'db',Path(t)/'log') as (base,p):
   observations={k:request(base,'/submit',v) for k,v in cases}
   observations['committed_before_consumption']=counts(Path(t)/'db')
   with sqlite3.connect(Path(t)/'db') as conn:
    observations['lead_keys']=conn.execute('SELECT tenant,id FROM leads ORDER BY id,tenant').fetchall()
    observations['outbox_keys']=conn.execute('SELECT tenant,id FROM outbox ORDER BY id,tenant').fetchall()
   return observations
report={'cases':dict(cases),'original':{mode:probe(mode) for mode in ['php','manual','generated']}}
ref=report['original']['php']
def diff(x):return [k for k,v in ref.items() if x[k]!=v]
report['original_diff']=diff(report['original']['manual'])
assert report['original']['manual']==report['original']['generated']
with tempfile.TemporaryDirectory() as td:
 p=Path(td)
 for f in ['go.mod','go.sum']:shutil.copy(ROOT/f,p/f)
 for d in ['lead','cmd/server']:shutil.copytree(ROOT/d,p/d)
 (p/'bin').mkdir()
 changes=[]
 for f in ['lead/core.go','cmd/server/main.go']:
  path=p/f;old=path.read_text()
  if f.startswith('lead'):
   new=old.replace('strings.TrimSpace(in.Tenant)',r'strings.Trim(in.Tenant, " \t\n\r\x00\x0b")').replace('strings.TrimSpace(in.ID)',r'strings.Trim(in.ID, " \t\n\r\x00\x0b")')
  else:
   new=old.replace('if err := json.Unmarshal(r.GetBody(), &in); err != nil {','''var fields map[string]json.RawMessage
  if json.Unmarshal(r.GetBody(), &fields) != nil ||
     json.Unmarshal(fields["tenant"], &in.Tenant) != nil ||
     json.Unmarshal(fields["id"], &in.ID) != nil ||
     (fields["fail"] != nil && json.Unmarshal(fields["fail"], &in.Fail) != nil) {''').replace('500, "write"','500, "write failed"').replace('500, "consume"','500, "consume failed"')
  assert old!=new
  path.write_text(new);sp.run(['gofmt','-w',str(path)],check=True)
  changes.extend(difflib.unified_diff(old.splitlines(True),path.read_text().splitlines(True),'a/'+f,'b/'+f))
 (out/'php-input-adapter.patch').write_text(''.join(changes))
 sp.run(['go','build','-o','bin/server','./cmd/server'],cwd=p,check=True)
 # Change only this Python process's working root for serving the isolated binaries.
 import lab
 lab.ROOT=p
 report['after']={mode:probe(mode) for mode in ['manual','generated']}
 for obs in report['after'].values():assert diff(obs)==[],diff(obs)
report['after_diff']=[]
(out/'compat.json').write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n')
print('original',report['original_diff'],'after',report['after_diff'])
