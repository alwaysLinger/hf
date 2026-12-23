"""Outer scoring only. No expected result is passed to the application test."""
from pathlib import Path
import csv, os, re, json, subprocess, sys

if not __debug__:
    sys.exit("Enable assertions")
here=Path(__file__).resolve().parent
out=Path(sys.argv[1]) if len(sys.argv)>1 else here/'raw'
run=len(sys.argv)>2
plan=json.loads((here.parent/'plan.json').read_text())
if not run:
    with (out/'summary.csv').open() as f:
        saved=list(csv.DictReader(f))
first={'false_ok':'closed/body','wrong_message':'bad/body','wrong_code':'bad/status',
       'retry_reject':'repeat/body','hard_delete':'first/physical','skip':'first/visible',
       'wrong_target':'last/visible','converge':'first/visible','leak':'closed/visible'}
rows=[]
assert len(plan)==12 and set(first)=={x["id"] for x in plan if x["want"]==1}
for i,p in enumerate(plan):
    k=p['id']
    logfile=out/(k+'.log')
    if run:
        proc=subprocess.run([sys.argv[2],'-test.run=^TestDeleteContract$','-test.v','-test.count=1','-test.timeout=30s'],
                            env=dict(os.environ,SOFT_CASE=k),stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True,timeout=40)
        logfile.write_text(proc.stdout)
        status=proc.returncode
    else:
        status=int(saved[i]['exit'])
    log=logfile.read_text()
    marks=re.findall(r'step=(\w+) check=(\w+)',log)
    where='/'.join(marks[0]) if marks else ''
    assert status==p["want"] and where==first.get(k,''), (k,status,where)
    assert ('--- '+("FAIL" if status else "PASS")+': TestDeleteContract ') in log and 'panic:' not in log and '--- SKIP:' not in log
    row=dict(id=k,want=str(p['want']),exit=str(status),first=where)
    rows.append(row)
    print(k,status,where)
if run:
    with (out/'summary.csv').open('w',newline='') as f:
        writer=csv.DictWriter(f,fieldnames=list(rows[0]))
        writer.writeheader()
        writer.writerows(rows)
else:
    assert rows==saved
print('12/12 expected verdicts. 3 pass, 9 rejected.')
