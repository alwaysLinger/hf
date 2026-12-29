"""Supplementary counterexample. Never merged into the 14 scored suites."""
import hashlib,sys,json
from pathlib import Path
from capture import record,project
from verify import check_trace,violated,sans_pid
if not __debug__:raise SystemExit("Enable assertions")
root=Path(__file__).resolve().parent
for line in (root/'witness/plan.sha256').read_text().splitlines():
    digest,path=line.split('  ',1)
    assert hashlib.sha256((root/path).read_bytes()).hexdigest()==digest
plan=json.loads((root/'witness/plan.json').read_text())
def check(raw):
    for name in ('accepted','violated'):
        item=plan[name]
        data=raw[name]
        check_trace(item['experiment'],item['steps'],data)
        assert data[-1]['tables']==plan['expected_end']
        assert data[1]['tables']['effects']==plan['expected_rollback_effects'][name]
        assert violated(data)==('ok' if name=='accepted' else 'after_rollback')
    a=project(raw['accepted'])
    b=project(raw['violated'])
    assert a['drain']==b['drain'] and a['rows'][1]==b['rows'][1]
    assert a['rows'][0]!=b['rows'][0]
if len(sys.argv)==3:
    binary=Path(sys.argv[1]).resolve()
    runs=[{name:record(binary,plan[name]['experiment'],plan[name]['steps']) for name in ('accepted','violated')} for _ in range(2)]
elif len(sys.argv)==1:
    runs=json.loads((root/'witness/runs.json').read_text())
else:raise SystemExit('usage: python3 -B witness.py [binary new_output_file]')
assert len(runs)==2
for raw in runs:check(raw)
for arm in ('accepted','violated'):assert sans_pid(runs[0][arm])==sans_pid(runs[1][arm])
if len(sys.argv)==3:
    with open(sys.argv[2],'x') as f:json.dump(runs,f,indent=2)
print('Both runs: six final tables identical, rollback effects 0 vs 1. Supplemental, not scored.')
