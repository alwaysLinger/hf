"""A fresh Go process per command, followed by separate Python SQLite connections."""
from contextlib import closing
from pathlib import Path
import hashlib
import json
import sqlite3
import sys
import subprocess
import tempfile

if not __debug__:
    raise SystemExit("Assertions must be enabled")
root = Path(__file__).resolve().parent
job = 'job-42'
event_id = 'submit:job-42:v1'
keys = 'jobs outbox attempts acked indexed deliveries receipts effects'.split()
empty = (0,0,0,0,0,0,0,0)
queued = (1,1,0,0,0,0,0,0)
lost = (1,0,0,0,0,0,0,0)
scenarios = {
    'direct_ok': [
        ('direct', 0,'notify-applied', (1,0,0,0,1,1,1,1)),
    ],
    'direct_gap': [
        ('direct-fail',0,'index-failed',lost),
        ('direct',0,'duplicate',lost),
    ],
    'outbox_restart': [
        ('reject-outbox',0,'outbox-check-failed-rollback',empty),
        ('exit-before-commit',71,'both-inserted-before-commit',empty),
        ('exit-after-commit',72,'both-committed',queued),
        ('submit',0,'duplicate',queued),
        ('index-fail',0,'index-failed',(1,1,1,0,0,0,0,0)),
        ('exit-before-ack',73,'notify-applied receiver-committed-before-ack',(1,1,2,0,1,1,1,1)),
        ('deliver',0,'notify-deduplicated acked',(1,1,3,1,1,2,1,1)),
        ('deliver',0,'empty',(1,1,3,1,1,2,1,1)),
    ],
    'receiver_retry': [
        ('submit',0,'committed',queued),
        ('receiver-fail',0,'receiver-rollback',(1,1,1,0,1,0,0,0)),
        ('deliver',0,'notify-applied acked',(1,1,2,1,1,1,1,1)),
    ]
}
def snapshot(folder):
    with closing(sqlite3.connect(folder/'source.db')) as src, closing(sqlite3.connect(folder/'sink.db')) as sink:
        for db in src,sink:
            assert db.execute('PRAGMA integrity_check').fetchall()==[('ok',)]
            assert not db.execute('PRAGMA foreign_key_check').fetchall()
        jobs = src.execute('select id from jobs').fetchall()
        outbox = src.execute('select event_id,job_id,kind,attempts,acked from outbox').fetchall()
        indexed = sink.execute('select job_id from indexed').fetchall()
        deliveries = sink.execute('select event_id from deliveries').fetchall()
        receipts = sink.execute('select event_id from receipts').fetchall()
        effects = sink.execute('select event_id,job_id from effects').fetchall()
        assert all(row==(job,) for row in jobs+indexed)
        assert all(row[:3]==(event_id,job,'submit') for row in outbox)
        assert all(row==(event_id,) for row in deliveries+receipts)
        assert all(row==(event_id,job) for row in effects)
        counts = [len(jobs),len(outbox),sum(r[3] for r in outbox),sum(r[4] for r in outbox),
                  len(indexed),len(deliveries),len(receipts),len(effects)]
        return dict(zip(keys,counts))
def capture(binary):
    data = []
    with tempfile.TemporaryDirectory() as workspace:
        for name, plan in scenarios.items():
            folder = Path(workspace)/name
            folder.mkdir()
            for mode,*_ in [('init',), *plan]:
                with subprocess.Popen([binary,mode],cwd=folder,text=True,stdout=subprocess.PIPE,stderr=subprocess.PIPE) as p:
                    out,err = p.communicate(timeout=30)
                data.append(dict(scenario=name,pid=p.pid,command=mode,exit=p.returncode,
                                 stdout=out.splitlines(),stderr=err,state=snapshot(folder)))
    return data

def verify(data):
    assert all(isinstance(row['pid'], int) and row['pid']>0 for row in data)
    assert len({row['pid'] for row in data}) == len(data)
    rows = iter(data)
    sqlite_versions = set()
    finals = {}
    for name,plan in scenarios.items():
        for mode,status,output,expected in [('init',0,'',empty),*plan]:
            row = next(rows)
            assert (row['scenario'],row['command'],row['exit'],row['stderr'])==(name,mode,status,''),row
            if mode=='init':
                assert len(row['stdout'])==1 and row['stdout'][0].startswith('sqlite 3.'), row
                sqlite_versions.add(row['stdout'][0].split()[1])
            else:
                assert ' '.join(row['stdout'])==output,row
            assert row['state']==dict(zip(keys,expected)),row
        finals[name]=row['state']
    assert next(rows,None) is None
    assert len(sqlite_versions)==1
    normalized = [{k:v for k,v in row.items() if k!='pid'} for row in data]
    return dict(event_id=event_id,sqlite=sqlite_versions.pop(),processes=len(data),
                checked_steps=len(data)-len(scenarios),final=finals,
                normalized_sha256=hashlib.sha256(json.dumps(normalized,sort_keys=True).encode()).hexdigest())

def dump(x):
    return json.dumps(x,indent=2)+'\n'
raw=root/'raw'
if len(sys.argv)==2:
    raw.mkdir(exist_ok=True)
    first=capture(Path(sys.argv[1]).resolve())
    second=capture(Path(sys.argv[1]).resolve())
    assert verify(first)==verify(second)
    (raw/'first.json').write_text(dump(first))
    (raw/'repeat.json').write_text(dump(second))
a,b=(verify(json.loads((raw/name).read_text())) for name in ('first.json','repeat.json'))
assert a==b
print(dump(dict(runs=2,**a)),end='')
