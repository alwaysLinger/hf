"""Raw observations and projection only. This file never reads expected rows."""
import json, os, sqlite3, subprocess, tempfile
from pathlib import Path
from contextlib import closing

def read_db(folder):
    data = {}
    with closing(sqlite3.connect(folder/'source.db')) as source, closing(sqlite3.connect(folder/'sink.db')) as sink:
        for db in (source, sink):
            if db.execute('PRAGMA integrity_check').fetchall() != [('ok',)] or db.execute('PRAGMA foreign_key_check').fetchall():
                raise RuntimeError('database integrity error')
        for name, db, cols, order in [
            ('jobs',source,'id','id'),
            ('outbox',source,'event_id,job_id,kind,attempts,acked','event_id'),
            ('indexed',sink,'job_id','job_id'),
            ('deliveries',sink,'event_id','rowid'),
            ('receipts',sink,'event_id','event_id'),
            ('effects',sink,'event_id,job_id','rowid')
        ]:
            data[name] = [list(row) for row in db.execute(f'SELECT {cols} FROM {name} ORDER BY {order}')]
    return data

def record(binary, case, commands):
    records=[]
    with tempfile.TemporaryDirectory() as wd:
        for step in commands:
            with subprocess.Popen([binary,step], cwd=wd,env={**os.environ,'HF_SCENARIO':case},
                                  text=True,stdout=subprocess.PIPE,stderr=subprocess.PIPE) as process:
                output,err=process.communicate(timeout=30)
            records.append(dict(step=step,pid=process.pid,exit=process.returncode,output=output.splitlines(),
                                stderr=err,tables=read_db(Path(wd))))
    return records

def project(records):
    end = records[-1]['tables']
    def ids(rows): return [x[0] for x in rows]
    receipts=ids(end['receipts'])
    drain=[dict(case=e[0],done=bool(e[4]),attempts=e[3],receipts=receipts.count(e[0])) for e in end['outbox']]
    def row(label, t):
        return dict(case=label,jobs=ids(t['jobs']),outbox=[x[:3] for x in t['outbox']],
                    index=ids(t['indexed']),receipts=ids(t['receipts']),effects=t['effects'])
    before=next(r['tables'] for r in records if r['step']=='reject-outbox')
    rollback=row('after_rollback',before)
    rollback['deliveries']=ids(before['deliveries'])
    return {'drain':drain,'rows':[rollback,row('end',end)]}
