"""Regrade the six frozen, unedited submissions. Run with Python 3 from any directory."""
import hashlib, json, os, re, shutil, subprocess as sp, tempfile
from pathlib import Path
HERE=Path(__file__).resolve().parent
ROOT=HERE.parent
os.environ['GOWORK']='off'
for manifest in ['freeze.sha256','answers.sha256']:
    for line in (HERE/manifest).read_text().splitlines():
        sha, name=line.split()
        if hashlib.sha256((ROOT/name).read_bytes()).hexdigest()!=sha: raise ValueError(name)
(HERE/'raw').mkdir(exist_ok=True)
rows=[]
with tempfile.TemporaryDirectory() as temp:
    gen=Path(temp)/'hfgen'
    sp.run(['go','build','-o',str(gen),'./cmd/hfgen'],cwd=ROOT/'core',check=True)
    for task in 'ABC':
        for arm in ('control','guide'):
            label=task+'-'+arm
            path=Path(temp)/label
            shutil.copytree(HERE/'starter',path)
            source=(HERE/'answers'/(label+'.go.txt')).read_bytes()
            (path/'feature.go').write_bytes(source)
            transcript=[]
            def run(*args):
                p=sp.run(args,cwd=path,stdout=sp.PIPE,stderr=sp.STDOUT,text=True)
                transcript.append(('$ '+' '.join(args)+'\n'+p.stdout+'\nexit '+str(p.returncode)+'\n').replace(str(gen),'hfgen'))
                return p.returncode,p.stdout
            fmt,_=run('gofmt','-w','feature.go')
            stale,msg=run(str(gen),'-check')
            generated,_=run(str(gen))
            check=rc=None
            output=''
            shared=None
            if not generated:
                check,_=run(str(gen),'-check')
                wire=(path/'zz_wire.go').read_text()
                (HERE/'raw'/(label+'.generated.txt')).write_text(wire)
                if task=='C':
                    opened=re.findall(r'(\bv\d+), closev\d+, err := OpenMeter\(e\)',wire)
                    shared=len(opened)==1 and all(fn+'('+opened[0]+')' in wire for fn in ('MeterRequest','MeterChange'))
                (path/'hidden_test.go').write_text((HERE/'hidden.go.txt').read_text().replace('"TASK"',json.dumps(task)))
                rc,output=run('go','test','-race','-v','-count=1','.')
            leaves=re.findall(r'--- PASS: TestHidden/(\S+)',output)
            n=15 if task=='C' else 12
            row=dict(trial=label,raw_sha256=hashlib.sha256(source).hexdigest(),lines=len([l for l in source.splitlines() if l.strip()]),format=fmt,stale_before=stale==1 and 'stale or missing' in msg,generation=generated,check=check,test=rc,shared_meter=shared,passed=len(leaves),expected=n,first_pass=fmt==generated==check==rc==0 and len(set(leaves))==n and shared is not False)
            rows.append(row)
            (HERE/'raw'/(label+'.log')).write_text(''.join(transcript))
            print(label,row['first_pass'],len(leaves),n)
(HERE/'result.json').write_text(json.dumps(rows,indent=2)+'\n')
