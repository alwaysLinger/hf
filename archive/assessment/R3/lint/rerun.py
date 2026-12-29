"""Local, pinned Go analysis comparison. No writes to the second-round service."""
import csv, hashlib, json, os, platform, re, shutil, subprocess, tempfile
from pathlib import Path

ROOT=Path(__file__).resolve().parent
ENV=dict(os.environ,GOMAXPROCS="2",GOFLAGS="-buildvcs=false",GOWORK="off",GOTOOLCHAIN="local")
def invoke(args,cwd,ok=(0,)):
    r=subprocess.run(args,cwd=cwd,env=ENV,text=True,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,timeout=150)
    out=r.stdout.replace(str(cwd)+os.sep,'').strip()
    if r.returncode not in ok:raise RuntimeError(str(args)+'\n'+out)
    return dict(exit=r.returncode,output=out)

def analyze(wd):
    pkg=wd/'fixture'
    result={}
    for arm,args in [('ruleguard',['./ruleguard','-rules','rules.go','-test=false','./fixture']),
                     ('wide',['./ruleguard','-rules','wider.go','-test=false','./fixture']),
                     ('default',['./hfgen','-dir','fixture']),
                     ('strict',['./hfgen','-dir','fixture','-strict'])]:
        r=invoke(args,wd,(0,3) if arm in ('ruleguard','wide') else (0,1))
        if arm in ('ruleguard','wide') and r['exit']:assert 'Protected: HF00' in r['output'],r
        if arm not in ('ruleguard','wide') and r['exit']:assert 'bypass' in r['output'] or 'strict: raw receiver' in r['output'],r
        result[arm]=r
        (pkg/'zz_generated.go').unlink(missing_ok=True)
    return result

def main():
    sources=['rules.go','wider.go','core.go.in','oracle_test.go.in','cases.json','go.mod','go.sum']+[str(p.relative_to(ROOT)) for p in sorted((ROOT/'testdata').rglob('*.go'))]
    meta=dict(version=invoke(['go','version'],ROOT)['output'],platform=platform.machine(),
              sha256={f:hashlib.sha256((ROOT/f).read_bytes()).hexdigest() for f in sources})
    rows=[]; logs=[]
    invoke(["go","mod","download","github.com/quasilyte/go-ruleguard/dsl"],ROOT)
    with tempfile.TemporaryDirectory(dir=ROOT,prefix='lint-run-') as wd:
        wd=Path(wd);pkg=wd/'fixture';pkg.mkdir()
        invoke(['go','build','-mod=readonly','-o',str(wd/'ruleguard'),'github.com/quasilyte/go-ruleguard/cmd/ruleguard'],ROOT)
        invoke(['go','build','-mod=readonly','-o',str(wd/'hfgen'),'./testdata/hfgen'],ROOT)
        meta['tools']=invoke(['go','version','-m','./ruleguard','./hfgen'],wd)['output']
        for n in ('go.mod','go.sum','rules.go','wider.go'):shutil.copyfile(ROOT/n,wd/n)
        # Exact original failure in the real second-round fixture.
        file=pkg/'dispatch.go'
        shutil.copyfile(ROOT/'testdata/indirect/dispatch.go',file)
        meta['original_probe']=analyze(wd)
        assert [meta['original_probe'][n]['exit'] for n in ('ruleguard','default','strict')]==[3,0,1]
        shutil.copyfile(ROOT/'oracle_test.go.in',pkg/'oracle_test.go')
        cases=json.loads((ROOT/'cases.json').read_text())
        for name,expected,body in cases:
            file.write_text((ROOT/'core.go.in').read_text().replace('BODY',body))
            invoke(['gofmt','-w',str(file)],wd)
            obs=invoke(['go','test','-count=1','-v','./fixture'],wd)
            audit=int(re.search(r'result=7 executions=1 audit=(\d+)',obs['output'])[1])
            assert audit==expected,(name,audit)
            results=analyze(wd)
            logs.append(dict(name=name,body=body,service=file.read_text(),oracle=obs,analyzers=results))
            row=dict(name=name,audit=audit,body=body)
            for arm,run in results.items():
                row[arm]=('TP' if not audit else 'FP') if run['exit'] else ('FN' if not audit else 'TN')
            rows.append(row)
            print(name,audit,row['ruleguard'],row['wide'],row['default'],row['strict'],flush=True)
    def summarize(sample):return {arm:{v:sum(r[arm]==v for r in sample) for v in ['TP','FN','FP','TN']} for arm in results}
    summary=summarize(rows)
    print('All 16:',summary,'Additional safe control:',rows[-1])
    (ROOT/'evidence.json').write_text(json.dumps(dict(meta=meta,summary=summary,summary_initial_15=summarize(rows[:15]),runs=logs),indent=2,ensure_ascii=False)+'\n')
    with (ROOT/'comparison.csv').open('w',encoding='utf-8-sig',newline='') as f:
        w=csv.DictWriter(f,fieldnames=list(rows[0]));w.writeheader();w.writerows(rows)
if __name__=='__main__':main()
