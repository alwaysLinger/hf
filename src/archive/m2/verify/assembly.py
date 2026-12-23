"""Exercise the published hf surface from a fresh module. No network required."""
import argparse, hashlib, http.client, json, os, shutil, signal, subprocess, tempfile, selectors
from pathlib import Path
from host import ROOT, PHP_FLAGS, AUTOLOAD
def check(condition,msg):
    if not condition: raise ValueError(msg)
def save(path,data):
    path.write_text(json.dumps(data,ensure_ascii=False,indent=2)+"\n")
def typed(o):return json.dumps(o,sort_keys=True,allow_nan=False)
def run(args,wd=ROOT,fail=False):
    p=subprocess.run(args,cwd=wd,capture_output=True,text=True,timeout=180)
    check((p.returncode!=0)==fail and 'DATA RACE' not in p.stderr,
        ' '.join(map(str,args))+' '+p.stdout[-2000:]+' '+p.stderr[-2000:])
    return p.stderr.strip() if fail else p.stdout.strip()

def digest(files,base):
    return {str(f.relative_to(base)):hashlib.sha256(f.read_bytes()).hexdigest() for f in sorted(files)}
def generated(app):
    return digest([*app.rglob('zz_hyperf*.gen.go'),app/'wired/manifest.json'],app)
def php_compare(out,wd,offline):
    reference=ROOT/'evidence/primary/assembly'
    before=digest([f for folder in ['bootphp','weaving'] for f in (ROOT/folder).rglob('*') if f.is_file() and (f.suffix in {'.php','.lock'} or f.name=='composer.json')],ROOT)
    if offline:check(before==json.loads((reference/'php-inputs.json').read_text()),'changed fixture')
    save(out/'php-inputs.json',before)
    def php(path,filename):
        raw=(reference/filename).read_text() if offline else run(PHP_FLAGS+[path,AUTOLOAD])
        data=json.loads(raw); save(out/filename,data);return data
    a=php('weaving/probe.php','weave-php.json')
    b=json.loads(run(['go','run','./weaving/cmd/probe']))
    save(out/'weave-go.json',b)
    check(len(a)==16 and len({r['case'] for r in a})==16 and typed(a)==typed(b),'weaving mismatch')
    src=ROOT/'weaving/example/target.go'
    code=src.read_text()
    check(code.count('return t.Step(ctx, c)')==1,'weave mutation point')
    mod=wd/'bypass.go'
    mod.write_text(code.replace('return t.Step(ctx, c)','return t.step(ctx, c)'))
    overlay=wd/'overlay.json'
    save(overlay,{'Replace':{str(src):str(mod)}})
    bad=json.loads(run(['go','run','-overlay='+str(overlay),'./weaving/cmd/probe']))
    check([r['case'] for r in a]==[r['case'] for r in bad],'mutation dropped cases')
    changes=[v['case'] for v,w in zip(a,bad) if typed(v)!=typed(w)]
    check(len(changes)==4 and all('_self_' in name for name in changes),'bypass detection')
    save(out/'weave-bypass.json',dict(changed=changes,raw=bad))
    boot=php('bootphp/probe.php','boot-php.json')
    go=wd/'boot.go'
    shutil.copyfile(ROOT/'verify/boot.go.tmpl',go)
    actual=json.loads(run(['go','run',go],wd/'shop'))
    save(out/'boot-go.json',actual)
    check(typed(boot)==typed(actual)==typed(dict(shop={'prefix':'order','region':'cn'},boot=1,before=0,after=1,same=True)),'boot mismatch')
    print('boot, AOP and bypass validated',flush=True)

