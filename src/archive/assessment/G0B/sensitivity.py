"""Sensitivity of adapter SLOC to optional host settings, with the same contract."""
from pathlib import Path
import tempfile,shutil,re,subprocess as sp,json
from metrics import norm
here=Path(__file__).resolve().parent
res={}
for h in ['kratos','gf']:
  with tempfile.TemporaryDirectory(prefix='simpler',dir=here/h) as tmp:
    d=Path(tmp)
    shutil.copytree(here/h/'v2',d,dirs_exist_ok=True)
    a=d/'adapter.go'
    code=a.read_text()
    if h=='kratos':code=re.sub(r'khttp.NewServer\(\n.*?\n\s*\)', 'khttp.NewServer()',code,flags=re.S)
    if h=='gf':code=code.replace('\ts.SetDumpRouterMap(false)\n','')
    assert code!=a.read_text()
    a.write_text(code)
    (here/'raw'/(h+'-simple.go.txt')).write_text(code)
    r=sp.run(['go','test','-v','-count=3','-timeout=60s','.'],cwd=d,text=True,stdout=sp.PIPE,stderr=sp.STDOUT)
    (here/'raw'/(h+'-simple.log')).write_text(r.stdout)
    res[h]={'lines':len(norm(a)),'passed':r.stdout.count('--- PASS: TestContract/'),'ok':not r.returncode}
res['laravel_original_lines']=len(norm(here/'initial/laravel/v2.go.txt'))
print(res);(here/'raw/sensitivity.json').write_text(json.dumps(res,indent=2)+'\n')
