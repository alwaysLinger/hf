"""Compare rules added after seeing errors; do not call this a blind validation."""
from pathlib import Path
import csv,json,tempfile,subprocess,sys,shutil
root=Path(__file__).resolve().parent
with tempfile.TemporaryDirectory() as td:
 d=Path(td)/'lint'
 shutil.copytree(root.parent/'lint',d,ignore=shutil.ignore_patterns('lint-run*','*.csv','evidence.json'))
 base=json.loads((d/'cases.json').read_text())
 more=json.loads((root/'extra.json').read_text())
 (d/'cases.json').write_text(json.dumps(base+more))
 shutil.copyfile(root/'third.go',d/'wider.go')
 shutil.copyfile(root.parent/'lint/wider.go',d/'rules.go')
 p=d/'rerun.py'
 p.write_text(p.read_text().replace("All 16:", "All 20:"))
 subprocess.run([sys.executable,'rerun.py'],cwd=d,check=True)
 evidence=json.loads((d/'evidence.json').read_text())
 with (d/'comparison.csv').open(encoding='utf-8-sig') as f:rows=list(csv.DictReader(f))
 assert len(rows)==20
 for k in ('ruleguard','wide','default','strict'):
  print(k,[(t,sum(x[k]==t for x in rows[:16]),sum(x[k]==t for x in rows[16:])) for t in ['TP','FN','FP','TN']])
 with (root/'extended.csv').open('w',newline='',encoding='utf-8-sig') as f:
  w=csv.writer(f);w.writerow(['name','audit','body','two_rules','three_rules','default','strict'])
  for x in rows:w.writerow(list(x.values()))
 (root/'extended.json').write_text(json.dumps(evidence,ensure_ascii=False,indent=2)+'\n')
