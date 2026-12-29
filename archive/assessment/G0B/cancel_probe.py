"""Focus on a pre-canceled stdlib test request, not a live wire disconnect."""
from pathlib import Path
import subprocess as sp,tempfile,shutil,json,os
p=Path(__file__).resolve().parent
counts={}
for variant in ['original','adapted']:
 for proto in [1,2]:
    with tempfile.TemporaryDirectory(dir=p/'laravel',prefix='cancel') as tmp:
        dst=Path(tmp)
        src=(p/'initial/laravel/v2.go.txt') if variant=='original' else p/'laravel/v2/adapter.go'
        shutil.copy(src,dst/'adapter.go')
        test=(p/'common/check/check.go').read_text().replace('package check','package adapter',1)
        if proto==2:test=test.replace('req.Header.Set','req.Proto = "HTTP/2.0"; req.ProtoMajor=2; req.ProtoMinor=0; req.Header.Set',1)
        test+='\nfunc TestContract(t *testing.T){Run(t, New, 2)}\n'
        (dst/'cancel_test.go').write_text(test)
        r=sp.run(['go','test','-count=20','-v','-run=TestContract/canceled$','.'],cwd=dst,env=dict(os.environ,GOMAXPROCS='1'),text=True,stdout=sp.PIPE,stderr=sp.STDOUT)
        log=r.stdout
        name=variant+'-proto'+str(proto)
        (p/'raw'/('cancel-'+name+'.log')).write_text(log)
        a=log.count('--- PASS: TestContract/canceled')
        b=log.count('status 200 want 504')
        assert a+b==20,(a,b,log[:400])
        counts[name]=dict(pass_504_no_write=a,unexpected_200=b)
print(counts)
(p/'raw/cancel.json').write_text(json.dumps(counts,indent=2)+'\n')
