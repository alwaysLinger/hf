"""Held-out service. Repeat the locked static tools and run unmodified upstream tests on the original method."""
from static import scan,local
from pathlib import Path
from holdout import replay as h
import re,sys,time,tempfile,json,subprocess,hashlib
archive,bindir,out=map(lambda f:Path(f).resolve(),sys.argv[1:4])
out.mkdir(parents=True,exist_ok=False)
with tempfile.TemporaryDirectory() as d:
    src=h.extract(d,archive); path=src/h.TARGET; raw=path.read_bytes()
    text=raw.decode();ranges={}
    for c in h.CASES:
        name=c[0];code=h.variant(raw,c).decode()
        a=code.index('func (d *GormDatabase) CreateApplication(')
        part=code[a:code.index('// DeleteApplicationByID',a)].rstrip()
        if name=='S2-0':line=code[:a].count('\n')+1
        else:
            part=part.replace(' CreateApplication(', ' G0WatchCase'+name[-1]+'(',1)
            text+='\n';line=text.count('\n')+1;text+=part+'\n'
        ranges[name]=[line,line+part.count('\n')]
    path.write_text(text)
    (out/'ranges.json').write_text(json.dumps(ranges,indent=2))
    scan(src,'./database',out,bindir)
    print("static done",flush=True)
    rows=[]
    for c in h.CASES:
        data=h.variant(raw,c);path.write_bytes(data)
        start=time.monotonic()
        p=subprocess.run(['go','test','-count=1','-v','-timeout=5s','-run','^TestDatabaseSuite$/^TestApplication$','./database'],cwd=src,env=local(),stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True,timeout=300)
        log=p.stdout.replace(str(src),'SOURCE').replace(str(Path.home()),'HOME')
        (out/(c[0]+'.official.log')).write_text(log)
        assert '=== RUN   TestDatabaseSuite/TestApplication' in log and p.returncode in (0,1)
        status='timeout' if 'test timed out' in log else 'failed' if p.returncode else 'pass'
        rows.append(dict(id=c[0],upstream=status,elapsed=round(time.monotonic()-start,3),sha=hashlib.sha256(data).hexdigest()))
        (out/'cases.json').write_text(json.dumps(rows,indent=2))
        print(c[0],status,flush=True)
    path.write_bytes(raw)
    assert h.sha(path.read_bytes())==h.ORIGINAL_SHA
