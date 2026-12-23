"""Recheck the recorded evidence without a service, Python 3.9+. Run without -O."""
from pathlib import Path
import csv, json, statistics
if not __debug__:
    raise RuntimeError("run without -O")
lab=Path(__file__).resolve().parent
def read(path):return json.loads((lab/path).read_text())
def raw(path):return read('raw/'+path+'.json')
def same(a,b):return json.dumps(a,sort_keys=True)==json.dumps(b,sort_keys=True)
def passed(rows,n):
    assert len(rows)==n and all(same(x['actual'],x['expected']) for x in rows)
with (lab/'raw/effort.csv').open(encoding='utf-8-sig') as f:
    diffs=list(csv.DictReader(f))
counts=raw('counts')
assert len(counts)==6 and len(diffs)==6
php=read('php/observed/raw.json')['baseline']
oracle=[[x['status'],json.loads(x['raw']),x['content_type']]for x in php['requests']]
oracle+=[[x['status'],x['raw'],x['content_type']]for x in php['non_json']]
assert len(oracle)==53
for mode in ('manual','kit'):
    for name,n in [('run',33),('legacy',58),('migration',11)]:
        k=mode+'-'+name
        assert counts[k]==n
        passed(raw(k)['assertions'],n)
    legacy=[x['actual'] for x in raw(mode+'-legacy')['assertions'] if x['case'].startswith('json_') or x['case'] in ('truncated-json','trailing-object')]
    assert same(legacy,oracle)
    old_headers=read('before/headers-'+mode+'.json')
    assert len(old_headers)==53 and sum(r['exact'] for r in old_headers)==33
    ev=raw(mode+'-migration')['final']['events']
    assert len(ev)==5 and sorted(x['attempts'] for x in ev)==[0,0,1,1,1]
    assert all(x['done'] and x['delivered']for x in ev)
    passed(raw('fresh')[mode],6)
    prior=raw('address-'+mode+'-before')
    current=raw('address-'+mode)
    assert prior['exact_reads']==11 and current['exact_reads']==len(current['rows'])==14
    assert current['legacy_header_status']==400 and all(r['exact'] and r['get']==r['patch']==200 for r in current['rows'])
    assert len(current['bad_batches'])==4 and all(not any(r[k] for k in ['leads','events','accepted']) for r in current['bad_batches'])
    subset=[r for r in diffs if r['版本']==mode]
    assert [int(r['手写改动合计'])for r in subset]==([20,20,3] if mode=='manual' else [16,26,3])
    assert sum(int(r['注册增'])+int(r['注册删'])for r in subset)==(7 if mode=='manual' else 2)
    assert (lab/'ai/repair'/(mode+'.log')).read_text().count('--- FAIL: TestBehavior/')==4
    print(mode,'OK: 102 paired checks, 6 fresh checks, 53 PHP responses, migration, diffs')
for name,n in [('summary',[6,7]),('after',[8,8])]:
    rows=read('guard/'+name+'.json')['cases'][1:]
    assert len(rows)==8 and [sum(r[m]!='pass' for r in rows)for m in ['manual','kit']]==n
    assert all(r['before_gen_exit']==dict(build=0,test=1,check=1)for r in rows)
for name,n in [('v1',20),('v2',40),('repair',40)]:
    lines=(lab/'raw'/(name+'.log')).read_text()
    assert '--- FAIL:' not in lines and lines.count('--- PASS: TestBehavior/')==n
timing=raw('machine')
for p,s in timing['medians'].items():
    samples=[[x['total'] for x in timing['observations'] if x['phase']==p and x['mode']==m]for m in ('manual','kit')]
    assert [len(s)for s in samples]==[6,6]
    assert [round(statistics.median(a),2)for a in samples]==[s['manual'],s['kit']]
    assert round(statistics.median([round(b-a,2)for a,b in zip(*samples)]),2)==s['delta_median_ms']
assert (lab/'raw/repeat100.log').read_text().count('--- PASS: TestQueueConcurrentClaimsAndOrdering ')==100
assert '--- PASS: TestQueueSlowDeliveryTakeover ' in (lab/'raw/queue.log').read_text()
assert 'attempts=2 deliveries=1 done=true' in (lab/'raw/queue.log').read_text()
r=(lab/'raw/race.log').read_text().splitlines()
assert sum(x.startswith('ok  ') for x in r)==5 and not any('--- SKIP:' in x or 'FAIL' in x for x in r)
print('OK: guard before/after, AI tests, paired timing, 100 queue checks, process recovery, race logs')