def live(temp,shop,out):
    app=temp/'shop-bin'
    run(['go','build','-race','-o',app,'.'],shop)
    cli=json.loads(run([app,'order','42'],shop))
    expected=dict(id="42",label="order-cn-42",steps=['policy.before','log.before','body','audit','state','receipt','log.after','policy.after'])
    check(cli==expected,'unexpected CLI flow')
    check('unknown command' in run([app,'absent'],shop,True),'unknown command')
    p=subprocess.Popen([app,'serve','127.0.0.1:0'],cwd=shop,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
    try:
        with selectors.DefaultSelector() as sel:
            sel.register(p.stdout,selectors.EVENT_READ)
            check(sel.select(10),'start timeout')
        addr=p.stdout.readline().strip()
        check(addr.startswith('LISTEN 127.0.0.1:'),addr)
        rows={}
        for key,code in [('42',200),('0',422),('43',200)]:
            conn=http.client.HTTPConnection(addr.split()[1],timeout=5)
            conn.request('GET','/orders/'+key,headers={'Connection':'close'})
            r=conn.getresponse()
            body=r.read().decode()
            conn.close()
            check(r.status==code,'unexpected HTTP status')
            if code==200:
                value=json.loads(body)
                check(value==dict(expected,id=key,label='order-cn-'+key),'unexpected order data')
            else:
                value=body
                check(body=='invalid order','unexpected error body')
            rows[key]=dict(status=code,body=value)
        p.send_signal(signal.SIGTERM)
        _,err=p.communicate(timeout=12)
        check(p.returncode==0 and 'DATA RACE' not in err,err)
    finally:
        if p.poll() is None:p.kill();p.wait()
    save(out/'entrypoints.json',dict(cli=cli,http=rows,exit=p.returncode))

def trials(temp,shop,hf,out):
    store=Path('modules/store/store.go')
    order=Path('modules/orders/orders.go')
    trans=Path('modules/transport/entry.go')
    tests=[]
    def edit(rel,old,new):
        f=bad/rel
        code=f.read_text()
        check(code.count(old)==1,str(rel)+' replacement '+old)
        f.write_text(code.replace(old,new))
    def append(rel,new):
        with (bad/rel).open('a') as f:f.write('\n'+new+'\n')
    def attempt(name,patch,expect,cmd='generate'):
        nonlocal bad
        bad=temp/name
        shutil.copytree(shop,bad)
        patch()
        orig=generated(bad)
        diagnostic=run([hf,cmd,bad],fail=True)
        check(expect in diagnostic,(name,expect,diagnostic))
        check(orig==generated(bad),name+': changed generated files during failure')
        tests.append({'test':name,'command':cmd,'error':diagnostic.replace(str(temp),'$TMP'),'outputs_unchanged':True})
    bad=None
    attempt('missing',lambda:edit(store,'func NewFormat()', 'func CreateFormat()'),'missing binding')
    alt='type Backup struct{Format}\nfunc NewBackup()*Backup{return &Backup{}}'
    attempt('ambiguity',lambda:append(store,alt),'ambiguous')
    attempt('duplicate',lambda:append(store,'//hyperf:provide\nfunc Extra()*Format{return &Format{}}'),'duplicate binding')
    attempt('cycle',lambda:append(store,'type A struct{}\ntype B struct{}\nfunc NewA(*B)*A{return &A{}}\nfunc NewB(*A)*B{return &B{}}'),'dependency cycle')
    attempt('unknown-event',lambda:edit(order,'//hyperf:event','//hyperf:ignore'),'no declared event')
    attempt('duplicate-route',lambda:append(trans,'//hyperf:route GET /orders/{id}\nfunc Extra(r *http.Request)(web.Response,error){return web.Response{},nil}'),'duplicate route')
    attempt('bypass',lambda:edit(order,'return s.Pay(ctx,','return s.pay(ctx,'),'bypasses advice')
    attempt('bad-advice',lambda:edit(order,'logCall:10','missingAdvice:10'),'missing package advice')
    attempt('unattached',lambda:edit(trans,'//hyperf:command order','//hyperf:command order\n'),'unattached directive')
    attempt('method-case',lambda:append(trans,'//hyperf:route get /orders/{name}\nfunc Extra(r *http.Request)(web.Response,error){return web.Response{},nil}'),'duplicate route')
    attempt('shadowed',lambda:append(trans,'//hyperf:route GET /orders/home\nfunc Extra(r *http.Request)(web.Response,error){return web.Response{},nil}'),'shadowed')
    attempt('stale',lambda:edit(order,'listen 30','listen 31'),'stale','check')
    attempt('handwritten',lambda:(bad/'wired/zz_hyperf.gen.go').write_text('package wired\n'),'handwritten')
    attempt('bad-command',lambda:edit(trans,'command order','command serve'),'non-reserved name')
    attempt('rollback',lambda:(edit(order,'logCall:10','logCall:210'),edit(store,'func NewFormat()','func CreateFormat()')),'missing binding')
    # An ambiguous interface can be made unambiguous via a priority.
    good=temp/'precedence'
    bad=shutil.copytree(shop,good)
    append(store,alt.replace('func NewBackup()', '//hyperf:provide 100\nfunc NewBackup()'))
    run([hf,'generate',good])
    info=json.loads(run([hf,'inspect',good]))
    selected=next(x for x in info['entries'] if x['symbol'].endswith('.NewService'))
    check(any(s.endswith('.NewBackup') for s in selected['inputs']),'priority not applied')
    save(out/'priority.json',selected)
    # Two packages both need wrappers, and the lexicographically first imports the last.
    bad=shutil.copytree(shop,temp/'two-packages')
    (bad/'modules/orders/zz_hyperf_weave.gen.go').unlink()
    edit(store,'import (','import (\n"context"\n"example.org/hyperf-go/aspect"')
    append(store,'''func pass(_ string, next aspect.Method[string,string])aspect.Method[string,string]{return next}
//hyperf:weave Name pass:1
func (s *State) name(_ context.Context,in string)(string,error){return in,nil}
func (s *State) outer(ctx context.Context)(string,error){return s.Name(ctx,"demo")}''')
    run([hf,'generate',bad]);run([hf,'check',bad])
    check(len(generated(bad))==4,'missing extra wrapper')
    # A bad provider cannot be recognized without invoking Go code. Check at startup.
    bad=shutil.copytree(shop,temp/'mixed')
    edit(store,'map[string]any{"prefix": "order"}','[]any{"order"}')
    run([hf,'generate',bad])
    msg=run(['go','run','.', 'order','42'],bad,True)
    check('cannot mix' in msg and 'store.go:' in msg,msg)
    save(out/'startup-refusal.json',dict(case='mixed',diagnostic=msg.replace(str(temp),'$TMP')))
    save(out/'compiler-refusals.json',tests)
    print('compiler diagnostics',len(tests),'mixed input refused at startup',flush=True)
    return len(tests)

def main(out,offline):
    out.mkdir(parents=True,exist_ok=False)
    with tempfile.TemporaryDirectory() as d:
        wd=Path(d).resolve()
        shop=wd/'shop'
        hf=wd/'hf'
        run(['go','build','-o',hf,'./cmd/hf'])
        run([hf,'new',shop],wd)
        initial=generated(shop)
        check('choose a new directory' in run([hf,'new',shop],wd,True),'overwrite protection')
        for _ in range(2):
            run([hf,'generate',shop])
            check(generated(shop)==initial,'nondeterministic')
        run([hf,'check',shop])
        info=json.loads(run([hf,'inspect',shop]))
        check(info==json.loads((shop/'wired/manifest.json').read_text()),'inspect disagrees')
        check(len(info['entries'])==14 and len(info['construction'])==4,'fixture assembly changed')
        save(out/'manifest.json',info)
        save(out/'generated-files.json',initial)
        (out/'starter-tests.log').write_text(run(['go','test','-count=2','-race','./...'],shop)+'\n')
        live(wd,shop,out)
        print('empty directory, deterministic generation, CLI and HTTP passed',flush=True)
        php_compare(out,wd,offline)
        n=trials(wd,shop,hf,out)
        save(out/'summary.json',dict(go=run(['go','version']),source='archived' if offline else 'live',
          declarations=14,constructors=4,repeated_generations=2,entrypoints=['HTTP','CLI'],boot='equal',
          weave=16,bypass_detected=4,compiler_refusals=n,mixed_startup_refusal=1,ordered_priority=True,two_packages=True))
if __name__=='__main__':
    ap=argparse.ArgumentParser()
    ap.add_argument('output',type=Path)
    ap.add_argument('--offline',action='store_true')
    cli=ap.parse_args()
    main(cli.output.resolve(),cli.offline)
