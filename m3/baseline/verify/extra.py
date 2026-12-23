"""Independent pipeline and driver-pool checks. No external database involved."""
from assembly import *
import sys
out=Path(sys.argv[1]).resolve()
out.mkdir(parents=True)
ref=ROOT/'evidence/primary/extra'
file=ROOT/'pipeline/probe.php.inc'
fingerprint=hashlib.sha256(file.read_bytes()).hexdigest()
(out/'fixture.sha256').write_text(fingerprint+'\n')
if '--offline' in sys.argv:
    check((ref/'fixture.sha256').read_text().strip()==fingerprint,'pipeline PHP input changed')
    a=json.loads((ref/'php.json').read_text())
else:
    a=json.loads(run(PHP_FLAGS+[file,AUTOLOAD]))
b=json.loads(run(['go','run','./pipeline/cmd/probe']))
save(out/'php.json',a);save(out/'go.json',b)
check(len(a)==16 and len({v['case'] for v in a})==16 and typed(a)==typed(b),'pipeline mismatch')
with tempfile.TemporaryDirectory() as wd:
    src=ROOT/'pipeline/pipeline.go'
    target=Path(wd)/'reverse.go'
    overlay=Path(wd)/'overlay.json'
    target.write_text(src.read_text().replace('slices.Backward(p.pipes)','slices.All(p.pipes)'))
    save(overlay,{'Replace':{str(src):str(target)}})
    bad=json.loads(run(['go','run','-overlay='+str(overlay),'./pipeline/cmd/probe']))
    check([v['case'] for v in bad]==[v['case'] for v in a],'unexpected mutant cases')
    changed=[x['case'] for x,y in zip(a,bad) if typed(x)!=typed(y)]
    check(changed,'undetected order mutation')
    save(out/'reversed.json',dict(changed=changed,observations=bad))
pool=json.loads(run(['go','run','-race','./poolcheck/cmd/probe']))
save(out/'driver-pool.json',pool)
check([v['next_tenant_seen'] for v in pool]==['','alice'],'pool isolation')
save(out/'summary.json',dict(pipeline=16,changed=changed,pool='driver stub only'))
print('pipeline and driver pool verified',len(changed),'pipeline changes')
