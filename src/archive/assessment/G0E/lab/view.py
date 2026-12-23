"""Build a portable offline evidence explorer from collected records."""
from pathlib import Path
import json, re
base=Path(__file__).resolve().parents[1]
def read(p):return (base/p).read_text()
def load(p):return json.loads(read(p))
records=load('graph/results.json')['records']
for rec in records:
    for name in ('generated','manual'):
        if 'id' not in rec[name]:continue
        f='graph/raw/'+rec['id']+'-'+name
        rec[name].update(log=read(f+'.log'),patch=read(f+'.patch'))
    rec['output']=read('graph/raw/'+rec['id']+'-output.patch')
go=dict(re.findall(r'=== RUN   TestStepParity/(\S+)\n\s+aspect_test.go:\d+: (.+)',read('raw/core-race.log')))
assert len(go)==12
php=load('lab/aspect/raw/woven.json')['cases']
for path in ('outer','step'):
    for state in ('ok','abort'):
        ref='container.'+('self' if path=='outer' else 'direct')+'.'+('ok' if state=='ok' else 'throw')
        k=path+'/'+state
        expected=' '.join(php[ref]['trace'])
        assert expected==go['injected/'+k]
        assert (expected==go['wrapper/'+k])==(path=='step')
        go['php/'+k]=expected
data=dict(graph=records,outbox=load('lab/outbox/raw/first.json'),hosts=load('hosts/summary.json')['hosts'],go=go)
data.update(real={app+'-'+phase:load('lab/real/raw/'+app+'-'+phase+'.json') for app in ['gotify','newapi'] for phase in ['plain','wrapped','removed']},guard=read('lab/real/supplement/guard.diff'),repair=[load('lab/real/supplement/'+arm+'.json') for arm in ['original','guard']],ai=load('ai/result.json'),briefs=load('ai/briefs.json'))
for a in data['ai']:a['source']=read('ai/answers/'+a['trial']+'.go.txt')
markup=read('lab/view.template')
(base/'replay.html').write_text(markup.replace('/*JSON*/',json.dumps(data,ensure_ascii=False,separators=(',',':')).replace('<','\\u003c')))
print('Built 19 scenarios, 18 DB snapshots, 7 middleware traces and 4 pairs of AOP traces.')
