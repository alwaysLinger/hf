"""Verify that failures are deliberate assertion failures, not setup or timeout errors."""
import csv,sys,json,hashlib
from pathlib import Path
here=Path(__file__).resolve().parent
d=Path(sys.argv[1]) if len(sys.argv)>1 else here/'raw'
def src(name):
    return (here.parent/(name+'.go.in')).read_text()
cap=src('capture').split('func export(')[0]
cap=''.join(x for x in cap.splitlines(True) if x.strip() not in ('"encoding/json"','"os"','"path/filepath"'))
scenario=src('scenario').replace('export(t, "http", calls)\n\texport(t, "rows", rows)','check(t, calls, rows)')
source={'zz_check_test.go':(here/'check.go.in').read_text(),'zz_capture_test.go':cap,
        'zz_scenario_test.go':scenario,'zz_fault_test.go':src('fault'),'../plugin/zz_probe.go':src('bridge')}
provided={name:digest for digest,name in (r.split('  ',1) for r in (d/'inputs.sha256').read_text().splitlines())}
if provided!={k:hashlib.sha256(v.encode()).hexdigest() for k,v in source.items()}:
    raise SystemExit('source mismatch')
plan=json.loads((here.parent/'plan.json').read_text())
records=list(csv.DictReader((d/'results.tsv').open(),delimiter='\t'))
if [r['id'] for r in plan]!=[r['id'] for r in records]:raise SystemExit('different case ids')
if sum(r['want'] for r in plan)!=11 or len(records)!=15:raise SystemExit('unexpected count')
for p,r in zip(plan,records):
    key=p['id']
    text=(d/(key+'.log')).read_text()
    if r['program']!=(key if key in ('original','skip') else 'guard') or int(r['exit'])!=p['want']:
        raise SystemExit(key+' unexpected status')
    if f'case={key} ' not in text or 'barrier=received' not in text or 'panic:' in text or 'DATA RACE' in text:
        raise SystemExit(key+' incomplete fixture')
    marks=[s.strip() for s in text.splitlines() if 'contract:' in s]
    outcome='FAIL' if p['want'] else 'PASS'
    if len(marks)!=p['want'] or '--- '+outcome+': TestProbe' not in text or not text.strip().endswith(outcome):
        raise SystemExit(key+' missing verdict')
print('OK 15/15 in-memory checks, 4 passes and 11 explicit contract failures')
