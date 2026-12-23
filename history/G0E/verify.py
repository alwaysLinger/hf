"""Offline review of the preserved evidence archive. No network or Go required."""
import csv,hashlib,json,os,re,subprocess,sys,tempfile,shutil
from pathlib import Path
if not __debug__:raise SystemExit('Run without -O')
root=Path(__file__).resolve().parent
os.chdir(root)
def read(path):return Path(path).read_text()
def load(p):return json.loads(read(p))
def run(*args):return subprocess.check_output([sys.executable,'-B',*args])
for f in ['MANIFEST.sha256','ai/freeze.sha256','ai/answers.sha256']:
    if not Path(f).is_file() and f.startswith('MANIFEST'):continue
    lines=read(f).splitlines()
    for line in lines:
        expected,path=line.split('  ',1)
        assert hashlib.sha256(Path(path).read_bytes()).hexdigest()==expected,path
    print('OK',f,len(lines))
for name in ('aspect','event','outbox'):
    d='lab/'+name+'/'
    assert json.loads(run(d+'verify.py'))==load(d+'summary.json')
    print('OK',d)
for script in ('verify.py','verify-repair.py'):
    print(run('lab/real/'+script).decode().strip())
for go in ('go1.26.12','go1.27.0'):
    d=load('lab/existing/raw/'+go+'/summary.json')
    assert go in d['go'] and (go!='go1.27.0' or d==load('lab/existing/summary.json'))
    w={r['case']:r for r in d['wire']};x={r['case']:r for r in d['fx']}
    for k in ['missing','duplicate','cycle','wrong_type','same_type']:
        assert w[k]['stage']=='generate' and x[k]['stage']=='new' and x[k]['validate']=='rejected'
    assert w['swapped']['stage']==x['swapped']['stage']=='behavior'
    assert d['wire_stale']['wire_diff']=='different' and d['fx_named']['named_swapped']['run']['stage']=='behavior'
    print('OK',go,'Wire & Fx')
with tempfile.TemporaryDirectory() as t:
    for p in ['hosts','core','lab','graph','ai','raw']:shutil.copytree(p,Path(t)/p)
    print(run(str(Path(t)/'hosts/verify.py')).decode().strip())
    assert load(Path(t)/'hosts/summary.json')==load('hosts/summary.json')
    run(str(Path(t)/'lab/view.py'))
    assert read(Path(t)/'replay.html')==read('replay.html')
    print('OK replay')
def lines(x,pat):return len(re.findall(pat,x,re.M))
for arm in ('guide','control'):
    answers=[s for s in load('ai/result.json') if s['trial'].endswith('-'+arm)]
    assert len(answers)==3 and sum(t['passed'] for t in answers)==39
    for trial in answers:
        key=trial['trial']
        assert trial['first_pass'] and trial['stale_before'] and trial['passed']==trial['expected']
        assert hashlib.sha256(Path('ai/answers/'+key+'.go.txt').read_bytes()).hexdigest()==trial['raw_sha256']
        assert lines(read('ai/raw/'+key+'.log'),r'--- PASS: TestHidden/')==trial['passed']
    print('OK AI',arm)
x=load('graph/results.json')
records=x['records']
table=list(csv.reader(Path('graph/matrix.csv').read_text(encoding='utf-8-sig').splitlines()))
assert len(records)==len(table)-1==19
for r,d in zip(records,table[1:]):
    assert d[:5]==[r['id'],r['group'],r['title'],r['manual']['stage'],r['generated']['stage']]
    for name in ['manual','generated']:
        side=r[name]
        if 'id' not in side: continue
        log=read('graph/raw/'+side['id']+'-'+name+'.log')
        expected=[0]
        if name=='generated':
            expected.extend([side['old_build'],side['old_test'],side['old_check'],side['gen']])
            if not side['gen']:expected.extend([0,0])
        expected.extend([side.get('build'),side.get('test')])
        assert [int(c) for c in re.findall(r'^exit=(\d+)$',log,re.M)]==[a for a in expected if a!=None],r['id']
        if side['stage']=='行为':assert '--- FAIL:' in log and '[build failed]' not in log,r['id']
fail=[r for r in records if r['group']=='行为']
assert len(fail)==8 and all(r['manual']['stage']==r['generated']['stage']=='行为' for r in fail)
assert [r['id'] for r in fail if r['generated']['old_test']==0]==['order','omitted']
ext=[r for r in records if r['group']=='扩展']
assert [sum(r[k][u]['total'] for r in ext) for k,u in [('manual','user'),('generated','user'),('generated','churn')]]==[64,55,48]
assert [z['rc'] for z in load('lab/component/trace.json')]==[0,0,1,0,1,1,0,0,1,0,0]
log=read('raw/core-race.log')
assert 'DATA RACE' not in log and 'FAIL' not in log
for k,n in [('TestStepParity',12),('TestLifetime',8),('TestCallBoundary',3),('TestInMemory/manual',19),('TestInMemory/generated',19)]:
    assert lines(log,'--- PASS: '+k+'/')==n,k
assert read('raw/compat.log').count(hashlib.sha256(Path('core/zz_wire.go').read_bytes()).hexdigest())==2
print('OK graph, changes, local component, lifecycle, AOP, standalone contracts, compatibility')
print('All archived evidence checks passed.')
