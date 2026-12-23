"""Reproducible B/C source edits and fault replay. Run from module root: python3 tools/dx.py."""
import csv, difflib, hashlib, json, os, platform, subprocess, tempfile, time
from pathlib import Path
ROOT = Path(__file__).resolve().parents[1]
OUT = ROOT/'results'
ENV = dict(os.environ, GOMAXPROCS='2', GOFLAGS='-buildvcs=false', GOWORK='off', GOPROXY='off', GOTOOLCHAIN='local')
TASKS = [('method', '接口新增 Preview 后遗漏实现'), ('binding', '改用 Replica 时仍指向 Primary'),
         ('audit', '另一业务方法 Save 未绑定审计'), ('leak', 'Retry 把原接收者传给 dispatch')]
GEN = 'zz_generated.go'
clock = time.perf_counter_ns
def ms(t): return round((clock()-t)/1e6,3)

def fixture(arm, task, state):
    """Independent tasks. Only test expectations and the implementation of Build differ by arm."""
    C = arm=='C'
    after, correct = state!='base', state=='fixed'
    extra = task=='method' and after
    repl = task=='binding' and correct
    leak = task=='leak'
    save_audit = task=='audit' and correct
    def mark(on, text):return '//hf:'+text+'\n' if C and on else ''
    files = {'ports.go':'''package dx
type Store struct{}
type Req struct{ Audit, Calls int }
type Repo interface { Offset() int }
type Service interface {
    Submit(*Req) int
    Save(*Req) int
''' + ('    Preview(*Req) int\n' if extra else '') + ('    Retry(*Req) int\n' if leak else '') + '}\n'}
    files['deps.go']='''package dx
type offset int
func (n offset) Offset() int{return int(n)}
'''+mark(not repl,'provider as=Repo')+'''func Primary(st *Store) offset {return 10}
'''+mark(repl,'provider as=Repo')+'''func Replica(st *Store) offset {return 20}
'''
    files['service.go']='''package dx
type Core struct {repo Repo}
'''+mark(True,'provider')+'''func NewCore(r Repo)*Core{return &Core{repo:r}}
func Audit(r *Req,next func(*Req)int)int{
    r.Audit++
    return next(r)
}
func (c *Core) run(r *Req)int{
    r.Calls++
    return c.repo.Offset()
}
'''+mark(True,'around Audit')+'''func(c *Core) Submit(r *Req)int{return c.run(r)}
'''+mark(save_audit,'around Audit')+'''func(c *Core) Save(r *Req)int{return c.run(r)}
'''
    if extra and correct: files['service.go']+='func(c *Core) Preview(r *Req)int{return c.run(r)}\n'
    if leak:
        files['service.go']+='func dispatch(s Service,r *Req)int{return s.Submit(r)}\n'
        files['service.go']+=mark(correct,'around Audit')+'func(c *Core) Retry(r *Req)int{return '+('c.run(r)' if correct else 'dispatch(c,r)')+'}\n'
    if not C:
        ctor='Replica' if repl else 'Primary'
        files['manual.go']='''package dx
type wrapped struct{ next Service }
func Build(st *Store) Service {return wrapped{next:NewCore('''+ctor+'''(st))}}
func(w wrapped)Submit(r *Req)int{return Audit(r,w.next.Submit)}
func(w wrapped)Save(r *Req)int{return '''+('Audit(r,w.next.Save)' if save_audit else 'w.next.Save(r)')+'}\n'
        if extra: files['manual.go']+='func(w wrapped)Preview(r *Req)int{return w.next.Preview(r)}\n'
        if leak: files['manual.go']+='func(w wrapped)Retry(r *Req)int{return '+('Audit(r,w.next.Retry)' if correct else 'w.next.Retry(r)')+'}\n'
    cases=[('Submit',1),('Save',int(task=='audit' and after))]
    if extra: cases.append(('Preview',0))
    if leak: cases.append(('Retry',1))
    expected=20 if task=='binding' and after else 10
    files['dx_test.go']='''package dx
import "testing"
func TestContract(t *testing.T) {
    s:=Build(&Store{})
    check:=func(name string,f func(*Req)int,a int) {
        r:=&Req{}
        got:=f(r)
        if got!='''+str(expected)+''' || r.Audit!=a || r.Calls!=1 {
            t.Fatalf("%s result=%d audit=%d calls=%d",name,got,r.Audit,r.Calls)
        }
    }
'''+''.join(f'    check("{n}",s.{n},{a})\n' for n,a in cases)+'}\n'
    return files

def call(wd,cmd, cache=None, allow_fail=False):
    t=clock()
    proc=subprocess.run(cmd,cwd=wd,env=ENV if not cache else dict(ENV,GOCACHE=str(cache)),stdout=subprocess.PIPE,
                        stderr=subprocess.STDOUT,text=True,timeout=75)
    dt=ms(t)
    if proc.returncode and not allow_fail:raise RuntimeError(str(cmd)+'\n'+proc.stdout)
    return proc.returncode,dt,proc.stdout

