"""Join in-process results to unchanged offline scoring tables, compute size and render HTML."""
import csv,io,hashlib,json,subprocess,sys,re
from pathlib import Path
from score import read,save,groups,validate,sig
def counts(obj):
    if isinstance(obj,dict):return sum(map(counts,obj.values()))
    if isinstance(obj,list):return sum(map(counts,obj))
    return 1
def loc(text):return sum(1 for line in text.splitlines() if line.strip() and not line.strip().startswith(('//','#')))
def load_inline():
    got=list(csv.DictReader(Path('gotify/inline/raw/results.tsv').open(),delimiter='\t'))
    new=list(csv.DictReader(Path('newapi/inline/raw/summary.csv').open()))
    for row in got:
        log=Path('gotify/inline/raw/'+row['id']+'.log').read_text()
        first=next((l.split('contract: ')[1].strip() for l in log.splitlines() if 'contract: ' in l),'')
        row['first']=first
    return {(g,r['id']):dict(exit=int(r['exit']),first=r['first']) for g,rows in [('gotify',got),('newapi',new)] for r in rows}
def measure():
    costs={'files':{},'groups':{}}
    for g in groups:
        p=Path(g); inputs=sorted((p/'expect').glob('*.json'))
        e={}
        for f in inputs:
            data=read(f)
            e[f.stem]=dict(rows=len(data),scalars=counts(data),bytes=f.stat().st_size)
        for f in sorted([*p.glob('*.go.in'),p/'baseline.go',*p.glob('inline/*.go.in'),*p.glob('capture.py')]):
            costs['files'][str(f)]=loc(f.read_text())
        costs['groups'][g]=e
        if g!='delivery':
            rules=read('extra/'+g+'.json')
            e['exceptions']=len(rules)
    for f in ['common/check.sh','common/golden.go','extra/review.go','extra/review.sh','extra/number.go.in','hfdiff/strict.go','hfdiff/main.go','hfdiff/compare.go']:
        costs['files'][f]=loc(Path(f).read_text())
    patch=Path('newapi/inline/fixture.patch').read_text().splitlines()
    assert patch[2].startswith('@@ -1,93 +1,66')
    replaced='\n'.join(l[1:] for l in patch[3:] if l.startswith((' ','+')))+'\n'
    assert len(replaced.splitlines())==66
    costs['files']['newapi/inline/fixture_after_patch']=loc(replaced)
    cap=Path('gotify/capture.go.in').read_text().split('func export(')[0]
    cap='\n'.join(l for l in cap.splitlines() if l.strip() not in ['"encoding/json"','"os"','"path/filepath"'])
    costs['files']['gotify/inline/observation']=loc(cap)
    return costs
def build():
    by=load_inline()
    assert len(by)==27
    recs=read('raw/cases.json')
    matrix=list(csv.reader(io.StringIO(Path('matrix.csv').read_text(encoding='utf-8-sig'))))
    with open('comparison.csv','w',encoding='utf-8-sig',newline='') as f:
        out=csv.writer(f)
        out.writerow(matrix[0][:6]+['进程内Go','进程内首个提示']+matrix[0][6:])
        for rec,orig in zip(recs,matrix[1:]):
            g=rec['group'];i=rec['id']; r=by.get((g,i))
            assert (g,i)==tuple(orig[:2])
            assert r is None and g=='delivery' or r['exit']==rec['want']
            rec['inline']=r['exit'] if r else None
            rec['inline_note']=r['first'] if r else ''
            out.writerow(orig[:6]+[{None:'不适用',0:'通过',1:'拦截'}[rec['inline']],rec['inline_note']]+orig[6:])
            obs=read('raw/observations/'+g+'/'+i+'.json')
            rec['command']=obs['commands']
            rec['actual']={p.stem:read(p) for p in sorted((Path(g)/'cases'/i).glob('*.json'))}
    costs=measure();save('raw/costs.json',costs)
    names=['group','id','title','want','strict','review','number','golden','local']
    extra=[{k:v for k,v in x.items() if k in names} for x in read('raw/files.json')]
    abl=[{k:v for k,v in x.items() if k in ('group','id','variant','strict')} for x in read('raw/ablations.json')]
    data=dict(rows=recs,ref={g:{p.stem:read(p) for p in sorted((Path(g)/'expect').glob('*.json'))} for g in groups},
              abl=abl,aux=extra,witness=read('delivery/witness/runs.json')[0],cost=costs)
    markup=Path('view.template').read_text()
    Path('replay.html').write_text(markup.replace('/*BUNDLE*/',json.dumps(data,ensure_ascii=False,separators=(',',':')).replace('<','\\u003c')))
if __name__=='__main__':
    build()
