import json, csv, difflib
from pathlib import Path
base=Path(__file__).resolve().parent
root=base.parent
def read(x):return json.loads((base/x).read_text())
trace=read('php/observed/raw.json')['baseline']
cases=trace['requests']+trace['non_json']
modes=['manual','kit']
def getdiff(m,v):
    def src(n,f):
        return (base/f'ai/snapshots/v{n}'/m/f).read_text().splitlines()
    filename='routes.txt' if m=='kit' else 'routes.go'
    return [[x for x in difflib.ndiff(src(v-1,f),src(v,f)) if x[:1] in ('+','-')]for f in [filename,'rules.go']]
items={}
for m in modes:
    leg=read('raw/'+m+'-legacy.json')['assertions']
    pairs=[r for r in leg if r['case'].startswith('json_') or r['case'] in ['truncated-json','trailing-object']]
    assert len(pairs)==len(cases)==53
    items[m]=dict(legacy=[r['actual'] for r in pairs],changes=[getdiff(m,v) for v in (1,2)],
        before=read('raw/address-'+m+'-before.json'),events=read('raw/'+m+'-run.json')['final']['events'],address=read('raw/address-'+m+'.json'))
guard=[read(f'guard/{x}.json')['cases'][1:]for x in ['summary','after']]
data=dict(items=items,cases=cases,guard=guard,machine=read('raw/machine.json')['medians'])
page=(base/'dashboard.template.html').read_text().replace('@@DATA@@',json.dumps(data,ensure_ascii=False).replace('</','<\\/'))
(root/'dashboard.html').write_text(page)
