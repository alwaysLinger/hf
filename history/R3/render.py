"""Build the standalone calculator from the current csv assumptions, Python 3.10+."""
import json
from pathlib import Path
import argparse
import sys
from model import data, ROOT
from estimate import calculate
p=argparse.ArgumentParser()
p.add_argument('--out',type=Path,default=Path('trial.html'))
args=p.parse_args()
rows=calculate()
packages=[{k:str(r.get(k,"")) for k in rows[0]} for r in rows]
template=(ROOT/'calc3.html').read_text(encoding='utf-8')
def encode(v):return json.dumps(v,ensure_ascii=False).replace('<',r'\u003c')
html=template.replace('__RAW__',encode(data)).replace('__WBS__',encode(packages))
args.out.write_text(html,encoding='utf-8')
print(args.out)
