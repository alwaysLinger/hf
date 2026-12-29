"""Use the same role graph with Wire v0.7.0 and Fx v1.24.0. Preserve diagnostics."""
from pathlib import Path
import os, shutil, sys, json, subprocess as sp, re
if not __debug__: raise RuntimeError('run without -O')
base=Path(__file__).resolve().parent
tmp=Path(sys.argv[1]).resolve()
assert (tmp/'wire').is_file()
go=sp.check_output(['go','version'],text=True).strip()
goroot=sp.check_output(['go','env','GOROOT'],text=True).strip()
raw=base/'raw'/go.split()[2]
raw.mkdir(exist_ok=True, parents=True)
log=(raw/'trace.log').open('w')
def clean(s):
    return re.sub(r'0x[0-9a-fA-F]+','0xADDR',s.replace(goroot,'$GOROOT').replace(str(tmp),'$SCRATCH').replace(str(base),'$BASE'))
def cmd(wd,*args,want=0,**env):
    args=list(map(str,args))
    call=sp.run(args,cwd=wd,text=True,stdout=sp.PIPE,stderr=sp.STDOUT,env={**os.environ,**env},timeout=120)
    print(clean(f'{wd.name}> {env} {" ".join(args)}\nexit {call.returncode}\n{call.stdout}'),file=log,flush=True)
    if want is not None and call.returncode!=want:raise RuntimeError(args,call.returncode,call.stdout)
    return call
def edit(s,a,b):
    assert s.count(a)==1,a
    return s.replace(a,b)
def variant(kind,name):
    dest=tmp/(kind+'-'+name);dest.mkdir()
    for p in ('go.mod','go.sum'):shutil.copyfile(base/p,dest/p)
    fixtures=['common',kind]+(['inject']if kind=='wire'else[])
    code={p:(base/'fixtures'/(p+'.go.in')).read_text()for p in fixtures}
    container='inject'if kind=='wire'else kind
    tokens='reader, writer, observer, serve'
    if name=='missing':code[container]=edit(code[container],tokens,'reader, writer, serve')
    if name=='duplicate':
        code[container]=edit(code[container],tokens,'reader, writer, observer, backup, serve')
        code[kind]+='\nfunc backup(c Config) Observer {return Observer{true}}\n'
    if name=='cycle':
        code[kind]=edit(code[kind],'func reader(c Config','func reader(_ Write,c Config')
        code[kind]=edit(code[kind],'func writer(c Config','func writer(_ Read,c Config')
    if name=='wrong_type':
        code[kind]=code[kind].replace('Observer','OtherObserver')+'\ntype OtherObserver Observer\n'
    if name=='same_type':
        code['common']=code['common'].replace('type Read Endpoint','type Read = Endpoint').replace('type Write Endpoint','type Write = Endpoint')
    if name=='swapped':
        code[kind]=code[kind].replace('c.WriteDSN','c.XXX').replace('c.ReadDSN','c.WriteDSN').replace('c.XXX','c.ReadDSN')
    if name=='unused':
        code[kind]+='\nfunc extra(c Config) int {c.mark("extra");return 9}\n'
        code[container]=edit(code[container],tokens,'reader, writer, observer, extra, serve')
    if name=='once':
        code['common']=code['common'].replace('"os"','"os"\n"sync"').replace('\t\tcleanup()\n','\t\tcleanup=sync.OnceFunc(cleanup)\n\t\tcleanup()\n',1)
    for p,s in code.items():(dest/(p+'.go')).write_text(s)
    cmd(dest,'gofmt','-w',*[p+'.go'for p in fixtures])
    return dest
def result(wd,**env):
    x=json.loads(cmd(wd,'./test',**env).stdout.splitlines()[-1])
    x['message']=clean(x['message'])
    return x
def compile(wd):
    cmd(wd,'go','build','-mod=readonly','-o','test','.')
def valid_graph(wd):
    if wd.name.startswith('fx-'):
        v=result(wd,VALIDATE='yes')
        assert v==dict(stage='validate',events=[],message=''),v
