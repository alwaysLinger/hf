"""Verify exact table changes after every stopped process, compare two runs, and re-derive projections."""
import hashlib,json,sys,subprocess
from pathlib import Path
from capture import project,record
if not __debug__: raise SystemExit('Assertions must be enabled')
root=Path(__file__).resolve().parent
def dump(path,data):
    path.parent.mkdir(exist_ok=True,parents=True)
    path.write_text(json.dumps(data,ensure_ascii=False,indent=2)+'\n')
def load(path):return json.loads(path.read_text())
for line in (root/'freeze.sha256').read_text().splitlines():
    sha,name=line.split('  ',1)
    assert hashlib.sha256((root/name).read_bytes()).hexdigest()==sha,name
design=load(root/'plan.json')
sequences=load(root/'sequences.json')
assert len({r['id'] for r in design})==len(design)==14 and set(sequences)=={r['id'] for r in design}
job='job-42'
event='submit:job-42:v1'

def check_trace(key,commands,records):
    # Reference model of state transitions. It does not call project() or the Go baseline.
    assert len(records)==len(commands)
    t=dict(jobs=[],outbox=[],indexed=[],deliveries=[],receipts=[],effects=[])
    for name,r in zip(commands,records):
        assert r['step']==name and r['stderr']=='' and r['pid']>0
        assert r['exit']=={'exit-before-commit':71,'exit-after-commit':72,'exit-before-ack':73}.get(name,0)
        if name=='init':
            assert r['output'][0].startswith('sqlite ')
        elif name=='reject-outbox':
            assert r['output'][-1]=='outbox-check-failed-rollback'
            if key=='rollback-leak':
                t['receipts']=[[event]]
                t['effects']=[[event,job]]
                t['deliveries']=[[event]]
        elif name=='exit-before-commit':
            assert r['output']==['both-inserted-before-commit']
        elif name in ('submit','exit-after-commit'):
            if t['jobs']: assert r['output']==['duplicate']
            t['jobs']=[[job]]
            t['outbox']=[[event,job,'submit',0,0]]
        else:
            assert name in ('index-fail','receiver-fail','exit-before-ack','deliver')
            assert t['outbox'][0][4]==0
            if key!='missed-claim':
                t['outbox'][0][3]+=1
            if name!='index-fail' and key!='no-index':
                t['indexed']=[[job]]
            if name in ('exit-before-ack','deliver'):
                t['deliveries'].append([event])
                if not t['receipts'] or key=='twice':
                    if key!='no-effect':
                        t['effects'].append([event,'job-43' if key=='wrong-job' else job])
                if key!='missing-receipt':
                    t['receipts']=[[event]]
                if key=='orphan':
                    t['receipts'].append(['submit:job-99:v1'])
                if name=='deliver':
                    t['outbox'][0][4]=1
        assert r['tables']==t,(key,name,r['tables'],t)

def violated(records):
    # Independently classify raw table contents without the CLI projection.
    if any(records[1]['tables'].values()):return 'after_rollback'
    end=records[-1]['tables']
    if end['jobs']!=[[job]]:return 'jobs'
    if len(end['outbox'])!=1:return 'event'
    item=end['outbox'][0]
    if item[:3]!=[event,job,'submit']:return 'event'
    if not item[4]:return 'pending'
    if item[3]<1:return 'zero_attempts'
    if end['indexed']!=[[job]]:return 'index'
    if end['receipts']!=[[event]]:return 'receipts'
    if end['effects']!=[[event,job]]:return 'effects'
    return 'ok'

def sans_pid(records):
    return [{k:v for k,v in r.items() if k!='pid'} for r in records]

def check(directory,probe=None,baseline=None):
    summary=[]
    for row in design:
        key=row['id']
        commands=['init','reject-outbox',*sequences[key]]
        traces=[]
        for run in ('first','repeat'):
            path=directory/'raw'/run/(key+'.json')
            if probe:
                dump(path,record(probe,key,commands))
            data=load(path)
            check_trace(key,commands,data)
            traces.append(data)
        first,second=traces
        assert sans_pid(first)==sans_pid(second),(key,'nondeterministic')
        reason=violated(first)
        assert int(reason!='ok')==row['want'],(key,reason)
        projected=project(first)
        folder=directory/'cases'/key
        for field,value in projected.items():
            path=folder/(field+'.json')
            if probe: dump(path,value)
            assert load(path)==value,(key,field)
        if baseline:
            result=subprocess.run([baseline,folder],text=True,capture_output=True,timeout=15)
            assert result.returncode==row['want'],(key,result.stdout,result.stderr)
            dump(directory/'raw'/'baseline'/(key+'.json'),dict(exit=result.returncode,stdout=result.stdout.strip()))
        local=load(directory/'raw'/'baseline'/(key+'.json'))
        assert local['exit']==row['want']
        end=first[-1]['tables']
        summary.append(dict(id=key,commands=len(commands),reason=reason,baseline=local['exit'],
                            attempts=end['outbox'][0][3],done=end['outbox'][0][4],
                            deliveries=len(end['deliveries']),receipts=len(end['receipts']),
                            effects=end['effects'],leak=bool(first[1]['tables']['effects'])))
    return dict(groups=len(summary),runs=2,sqlite=first[0]['output'][0],processes_per_run=sum(r['commands'] for r in summary),
                accepted=sum(r['reason']=='ok' for r in summary),violations=sum(r['reason']!='ok' for r in summary),
                detail=summary)

if __name__=='__main__':
    if len(sys.argv)==4:
        directory=Path(sys.argv[1]).resolve()
        output=check(directory,Path(sys.argv[2]).resolve(),Path(sys.argv[3]).resolve())
        dump(directory/'summary.json',output)
    elif len(sys.argv) in (1,2):
        directory=Path(sys.argv[1]).resolve() if len(sys.argv)==2 else root
        output=check(directory)
        assert load(directory/'summary.json')==output
    else:raise SystemExit('usage: verify.py [output] [probe baseline]')
    print({k:v for k,v in output.items() if k!='detail'})
