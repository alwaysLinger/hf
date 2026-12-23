"""Supplementary cross-check: original method names and one edit per invocation of txbypass."""
from static import local,expand,ROOT
from pathlib import Path
from s1 import variants as a
from holdout import replay as b
import sys,hashlib,json,tempfile,time,subprocess,re
arc1,arc2,tools,out=map(lambda v:Path(v).resolve(),sys.argv[1:5])
out.mkdir(exist_ok=False,parents=True)
rows=[]
for id,mod,arc,package in [('s2',b,arc2,'./database'),('s1',a,arc1,'./model')]:
 with tempfile.TemporaryDirectory() as d:
  root=b.extract(d,arc) if id=='s2' else expand(arc,Path(d))
  target=root/mod.TARGET
  orig=target.read_bytes()
  for c in mod.CASES:
   key=c[0]; data=mod.variant(orig,c); target.write_bytes(data)
   start=time.monotonic()
   r=subprocess.run(['go','vet','-vettool='+str(tools/'txbypass'),package],env=local(),cwd=root,text=True,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,timeout=300)
   seconds=round(time.monotonic()-start,4)
   txt=r.stdout.replace(str(root),'SOURCE').replace(str(Path.home()),'HOME')
   assert r.returncode==0 or (r.returncode==1 and 'bypasses' in txt and 'signal: killed' not in txt),(key,txt[-600:])
   hits=[line for line in txt.splitlines() if str(mod.TARGET)+':' in line and 'bypasses' in line]
   rows.append(dict(id=key,sha=hashlib.sha256(data).hexdigest(),exit=r.returncode,hits=hits,log=txt,seconds=seconds))
   (out/'tx.json').write_text(json.dumps(rows,ensure_ascii=False,indent=2))
   print(key,len(hits),seconds,flush=True)
  target.write_bytes(orig)
