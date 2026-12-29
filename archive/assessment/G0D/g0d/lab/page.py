from pathlib import Path
import json
base=Path(__file__).resolve().parent.parent
def read(n):return json.loads((base/n).read_text())
feeds=read('raw/practical.json')
for row in feeds:
    for key,file in zip(('a','b'),row.pop('inputs')):
        row[key]=read(file)
data=dict(real=feeds,metrics=read('raw/metrics.json'),cases=read('raw/mutations.json'),pairs=read('product/testdata/cases.json'),queue=read('lab/queue/summary.json'))
assert len(data['cases'])==len(data['pairs'])==48
assert all(x['name']==y['mode']+'/'+y['case'] and x['want']==y['expected']for x,y in zip(data['pairs'],data['cases']))
page=(base/'lab/page.template.html').read_text()
(base/'dashboard.html').write_text(page.replace('@@DATA@@',json.dumps(data,ensure_ascii=False,separators=(',',':')).replace('<','\\u003c')))

