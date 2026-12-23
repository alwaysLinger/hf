"""Isolated, single-change variants. Do not update the base implementations."""
from pathlib import Path
import tempfile,shutil,subprocess as sp,json,re,sys,os
p=Path(__file__).resolve().parent
raw=p/'raw'/'faults'
raw.mkdir(exist_ok=True)
hosts=['std','kit','hyper','gf','kratos','zero','laravel']
cases=['no_provider','unknown_action','duplicate','swapped','no_consumer','wrong_consumer','path_drift']
def change(src,h,k):
    if k=='duplicate':return src.replace('/leads/retry','/leads')
    if k=='path_drift':return src.replace('/leads/retry','/leads/another')
    if k=='swapped':
        return src.replace('/leads/retry','/temp').replace('/leads','/leads/retry').replace('/temp','/leads')
    if h=='hyper':
        if k=='no_provider':return src.replace('var provide =','var unused =')
        if k=='unknown_action':return src.replace('Retry  core.', 'RetryX  core.')
        s=src.replace(',consume','')
        if k=='wrong_consumer':return s.replace('/retry"', '/retry,consume"')
        if k=='no_consumer':return s
    else:
        if k=='no_provider':return src.replace('core.NewService(store, observer)','core.NewService(store)')
        if k=='unknown_action':return src.replace('svc.Retry','svc.RetryX')
        if k=='no_consumer':return src.replace(', Consume: svc.Submit','')
        if k=='wrong_consumer':return src.replace('Consume: svc.Submit','Consume: svc.Retry')
    raise ValueError((h,k))
def execute(d,log,*args):
    r=sp.run(args,cwd=d,stdout=sp.PIPE,stderr=sp.STDOUT,text=True,timeout=300)
    with log.open('a') as f:f.write('$ '+' '.join(args)+'\n'+r.stdout+f'\nexit {r.returncode}\n')
    return r.returncode,r.stdout
def trial(h,k):
    log=raw/(h+'-'+k+'.log');log.write_text('')
    with tempfile.TemporaryDirectory(prefix='probe',dir=p/h) as folder:
        d=Path(folder)
        shutil.copytree(p/h/'v2',d,dirs_exist_ok=True)
        a=d/'adapter.go'
        old=a.read_text();new=change(old,h,k)
        assert old!=new,(h,k)
        a.write_text(new)
        res=dict(host=h,case=k)
        if h=='hyper':
            res['check']=execute(d,log,'go','run','../cmd/bindgen','-check')[0]
            res['stale_test']=execute(d,log,'go','test','-count=1','-timeout=20s','.')[0]
            if execute(d,log,'go','generate','.')[0]:return dict(res,stage='generate')
        if execute(d,log,'go','build','.')[0]:return dict(res,stage='build')
        r,text=execute(d,log,'go','test','-count=1','-timeout=20s','.')
        stage='pass' if not r else 'assert'
        if r and ('panic:' in text or 'FATA' in text or 'duplicat' in text.lower() and '--- FAIL: TestContract/' not in text):stage='startup'
        return dict(res,stage=stage)
if __name__=='__main__':
    results=json.loads((p/"raw"/"faults.json").read_text()) if "--resume" in sys.argv else []
    for h in hosts:
        for k in cases:
            if any(r["host"]==h and r["case"]==k for r in results):continue
            r=trial(h,k);print(r,flush=True);results.append(r)
            (p/'raw'/'faults.json').write_text(json.dumps(results,indent=2)+'\n')
    assert not any(r['stage']=='pass' for r in results)

