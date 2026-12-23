"""Black-box API, rollback and inter-process handover across the three server arms."""
from lab import *
import argparse
import concurrent.futures as cf
def check(case,expected,actual):
 res[case]=dict(observed=actual,expected=expected,passed=actual==expected)
 if actual!=expected:raise RuntimeError(f'{case}: {actual} != {expected}')
args=argparse.ArgumentParser()
args.add_argument('--modes',default='php,manual,generated')
args.add_argument('--out',type=Path,default=RESULTS/'contracts.json')
opts=args.parse_args(); modes=opts.modes.split(',')
report={'arms':{},'handover':{},'differences':{}}
for mode in modes:
 res=report['arms'][mode]={}
 with tempfile.TemporaryDirectory() as t:
  db=Path(t)/'contract.db'
  with server(mode,db,Path(t)/'app.log') as (base,p):
   def add(tenant='A',i='01',**k):return request(base,'/submit',dict(tenant=tenant,id=i,**k))
   def take():return request(base,'/consume',{})
   check('ping',(200,{'ok':True}),request(base,'/ping'))
   check('empty',(200,{'handled':False}),take())
   check('blank',400,add(' ')[0])
   check('id_bytes',400,add(i='甲'*43)[0])
   check('invalid_fail',400,add(fail='true')[0])
   check('second_write',500,add(fail=True)[0])
   check('rolled_back',(0,0,0,0),counts(db))
   check('create',(200,dict(tenant='A',id='01',created=True)),add())
   check('retry',(200,dict(tenant='A',id='01',created=False)),add())
   check('other_tenant',(200,dict(tenant='B',id='01',created=True)),add('B'))
   check('committed',(2,2,0,0),counts(db))
   check('consume_twice',[(200,{'handled':True})]*2,[take(),take()])
   check('drained',(2,0,2,0),counts(db))
   def sub(j):
    tenant=f't{j%3}';i=f'k{j%8}'
    status,b=add(tenant,i)
    return (status,b.get('tenant')==tenant,b.get('id')==i,b.get('created'))
   with cf.ThreadPoolExecutor(8) as pool:
    a=list(pool.map(sub,range(96)))
    check('echo_isolation',96,sum(1 for st,ok,x,_ in a if st==200 and ok and x))
    check('unique_writes',24,sum(1 for *_,k in a if k))
    b=list(pool.map(lambda _:take(),range(24)))
    check('parallel_consumption',24,b.count((200,{'handled':True})))
   check('final',(26,0,26,0),counts(db))
   # Deliberately probe unspecified edge semantics; preserve the observations, not pass them as identical.
   report['differences'][mode]={
    'ideographic_space_tenant': add('　','edge0')[0],
    'case_keys':request(base,'/submit',{'Tenant':'t','ID':'edge1'})[0],
    'fail_null':add(i='edge2',fail=None)[0],
    'invalid_boolean_error_body': add(i='edge3',fail='true')[1],
    'unknown_field':add(i='edge4',extra=9)[0]}
for sender,receiver in [('php','generated'),('generated','php'),('manual','generated'),('generated','manual')]:
 if sender not in modes or receiver not in modes:continue
 res=report['handover'][sender+'->'+receiver]={}
 with tempfile.TemporaryDirectory() as t:
  db=Path(t)/'handover.db';log=Path(t)/'app.log'
  with server(sender,db,log) as (base,p):
   check('submit',200,request(base,'/submit',{'tenant':'A','id':'7'})[0])
   p.kill();p.wait()
  check('killed_after_commit',(1,1,0,0),counts(db))
  with server(receiver,db,log) as (base,p):
   check('claim_after_restart',(200,{'handled':True}),request(base,'/consume',{}))
   check('duplicate_noop',(200,{'tenant':'A','id':'7','created':False}),request(base,'/submit',{'tenant':'A','id':'7'}))
   check('second_consume',(200,{'handled':False}),request(base,'/consume',{}))
  check('final',(1,0,1,0),counts(db))
report['passed']=sum(v['passed'] for group in ['arms','handover'] for cases in report[group].values() for v in cases.values())
opts.out.write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n')
print(report['passed'],report['differences'])
