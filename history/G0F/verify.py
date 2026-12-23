"""Recheck archived inputs, outputs and scoring without a network connection or Go."""
from pathlib import Path
import json,sys,subprocess as sp,os,shutil,tempfile,csv
from collections import Counter
from score import validate, sig, read, summarize, groups, R
from assemble import load_inline,measure
if not __debug__:sys.exit('Python assertions disabled')
if (R/'MANIFEST.sha256').exists():validate('MANIFEST.sha256')
for name in ('freeze.sha256','extra/scope.sha256','extra/review.sha256'):validate(name)
validate('delivery/raw/initial.sha256','delivery')
for f in ('gotify/verify.py','newapi/verify.py','delivery/verify.py','gotify/inline/verify.py','newapi/inline/score.py','delivery/checkpoints.py','delivery/witness.py'):
    msg=sp.check_output([sys.executable,'-B',f],text=True,timeout=60)
    print(f,msg.strip().splitlines()[-1])
vers=read('raw/versions.json')
assert vers['go1.26.12']==vers['go1.27.0'] and len(vers['go1.26.12'])==47
for f,h in vers['go1.26.12'].items():assert sig(f)==h,f
a,b=[Path('raw/demo'+v+'.log').read_text().split('===== A.',1)[1] for v in ('126','127')]
assert a==b and a.count('as expected')==12
cases=read('raw/cases.json')
assert read('raw/scores.json')==summarize(cases)
by=load_inline()
for g in groups:
    plan=read(g+'/plan.json')
    records=[r for r in cases if r['group']==g]
    assert [{k:r[k] for k in plan[0]} for r in records]==plan
    for r in records:
        key=r['id']
        data=read('raw/observations/'+g+'/'+key+'.json')
        for p,h in data['inputs'].items():assert sig(p)==h,p
        assert data['result']==r
        cmd=data['commands']
        for z in ['local','golden','golden_rule','number','number_rule']:
            if z in r:assert r[z]==cmd[z]['rc']
        for z,o in zip(['first','rows'],cmd['strict']):assert r[z]==['pass','different','invalid'].index(o['outcome'])
        assert r['strict']==max(r['first'],r['rows'])
        assert r['want']==r['local']
        if g!='delivery':
            assert r['want']==r['review']==r['golden_rule']==r['number_rule']==by[g,key]['exit']
            assert r['strict']==r['golden']==r['number']
            assert (r['strict']!=r['want'])==(key=='wording')
            if r['strict']==1:
                rc=cmd['recheck']
                assert len(rc)==5 and rc[2]==r['changed']
                assert max(['pass','different','invalid'].index(v['outcome']) for v in rc[-2:])==r['review']
counts={g:[sum(r[k]==1 and r['want']==1 for r in cases if r['group']==g) for k in ('first','rows','strict')] for g in groups}
assert counts=={'gotify':[2,9,11],'newapi':[4,5,9],'delivery':[3,7,9]}
assert len(cases)==41 and len(by)==27
probe=read('raw/files.json')
assert len(probe)==38 and all(r['review']==r['want'] for r in probe)
assert Counter(r['want'] for r in probe)=={0:6,1:16,2:16}
invalid=[r for r in probe if r['want']==2]
assert [sum(v[k]==2 for v in invalid) for k in ('strict','local','golden')]==[16,11,2]
assert [sum(v[k]==0 for v in invalid) for k in ('strict','local','golden')]==[0,3,2]
assert all(r['number_rule']==r['want'] for r in probe if r['want']!=2)
assert [r['strict'] for r in read('raw/reference.json')]==[0,1,1,0]
abl=read('raw/ablations.json')
assert len(abl)==15*2+12*4+14*2
wanted={('gotify','stored'):4,('gotify','no_present'):10,('newapi','end_counts'):7,('newapi','end'):8,('newapi','counts'):8,('newapi','visible'):8,('delivery','end'):8,('delivery','no_effects'):6}
assert Counter((r['group'],r['variant']) for r in abl if r['want']==1 and r['strict']==1)==wanted
assert read('raw/costs.json')==measure()
with tempfile.TemporaryDirectory() as tmp:
    wd=Path(tmp)/'evidence'
    shutil.copytree(R,wd,ignore=shutil.ignore_patterns('__pycache__'))
    sp.run([sys.executable,'-B','assemble.py'],cwd=wd,check=True)
    for f in ('replay.html','comparison.csv','raw/costs.json'):assert sig(f)==sig(wd/f),f
print('Verified 41 cases, 27 in-process checks, 38 file probes, 106 projections, two Go scoring builds, replay and CSV.')
