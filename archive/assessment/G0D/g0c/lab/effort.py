"""Compare frozen handoffs, separate manual input from produced changes."""
from pathlib import Path
import csv,difflib,json,os,subprocess as sp,shutil,tempfile,time,statistics,sys
root=Path(__file__).resolve().parents[1]
os.chdir(root)
snap=root/'lab/ai/snapshots'
raw=root/'lab/raw'
def cleaned(f):
    if not f.is_file():return []
    s=sp.check_output(['gofmt',str(f)],text=True) if f.suffix=='.go' else f.read_text()
    return [x for x in s.splitlines() if x.strip() and (not x.strip().startswith('//') or x.strip().startswith('//go:'))]
def diff(a,b):
    ops=list(difflib.ndiff(a,b))
    return [sum(x.startswith(prefix) for x in ops) for prefix in ['+ ','- ']]
def measures():
    rows=[]
    for mode in ('manual','kit'):
        route='routes.go' if mode=='manual' else 'routes.txt'
        for phase in (1,2,3):
            a,b=[snap/f'v{n}'/mode for n in (phase-1,phase)]
            if phase==3:a,b=[root/'lab/ai/repair'/state/mode for state in ('_input','fixed')]
            fr=['rules.go',route,'zz_routes.go']
            d=[diff(cleaned(a/x),cleaned(b/x))for x in fr]
            if phase==3 and any((a/f.name).read_bytes()!=f.read_bytes() for f in b.iterdir() if f.name!='rules.go'):raise ValueError('non-rule change during repair')
            counts=[sum(d[j][i] for j in (0,1)) for i in [0,1]]
            rows.append([mode,phase,*d[0],*d[1],*counts,sum(counts),*d[2],len(cleaned(b/'rules.go')),len(cleaned(b/route)),len(cleaned(b/fr[2]))])
    with (raw/'effort.csv').open('w',encoding='utf-8-sig',newline='') as f:
        w=csv.writer(f)
        w.writerow('版本 任务序号 规则增 规则删 注册增 注册删 手写增 手写删 手写改动合计 派生增 派生删 规则现有 注册现有 派生现有'.split())
        w.writerows(rows)
    print(rows)
    totals={}
    for name,paths in [('engine',list(Path('engine').glob('*.go'))),('domain',list(Path('domain').glob('*.go'))),('generator',[*Path('cmd/hgc').glob('*.go'),*Path('scaffold').glob('*.go')])]:
        totals[name]=sum(len(cleaned(f)) for f in paths if not f.name.endswith('_test.go'))
    totals['extra_guard_per_kit']=len(cleaned(root/'app/kit/routes_test.go'))
    (raw/'shared.json').write_text(json.dumps(totals,indent=2)+'\n')
def machine():
    data=[]
    def run(*args):
        start=time.perf_counter_ns()
        p=sp.run(args,text=True,stdout=sp.PIPE,stderr=sp.STDOUT)
        elapsed=round((time.perf_counter_ns()-start)/1e6,2)
        if p.returncode!=0:raise RuntimeError((args,p.stdout))
        return elapsed,p.stdout
    with tempfile.TemporaryDirectory(prefix='.loop-',dir=root) as tmp:
        d=Path(tmp).relative_to(root)
        hgc=d/'hgc'
        run('go','build','-o',hgc,'./cmd/hgc')
        for turn in range(7):
            for mode in (['manual','kit'] if turn%2==1 else ['kit','manual']):
                path=d/mode
                if path.exists():shutil.rmtree(path)
                elapsed,_=run(hgc,'new',path,mode)
                if {f.name:f.read_bytes()for f in path.iterdir() if f.name!='GUIDE.md'}!={f.name:f.read_bytes()for f in (snap/'v0'/mode).iterdir() if f.name!='GUIDE.md'}:raise ValueError('starter drift')
                if turn:data.append(dict(turn=turn,mode=mode,phase='new',total=elapsed))
                for phase in [1,2]:
                    draft=snap/f'v{phase}'/mode
                    for f in ('rules.go','routes.go' if mode=='manual' else 'routes.txt','behavior_test.go'):shutil.copyfile(draft/f,path/f)
                    start=time.perf_counter_ns()
                    gen=0
                    if mode=='kit':gen=run(hgc,'gen',path)[0]
                    test,output=run('go','test','-count=1','-v','./'+str(path))
                    total=round((time.perf_counter_ns()-start)/1e6,2)
                    if output.count('--- PASS: TestBehavior/')!=phase*10:raise ValueError(output)
                    if turn:data.append(dict(turn=turn,mode=mode,phase='v'+str(phase),gen=gen,test=test,total=total))
            print('pair',turn,flush=True)
    med={}
    for phase in ('new','v1','v2'):
        values={m:[r['total']for r in data if r['phase']==phase and r['mode']==m]for m in ['manual','kit']}
        paired=[round(b-a,2)for a,b in zip(values['manual'],values['kit'])]
        med[phase]={m:round(statistics.median(x),2)for m,x in values.items()}
        med[phase].update(paired_ms=paired,delta_median_ms=round(statistics.median(paired),2))
    print(med)
    (raw/'machine.json').write_text(json.dumps(dict(unit='ms',medians=med,observations=data),indent=2)+'\n')
if __name__=='__main__':
    measures()
    if '--time' in sys.argv:machine()