def edits(a,b):
    result={}
    for n in sorted(a.keys()|b.keys()):
        if a.get(n)==b.get(n):continue
        delta=list(difflib.unified_diff(a.get(n,'').splitlines(),b.get(n,'').splitlines(),'a/'+n,'b/'+n,lineterm=''))
        result[n]={'add':sum(l.startswith('+') for l in delta[2:]),'delete':sum(l.startswith('-') for l in delta[2:]),'diff':'\n'.join(delta)}
    return result

def run(wd,hf,arm,task,round_no,order):
    wd.mkdir()
    (wd/'go.mod').write_text('module example.test/dx\n\ngo 1.25.0\n')
    sources={}
    for state in ['base','fault','fixed']:
        files=fixture(arm,task,state)
        for n,s in files.items():(wd/n).write_text(s)
        call(wd,['gofmt','-w',*files.keys()])
        sources[state]={n:(wd/n).read_text() for n in files}
    def install(state):
        for n,s in sources[state].items():(wd/n).write_text(s)
    gen=[str(hf),'-factory','Build']
    test=['go','test','-count=1','.']
    build=['go','build','.']
    C=arm=='C'
    before=''
    install('base')
    # Leak starts at the broken revision. Generate it in the permissive mode.
    if C:
        call(wd,gen)
        before=(wd/GEN).read_text()
    call(wd,build)
    if task!='leak':call(wd,test)
    install('fault')
    start=clock()
    stages=[]
    if C:stages.append(('hfgen -strict',gen+['-strict']))
    stages.extend([('go build',build),('go test',test)])
    for stage,cmd in stages:
        rc,_,diag=call(wd,cmd,allow_fail=True)
        if rc:break
    else:raise RuntimeError('fault not detected')
    detect=ms(start)
    install('fixed')
    generated=''
    gen_ms=0
    if C:
        _,gen_ms,_=call(wd,gen+['-strict'])
        generated=(wd/GEN).read_text()
    call(wd,build)
    call(wd,test)
    elapsed=ms(start)
    if C:
        call(wd,gen+['-strict'])
        assert generated==(wd/GEN).read_text()
        call(wd,gen+['-strict','-check'])
    cache=wd.parent/(wd.name+'-cache')
    assert not cache.exists()
    _,cold,_=call(wd,build,cache)
    _,hot,_=call(wd,build,cache)
    diff=edits(sources['base'],sources['fixed'])
    tests=diff.pop('dx_test.go',None)
    gd=edits({GEN:before},{GEN:generated}) if C else {}
    row=dict(round=round_no,order=order,task=task,arm=arm,files=len(diff),added=sum(x['add'] for x in diff.values()),
             deleted=sum(x['delete'] for x in diff.values()),gen_actions=int(C),repeat_equal='yes' if C else 'n/a',detected_by=stage,
             detect_ms=detect,verify_ms=round(elapsed-detect,3),total_ms=elapsed,generate_ms=gen_ms,empty_cache_build_ms=cold,warm_build_ms=hot)
    return dict(row=row,diagnostic=diag.replace(str(wd),'.').strip(),handwritten=diff,tests=tests,generated=gd,
                generated_sha256=hashlib.sha256(generated.encode()).hexdigest() if C else None,source=sources['fixed'] if round_no==1 else None)

def normalize(rows):
    """Count nonblank deltas again after removing gofmt column alignment."""
    for rec in rows:
        add,delete=0,0
        for f in rec['handwritten'].values():
            lines=f['diff'].splitlines()[2:]
            def selected(prefix):
                return [' '.join(l[1:].split()) for l in lines if l.startswith((prefix," ")) and l[1:].strip()]
            change=list(difflib.ndiff(selected('-'),selected('+')))
            add+=sum(l.startswith('+ ') for l in change)
            delete+=sum(l.startswith('- ') for l in change)
        rec['row'].update(added_nonblank=add,deleted_nonblank=delete)
    return rows

def main():
    rows=[]
    OUT.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='hf2dx-') as tmp:
        tmp=Path(tmp)
        hf=tmp/'hfgen'
        call(ROOT,['go','build','-o',str(hf),'./cmd/hfgen'])
        for idx,(task,_) in enumerate(TASKS):
            for r in range(1,3):
                order='BC' if (r+idx)%2 else 'CB'
                for arm in order:
                    rec=run(tmp/(task+str(r)+arm),hf,arm,task,r,order)
                    rows.append(rec)
                    print(rec['row'],flush=True)
    for a in [x for x in rows if x['row']['round']==1]:
        b=next(x for x in rows if x['row']['task']==a['row']['task'] and x['row']['arm']==a['row']['arm'] and x['row']['round']==2)
        assert a['generated_sha256']==b['generated_sha256'] and a['handwritten']==b['handwritten']
    normalize(rows)
    with (OUT/'dx.csv').open('w',encoding='utf-8-sig',newline='') as f:
        w=csv.DictWriter(f,fieldnames=list(rows[0]['row']));w.writeheader();w.writerows(x['row'] for x in rows)
    metadata=dict(go=call(ROOT,['go','version'])[2].strip(),machine=platform.machine(),GOMAXPROCS=2,
                  cpus=sorted(os.sched_getaffinity(0)) if hasattr(os,'sched_getaffinity') else None,tasks=dict(TASKS))
    (OUT/'dx.json').write_text(json.dumps(dict(metadata=metadata,runs=rows),ensure_ascii=False,indent=2)+'\n')
if __name__=='__main__':main()
