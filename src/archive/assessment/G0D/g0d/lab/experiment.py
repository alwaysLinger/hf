"""Reproducible offline experiment. No requests or credentials required."""
import json,sys,subprocess as sp,tempfile,os,csv,copy,shutil
from pathlib import Path
base=Path(__file__).resolve().parent
root=base.parent
os.chdir(root)
if not __debug__:raise RuntimeError('Do not use -O')
exe=str(Path(sys.argv[1]).resolve())
def read(p):return json.loads(Path(p).read_text())
def save(path,x):Path(path).write_text(json.dumps(x,ensure_ascii=False,indent=2)+'\n')
plan=read('lab/plan.json')
modes=['http','rows','drain']
tools=['jq','python','hfdiff']
from samples import make
def jq(mode,keys,x,y):
    values=[]
    for side,path in [('source',x),('target',y)]:
        p=sp.run(['jq','-cS','--arg','mode',mode,'--arg','keys',keys,'--arg','side',side,'-f','lab/compare.jq',path],capture_output=True,timeout=10)
        if p.returncode:
            assert p.stderr.startswith(b'jq: error (at '),p.stderr
            return 2
        values.append(p.stdout)
    return int(values[0]!=values[1])
def call(mode,keys,x,y):
    primary=[mode]+(['--key',keys] if mode!='http' else [])
    out={'jq':jq(mode,keys,x,y)}
    for tool,cmd in [('python',[sys.executable,'lab/baseline.py',*primary]),('hfdiff',[exe,*primary,'--paths'])]:
        p=sp.run([*cmd,x,y],capture_output=True,text=True,timeout=10)
        assert p.returncode in [0,1,2] and 'Traceback' not in p.stderr,(cmd,p)
        out[tool]=p.returncode
        if tool=='hfdiff':
            out['report']=json.loads(p.stdout)
            assert out['report']['outcome']==['pass','different','invalid'][p.returncode]
        else:out['python_message']=(p.stdout+p.stderr).strip()[:140]
    return out
observed=[]
with tempfile.TemporaryDirectory()as tmp:
    x,y=Path(tmp)/'a',Path(tmp)/'b'
    for mode in modes:
        for case,expect in plan[mode].items():
            a,b=make(mode,case);save(x,a);save(y,b)
            observed.append(dict(mode=mode,case=case,expected=expect,**call(mode,'tenant,id',x,y)))
save('raw/mutations.json',observed)
with open('raw/matrix.csv','w',encoding='utf-8-sig',newline='')as f:
    w=csv.writer(f);w.writerow(['模式','样例','期望','jq 规范化','Python 定制','hfdiff','首次诊断','首条路径（显式开启）'])
    for row in observed:
        d=next(iter(row['report']['details']),{})
        labels=['通过','差异','不可比']
        w.writerow([row['mode'],row['case'],*[labels[row[x]]for x in ['expected',*tools]],d.get('code',''),d.get('pointer','')])
metrics={'jq_version':sp.check_output(['jq','--version'],text=True).strip(),'python_version':sys.version.split()[0]}
for tool in tools:
    m={}
    for kind in (0,1,2):
        sub=[x for x in observed if x['expected']==kind]
        m[str(kind)]=[sum(x[tool]==i for x in sub)for i in range(3)]
    metrics[tool]=dict(matrix=m,exact=sum(x[tool]==x['expected']for x in observed),total=len(observed),missed=[x['mode']+'.'+x['case']for x in observed if x[tool]==0 and x['expected']!=0])
    print(tool,metrics[tool])
save('raw/metrics.json',metrics)
assert all(x['expected']==x['hfdiff']for x in observed)
def smoke(name,mode,folder,pair,want,key='tenant,id'):
    x,y=[folder+'/'+k+'.json'for k in pair]
    result=call(mode,key,x,y)
    report=result['report']
    assert result['hfdiff']==int(want>0)and report['issues']==want,(name,report)
    return dict(name=name,mode=mode,inputs=[x,y],**result)
samples=[]
for n,m,pair,count in [
    ('legacy-original','http',('php','go-old'),20),
    ('legacy-fixed','http',('php','go-kit'),0),
    ('legacy-adapter','http',('php','go-route'),0),
    ('stored-keys','rows',('php-state','go-state'),0),
    ('pending-events','drain',('pending','drained'),0),
    ('default-client','rows',('keys-want','keys-standard'),3),
    ('strict-escape','rows',('keys-want','keys-segment'),1),
    ('encoded-route','rows',('keys-want','keys-encoded'),0),
    ('old-route-after-patch','rows',('keys-standard','keys-regression'),0)]:
    samples.append(smoke(n,m,'raw/bridge',pair,count))
for state,n in [('stuck',5),('ok',0)]:
    samples.append(smoke('stock-'+state,'drain','lab/queue',('stock-in','stock-'+state),n,'sku,revision'))
for svc,target in read('lab/hosts/plan.json').items():
    for label,n in [('b',0),('drift',1)]:
        sample=smoke(svc+'-'+label,'http','lab/hosts',(svc+'-a',svc+'-'+label),n)
        rows=read(sample['inputs'][0])
        assert [x['case']for x in rows]==target['cases'] and [x['status']for x in rows]==target['statuses']
        assert [rows[x['source']-1]['case']for x in sample['report']['details']]==(target['drift_cases']if n else [])
        if n:assert sample['report']['details'][0]['code']=='response_body'
        samples.append(sample)
save('raw/practical.json',samples)
for s in samples:print(s['name'],s['report']['source_rows'],s['report']['issues'],[x.get('pointer','-') for x in s['report']['details']][:3])
print('OK')
