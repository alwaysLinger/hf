"""Confirm the supplied capture has the intended perturbation, independent of the detectors."""
from pathlib import Path
from copy import deepcopy
import sys,json,hashlib
base=Path(__file__).resolve().parent
root=Path(sys.argv[1]) if len(sys.argv)>1 else base
def expect(ok,name):
    if not ok: raise SystemExit('unexpected result: '+name)
for fn in ['freeze.sha256','inputs.sha256']:
    for row in (base/fn).read_text().splitlines():
        digest,path=row.split('  ',1)
        expect(hashlib.sha256((base/path).read_bytes()).hexdigest()==digest,path)
def read(folder,name):return json.loads((folder/(name+'.json')).read_text())
plan=read(base,'plan')
expected_http=read(base/'expect','http')
expected_rows=read(base/'expect','rows')
expect({p.name for p in (root/'cases').iterdir()}=={x['id'] for x in plan},'ids')
for item in plan:
    key=item['id']
    d=root/'cases'/key
    http=read(d,'http')
    rows=read(d,'rows')
    want=deepcopy(expected_rows)
    db,callbacks=[v['items'] for v in want]
    if key=='original':
        callbacks.insert(2,dict(id=0,app=2,text='plugin-fail',user=1,present=False))
    elif key=='skip':
        for group in (db,callbacks):
            del group[2]
            group[-1]['id']=3
    elif key=='early':callbacks[2]['present']=False
    elif key=='wrongid':callbacks[2]['id']=2
    elif key=='duplicate':callbacks.insert(2,callbacks[2])
    elif key=='drop':del callbacks[2]
    elif key=='recipient':callbacks[2]['user']=99
    elif key=='reorder':callbacks[1:3]=callbacks[2:0:-1]
    elif key=='body':db[2]['text']='changed'
    elif key=='roworder':want.reverse()
    expect(rows==want,key+' rows')
    ref=deepcopy(expected_http)
    if key=='jsonorder':expect(http[0]['raw']!=ref[0]['raw'],'json keys actually reordered')
    for rec in ref+http:rec['raw']=json.loads(rec['raw'])
    if key=='httpcode':ref[2]['status']=200
    if key=='httpbody':ref[0]['raw']['id']=99
    if key=='wording':ref[2]['raw']['errorDescription']='backend temporarily unavailable'
    expect(http==ref,key+' http')
    for run in ['first','repeat']:
        log=(root/'raw'/(key+'.'+run+'.log')).read_text()
        attempts='hello http-fail before plugin-fail '+('' if key=='skip' else 'resume ')+'barrier'
        signal=f'case={key} attempted=[{attempts}] callback_count={len(callbacks)} barrier=received'
        expect(signal in log and '--- PASS: TestProbe' in log,key+' log')
print('OK',len(plan),'cases with DB, notification sequence, callback visibility and response controls')
