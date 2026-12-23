"""Verify recorded G0-D evidence. Standard library only, no services required."""
from pathlib import Path
import hashlib,json,csv,sys,subprocess as sp,os
if not __debug__:raise RuntimeError("Use Python without -O")
root=Path(__file__).resolve().parent.parent
os.chdir(root)
def get(p):return json.loads(Path(p).read_text())
def eq(a,b):return json.dumps(a,sort_keys=True)==json.dumps(b,sort_keys=True)
def digest(path):return hashlib.sha256(Path(path).read_bytes()).hexdigest()
for line in Path('preflight.sha256').read_text().splitlines():
    h,p=line.split('  ',1);assert digest(p)==h
cases=get('product/testdata/cases.json')
values=get('raw/mutations.json')
control=get('raw/metrics.json')
plan=get('lab/plan.json')
from samples import make
assert len(cases)==len(values)==sum(map(len,plan.values()))==48
assert len({v['mode']+'/'+v['case'] for v in values})==48
for c,v in zip(cases,values):
    m,n=v['mode'],v['case']
    assert c['name']==m+'/'+n and c['want']==plan[m][n]==v['expected']==v['hfdiff']
    assert eq(make(m,n),[c['left'],c['right']])
    assert v['report']['outcome']==['pass','different','invalid'][v['hfdiff']]
for t in ('jq','python','hfdiff'):
    grid={str(kind):[sum(x['expected']==kind and x[t]==code for x in values)for code in range(3)]for kind in range(3)}
    assert grid==control[t]['matrix']
    assert sum(grid[str(i)][i] for i in range(3))==control[t]['exact']==(29 if t=='jq'else 48)
with Path('raw/matrix.csv').open(encoding='utf-8-sig')as f:
    tab=list(csv.reader(f))[1:]
    assert len(tab)==48
    for row,v in zip(tab,values):
        assert row[:6]==[v['mode'],v['case']]+[['通过','差异','不可比'][v[t]]for t in ['expected','jq','python','hfdiff']]
print('OK 48 controlled cases, 3 methods, 144 classifications and CSV')
checks=get('raw/practical.json')
assert len(checks)==15
for item in checks:
    assert item['hfdiff']==item['python']==item['jq']
    assert [len(get(f))for f in item['inputs']]==[item['report']['source_rows'],item['report']['target_rows']]
byname={x['name']:x['report']for x in checks}
for k,ptr in [('newapi','/raw/data/0/items/1'),('gotify','/raw/messages/1/title')]:
    d=byname[k+'-drift']
    assert d['issues']==1 and d['details'][0]['pointer']==ptr
    assert byname[k+'-b']['issues']==0
sp.run([sys.executable,'-B','lab/hosts/verify.py'],check=True)
def bridge(k):return get('raw/bridge/'+k+'.json')
for name,total in [('go-old',20),('go-kit',0),('go-route',0)]:
    a,b=bridge('php'),bridge(name)
    assert len(a)==len(b)==53
    assert sum(x['content_type']!=y['content_type'] for x,y in zip(a,b))==total
    for x,y in zip(a,b):
        assert all(x[k]==y[k]for k in ('method','case','body','path','status'))
        if x['content_type'].startswith('application/json'):assert eq(json.loads(x['raw']),json.loads(y['raw']))
        else:assert x['raw']==y['raw']
assert len(bridge('php-state'))==len(bridge('go-state'))==14
assert sorted(bridge('php-state'),key=lambda x:(x['tenant'],x['id']))==sorted(bridge('go-state'),key=lambda x:(x['tenant'],x['id']))
assert len(bridge('drained'))==5 and sorted(x['attempts'] for x in bridge('drained'))==[0,0,1,1,1]
assert all(x['done']and x['receipts']==1 for x in bridge('drained'))
want=bridge('keys-want')
assert [r['id'] for r in want]==get('lab/special.json') and len(want)==19
for n,ids in [('standard',['/','.','..']),('segment',['/']),('encoded',[])]:
    out=bridge('keys-'+n)
    assert len(out)==19 and [b['id']for a,b in zip(want,out)if not eq(a,b)]==ids
assert eq(bridge('keys-standard'),bridge('keys-regression'))
print('OK 15 paired samples, HTTP payloads/headers, 14 stored keys, 5 events and 19 special keys')
q=get('lab/queue/summary.json')
assert q['restored_source_identical'] and q['source_before']==q['source_after']
assert q['block']['false_nil_while_pending']==3 and q['reopen']['pending']==2 and q['recover']['pending']==0
assert q['collision']['mysql_errno']==1062 and [r['revision']for r in q['gap']['receipts']]==[2,1]
assert q['pending_after_detach']==0 and q['records_after_detach']==3
s=get('lab/starter/summary.json')
assert all(x['inside_build'] and not x['outside_build'] for x in s['raw'].values())
assert len(s['standalone'])==2
for trial in s['standalone']:
    assert [trial[k] for k in ('files','original_tests','updated_tests','rules_only_tests')]==[13,21,22,22]
    assert trial['exit']['remaining_external_modules']==0
for mode in ('one','two'):
    for kind,n in [('run',33),('legacy',58),('migration',11)]:
        test=get(f'raw/standalone/{mode}-{kind}.json')['assertions']
        assert len(test)==n and all(eq(x['actual'],x['expected']) for x in test)
print('OK queue and starter withdrawal, each exported module 102/102')
for v in ['126','127']:
    s=Path('raw/install-'+v+'.log').read_text()
    assert s.count('8 smoke checks OK')==2 and 'Matching independent builds' in s and 'Downloaded module files: 0' in s
assert 'PASS' in Path('raw/fuzz.log').read_text()
assert Path('raw/race.log').read_text().startswith('ok')
r=Path('raw/trial/retest.log').read_text()
assert '"/raw/order/items/0/price"' in r and 'duplicate_key' in r
print('OK local installation, handoff, unit, race and short fuzz results')

