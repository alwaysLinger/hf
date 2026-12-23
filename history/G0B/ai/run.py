from pathlib import Path
import subprocess as sp, re, json, shutil, tempfile, os
root=Path(__file__).resolve().parent
def test(folder,filename,source):
    with tempfile.TemporaryDirectory(dir=root/'submissions') as td:
        d=Path(td)
        for path in ('support.go','go.mod'):shutil.copy(folder/path,d/path)
        shutil.copy(root/'checks'/folder.name[0]/'hidden_test.go',d/'hidden_test.go')
        (d/'solution.go').write_text(source)
        result=sp.run(['go','test','-count=1','-timeout=20s','-v','.'],cwd=d,stdout=sp.PIPE,stderr=sp.STDOUT,text=True,env=dict(os.environ,GOPROXY='off'))
        (root.parent/'raw'/('ai-'+filename+'.log')).write_text(result.stdout)
        return result.returncode==0,len(re.findall(r'--- PASS: TestAI/',result.stdout))
def lines(s):
    return len([l for l in s.splitlines() if l.strip() and not l.strip().startswith('//')])
results=[]
for name in ['a0','a1','b0','b1','c0','c1','b2','b3']:
    f=root/'submissions'/name
    if not (f/'solution.go').exists(): continue
    original=(f/'solution.go').read_text()
    src=sp.check_output(['gofmt'],text=True,input=original)
    a,b=test(f,name,original)
    if name[0]=='a': style=src.count("post(")==2 and src.count("core.NewService(")==1 and bool(re.search(r'Consume:\s*\w+\.Submit\b',src))
    elif name[0]=='b':style="StoreFunc(" in src
    else:style="ObserverFuncs{" in src
    fixed=None
    if not a and '"g0b.local/common/core"' in original:
        fixed=test(f,name+'-repair',original.replace('"g0b.local/common/core"','core "g0b.local/common"'))
    results.append(dict(name=name,pass_all=a,passed=b,structure=style,lines=lines(src),import_repair=fixed))
print(json.dumps(results,indent=1))
(root.parent/'raw'/'ai.json').write_text(json.dumps(results,indent=2)+'\n')
