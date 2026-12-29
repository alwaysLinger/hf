"""Run vet, txbypass and Ruleguard on a temporary copy, with a separate module file for Ruleguard."""
import sys,subprocess,shutil,time,tempfile,hashlib,json,os,re
from pathlib import Path
from run_s1 import expand,sha,local,ROOT
from s1 import variants as v

def scan(src,package,out,bindir,tags=''):
    out.mkdir(parents=True,exist_ok=True)
    env=local()
    if tags:env['GOFLAGS']+=' -tags='+tags
    def run(k,cmd,e):
        start=time.monotonic()
        p=subprocess.run([str(x) for x in cmd],env=e,cwd=src,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True,timeout=520)
        log=p.stdout.replace(str(src),'SOURCE').replace(str(ROOT),'KIT').replace(str(Path.home()),'HOME')
        (out/(k+'.log')).write_text(log)
        print(k,p.returncode,round(time.monotonic()-start,2),log[:220],flush=True)
        if k=='rg':assert p.returncode==0 or (p.returncode==3 and 'G0RG' in log)
        if k=='tx':assert p.returncode==0 or (p.returncode in (1,3) and 'bypasses' in log and 'signal: killed' not in log)
        if k=='vet':assert p.returncode==0 or (p.returncode==1 and '.go:' in log)
        return dict(rc=p.returncode,seconds=round(time.monotonic()-start,3))
    ret={'vet':run('vet',['go','vet',package],env)}
    alt=src/'g0rg.mod'
    assert not alt.exists()
    shutil.copyfile(src/'go.mod',alt)
    sums=(ROOT/'tools/rg/go.sum').read_text().splitlines()
    alt.with_suffix('.sum').write_text((src/'go.sum').read_text()+'\n'+'\n'.join(s for s in sums if 'go-ruleguard/dsl v0.3.22' in s)+'\n')
    subprocess.run(['go','mod','edit','-modfile=g0rg.mod','-require=github.com/quasilyte/go-ruleguard/dsl@v0.3.22'],cwd=src,env=env,check=True)
    e=env.copy();e['GOFLAGS']+=' -modfile=g0rg.mod'
    ret['rg']=run('rg',[bindir/'rg0','-test=false','-rules',ROOT/'tools/rg/tx.go',package],e)
    alt.unlink();alt.with_suffix('.sum').unlink()
    ret['tx']=run('tx',['go','vet','-vettool='+str(bindir/'txbypass'),package],env)
    (out/'timing.json').write_text(json.dumps(ret,indent=2))
def batch_s1(src,out):
    # Compile renamed copies in a single package to load the large dependency graph once.
    # Run-time tests use separate pristine-source mutations with the original name.
    srcfile=src/v.TARGET
    raw=srcfile.read_bytes()
    text=raw.decode()
    ranges={}
    for c in v.CASES:
        name=c[0]
        code=v.variant(raw,c).decode()
        part=code[code.index('func ReorderChannelPriority('):code.index('// Equal-priority channels')].rstrip()
        if name=='S1-06':part+='\n'+code[code.index('func g0Store()'):].rstrip()
        if name=='S1-00':
            line=code[:code.index('func ReorderChannelPriority(')].count('\n')+1
        else:
            part=part.replace('func ReorderChannelPriority(','func g0Case'+name[-2:]+'(',1)
            text+='\n'
            line=text.count('\n')+1
            text+=part+'\n'
        ranges[name]=[line,line+part.count('\n')]
    srcfile.write_text(text)
    (out/'ranges.json').write_text(json.dumps(ranges,indent=2))
    return ranges
if __name__=='__main__':
    archive,binpath,out=map(lambda f:Path(f).resolve(),sys.argv[1:4])
    out.mkdir(parents=True,exist_ok=False)
    with tempfile.TemporaryDirectory() as d:
        src=expand(archive,Path(d))
        batch_s1(src,out)
        scan(src,'./model',out,binpath)

