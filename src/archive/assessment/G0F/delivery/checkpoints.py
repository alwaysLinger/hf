"""Ablate the rollback snapshot. Reads the captured data without changing it."""
import subprocess,sys,json,tempfile
from pathlib import Path
if not __debug__: raise SystemExit('Assertions must be enabled')
root=Path(__file__).resolve().parent
def load(p): return json.loads(p.read_text())

def call(binary,kind,left,right):
    r=subprocess.run([binary,kind,'--key','case','--paths',left,right],
                     stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True,timeout=10)
    diagnosis=json.loads(r.stdout)
    assert not r.stderr and r.returncode in (0,1)
    assert diagnosis['outcome']==('pass','different')[r.returncode]
    return dict(exit=r.returncode,verdict=diagnosis)

def compare(binary,case_root):
    with tempfile.TemporaryDirectory() as d:
        tmp=Path(d)
        def end_only(directory):
            items=[r for r in load(directory/'rows.json') if r['case']=='end']
            assert len(items)==1
            path=tmp/(directory.name+'.json')
            path.write_text(json.dumps(items))
            return path
        left=root/'expect'
        result=[]
        for row in load(root/'plan.json'):
            right=case_root/'cases'/row['id']
            a=call(binary,'drain',left/'drain.json',right/'drain.json')
            b=call(binary,'rows',end_only(left),end_only(right))
            c=call(binary,'rows',left/'rows.json',right/'rows.json')
            result.append(dict(id=row['id'],want=row['want'],drain=a,end=b,both=c))
        return result

if len(sys.argv) not in (1,3,4):raise SystemExit('usage: python3 -B checkpoints.py [binary output [case_root]]')
case_root=Path(sys.argv[3]).resolve() if len(sys.argv)==4 else root
data=compare(Path(sys.argv[1]).resolve(),case_root) if len(sys.argv)>1 else load(root/'raw'/'checkpoints.json')
plan=load(root/'plan.json')
assert [(r['id'],r['want']) for r in data]==[(r['id'],r['want']) for r in plan]
for row in data:
    for key in ('drain','end','both'):
        out=row[key]
        assert out['exit'] in (0,1) and out['verdict']['outcome']==('pass','different')[out['exit']]
    assert max(row['drain']['exit'],row['both']['exit'])==row['want']
    assert (max(row['drain']['exit'],row['end']['exit'])!=row['want'])==(row['id']=='rollback-leak')
for k in ('drain','end','both','drain+end','drain+both'):
    caught=[r['id'] for r in data if any(r[x]['exit'] for x in k.split('+'))]
    print(k,len(caught),caught)
assert {r['id'] for r in data if r['drain']['exit']}=={'missing-receipt','no-resume','missed-claim'}
final={'missing-receipt','no-effect','twice','wrong-job','orphan','no-index'}
assert {r['id'] for r in data if r['end']['exit']}==final
assert {r['id'] for r in data if r['both']['exit']}==final|{'rollback-leak'}
if len(sys.argv)>=3:
    with open(sys.argv[2],'x') as f: print(json.dumps(data,indent=2),file=f)