def test(kind,name):
    wd=variant(kind,name)
    record=dict(case=name)
    faults={'missing','duplicate','cycle','wrong_type','same_type'}
    if kind=='wire':
        gen=cmd(wd,tmp/'wire','gen',want=None)
        if name in faults|{'unused'}:
            assert gen.returncode!=0 and not (wd/'wire_gen.go').exists(),name
            record.update(stage='generate',message=clean(gen.stdout))
            return record
        assert not gen.returncode,gen.stdout
        if name=='control':
            genfile=wd/'wire_gen.go'
            before=genfile.read_bytes()
            cmd(wd,tmp/'wire','gen')
            assert before==genfile.read_bytes()
            cmd(wd,tmp/'wire','diff')
            (raw/'wire_gen.go.txt').write_bytes(before)
    compile(wd)
    if name in faults:
        v=result(wd,VALIDATE='yes');x=result(wd)
        assert x['message'] and x['stage']=='new' and x['events']==[],x
        assert v['message'] and v['stage']=='validate' and not v['events'],v
        record.update(stage='new',validate='rejected',message=x['message'])
        return record
    valid_graph(wd)
    x=result(wd,TWICE='yes'if name=='once' else 'no')
    if name=='swapped':assert x['stage']=='behavior' and 'primary' in x['message'] and 'replica' in x['message'],x
    else:assert x['stage']=='ok' and not x['message'],x
    assert x['events']==started+stopped,x
    record.update(x)
    if name=='control':
        for failure,events in [('read',['!read']),('write',['+read','!write','-read']),('observer',['+read','+write','!observer','-write','-read'])]:
            x=result(wd,CASE_FAIL=failure)
            assert x['stage']=='start' and x['message']=='start '+failure and x['events']==events,x
            record['failure_'+failure]=x['events']
        x=result(wd,TWICE='yes')
        assert x['events']==started+stopped+(stopped if kind=='wire'else []),x
        record['closed_twice']=x['events']
    return record
def stale():
    wd=tmp/'wire-control'
    inject=wd/'inject.go'; generated=wd/'wire_gen.go';before=generated.read_bytes()
    inject.write_text(edit(inject.read_text(),'writer, observer, serve','writer, silentObserver, serve'))
    p=wd/'wire.go'
    p.write_text(p.read_text()+'\nfunc silentObserver(c Config)(Observer,func(),error) {v,close,e:=observer(c);v.Enabled=false;return v,close,e}\n')
    compile(wd)
    assert result(wd)['stage']=='ok'
    cmd(wd,tmp/'wire','check')
    diff=cmd(wd,tmp/'wire','diff',want=1)
    assert 'silentObserver' in diff.stdout and before==generated.read_bytes()
    cmd(wd,tmp/'wire','gen')
    assert before!=generated.read_bytes()
    cmd(wd,tmp/'wire','diff')
    compile(wd)
    x=result(wd);assert x['stage']=='behavior',x
    return dict(build_before='pass',behavior_before='pass',wire_check='pass',wire_diff='different',build_after='pass',diff_after='pass',behavior_after='rejected')
started=['+read','+write','+observer']
stopped=['-observer','-write','-read']
cmd(base,'go','version','-m',tmp/'wire')
summary=dict(go=go,wire_version='v0.7.0',fx_version='v1.24.0')
for kind in ('wire','fx'):
    summary[kind]=[]
    for name in ('control','missing','duplicate','cycle','wrong_type','same_type','swapped','unused','once'):
        r=test(kind,name)
        summary[kind].append(r)
        print(kind,name,r['stage'],r.get('message','')[:85],flush=True)
summary['wire_stale']=stale()
print(summary['wire_stale'])
(raw/'summary.json').write_text(json.dumps(summary,indent=2)+'\n')
log.close()
if go.split()[2]=='go1.27.0':
    shutil.copyfile(raw/'summary.json',base/'summary.json')
