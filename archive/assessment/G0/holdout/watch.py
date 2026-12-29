"""Independent observation arm: use the fixed template, and compare with the archived oracle."""
from pathlib import Path
import argparse, csv, json, re, subprocess, sys, tempfile, time
sys.dont_write_bytecode = True
from replay import HERE, SHA, COMMIT, CASES, TARGET, ORIGINAL_SHA, ENV, sha, extract, variant

FREEZE = 'c2833e78f3a279508465737341c01a8f4e593b80ac2073957fc032670476d92a'
TEMPLATE = 'bfdbaeb5a3b0d08cd3431dfbccc4ac079d6be2638bf69219fd14b878486d6517'
EXPECT = '9647d3ff131cd29573dc08b1223efe4b6008f7da8a1b770dc170b43dcb0c3b2a'
ORACLE = '04565a93deae153164623d00d90ec144f0d362e16db592743e42a53ca4e0be00'

def check(valid, message):
    if not valid:
        raise RuntimeError(message)

def prepare():
    code=(HERE.parent/'tools/watch.go.in').read_bytes()
    oracle=(HERE/'oracle.go.in').read_bytes()
    check(sha((HERE.parent/'freeze.sha256').read_bytes())==FREEZE, 'freeze.sha256 mismatch')
    check(sha(code)==TEMPLATE and code.count(b'REPLACEPKG')==1,'watch template changed')
    check(sha(oracle)==ORACLE and sha((HERE/'cases.json').read_bytes())==EXPECT,'S2 fixture changed')
    insertion=b'err = d.CreateApplication(item)'
    check(oracle.count(insertion)==1 and oracle.count(b'import (')==1,'S2 site mismatch')
    alternate=oracle.replace(b'import (',b'import (\n\t"os"',1).replace(
        insertion,b'if os.Getenv("G0_OBSERVE") == "1" { g0Watch(t, db, "applications") }\n\t\t\t'+insertion,1)
    return alternate,code.replace(b'REPLACEPKG',b'database')

def compare(tmp,archive,out):
    out.mkdir(exist_ok=True,parents=True)
    oracle,watcher=prepare()
    baseline=json.loads((HERE/'runtime.json').read_text(encoding='utf-8'))
    match={x['id']:x for x in baseline['cases']}
    check(baseline['archive_sha256']==SHA and baseline['commit']==COMMIT and
          baseline['cases_sha256']==EXPECT and baseline['oracle_sha256']==ORACLE,'runtime.json mismatch')
    pkg=extract(tmp,archive)
    target=pkg/TARGET
    old=target.read_bytes()
    test=pkg/'database/g0_create_application_test.go'
    observer=pkg/'database/g0_watch_test.go'
    check(not test.exists() and not observer.exists(), 'preexisting fixture')
    snap=lambda:{str(x.relative_to(pkg)):sha(x.read_bytes()) for x in pkg.rglob('*') if x.is_file()}
    start=snap()
    # Reuse the Go module cache from replay.py without downloading new modules during observation.
    env={k:ENV[k] for k in ('PATH','HOME','GOCACHE','GOMODCACHE','GOPATH','GOROOT','TMPDIR',
                             'CGO_ENABLED','GOWORK','GOTOOLCHAIN','GOFLAGS','GOMAXPROCS','GOMEMLIMIT') if k in ENV}
    env.update(GOPROXY='off',GOENV='off')
    def call(cmd,folder=pkg,enable=False,permitted=(0,)):
        tic=time.monotonic()
        p=subprocess.run(cmd,cwd=folder,env={**env,'G0_OBSERVE':str(int(enable))},
                         stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True,timeout=300)
        stdout=p.stdout.replace(str(tmp),'<temp>').replace(str(Path.home()),'<home>')
        check(p.returncode in permitted and 'test timed out' not in stdout, stdout)
        return dict(command=[a.replace(str(tmp),'<temp>') for a in cmd],exit=p.returncode,
                    wall_seconds=round(time.monotonic()-tic,4),stdout=stdout)
    compile_only=['go','test','-count=1','-run','^$','./database']
    report=dict(freeze_manifest_sha256=FREEZE,watch_template_sha256=TEMPLATE,oracle_sha256=ORACLE,
                adapted_test_sha256=sha(oracle),adapted_watch_sha256=sha(watcher),cases_sha256=EXPECT,
                upstream_commit=COMMIT,archive_sha256=SHA,source_sha256=sha(old),
                go=call(['go','version']),before_compile=call(compile_only),cases=[])
    check(sha(old)==ORIGINAL_SHA,'target mismatch')
    check('no tests to run' in report['before_compile']['stdout'], 'baseline compiler check')
    rows=[]
    binary=tmp/'s2.test'
    def observations(txt):
        return re.findall(r'G0_OBS mode=(normal|abort) explicit=(\d+) rollback=(\d+) rows=(\d+) keys=(\d+)',txt)
    try:
        test.write_bytes(oracle)
        observer.write_bytes(watcher)
        for case in CASES:
            name,description,_,expect=case
            ref=match[name]
            data=variant(old,case)
            check(sha(data)==ref['source_sha256'] and ref['contract_exit']==expect,name)
            target.write_bytes(data)
            compiled=call(['go','test','-c','-vet=off','-o',str(binary),'./database'])
            cmd=[str(binary),'-test.v','-test.count=3','-test.timeout=30s','-test.run=^TestG0CreateApplication$']
            # No candidate results enter the business labels. A replay mismatch aborts the comparison.
            off=call(cmd,pkg/'database',False,(0,1))
            on=call(cmd,pkg/'database',True,(0,1))
            refobs=observations(ref['contract']['stdout'])
            offobs=observations(off['stdout'])
            onobs=observations(on['stdout'])
            check(len(refobs)==6 and refobs==offobs==onobs and off['exit']==on['exit']==expect, name+' oracle mismatch')
            check('G0WATCH ' not in off['stdout'] and 'G0WATCH ' not in ref['contract']['stdout'],name+' unexpected observer')
            signals=re.findall(r'^G0WATCH create applications tx=(true|false)$',on['stdout'],re.M)
            check(len(signals)==6 and on['stdout'].count('G0WATCH ')==6,name+' missing or extra signal')
            check(all(signals[j:j+2]==signals[:2] for j in (2,4)),name+' inconsistent repeated signals')
            check(re.findall('G0WATCH |G0_OBS mode=',on['stdout'])==['G0WATCH ','G0_OBS mode=']*6, name+' unexpected order')
            outside=signals.count('false')
            row=dict(id=name,description=description,repeat=3,normal_rows=int(onobs[0][3]),
                     rollback_rows=int(onobs[1][3]),blackbox='failed' if expect else 'pass',
                     watch='alert' if outside else 'clean',write_events=len(signals),outside_events=outside,
                     tx_normal=signals[0],tx_abort=signals[1],identical_to_runtime='yes',sha=sha(data))
            rows.append(row)
            report['cases'].append({**row,'compile':compiled,'observer_off':off,'observer_on':on})
            print(name,row['blackbox'],row['watch'],outside,len(signals),flush=True)
    finally:
        target.write_bytes(old)
        test.unlink(missing_ok=True)
        observer.unlink(missing_ok=True)
        binary.unlink(missing_ok=True)
    report.update(after_remove_compile=call(compile_only),files_checked=len(start),
                  untouched_after_removal=snap()==start,removed=not test.exists() and not observer.exists())
    check(report['untouched_after_removal'] and report['removed'],'restoration mismatch')
    (out/'watch.json').write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
    with (out/'watch.csv').open('w',encoding='utf-8-sig',newline='') as f:
        w=csv.DictWriter(f,fieldnames=list(rows[0]))
        w.writeheader()
        w.writerows(rows)

if __name__=='__main__':
    ap=argparse.ArgumentParser()
    ap.add_argument('--archive',type=Path)
    ap.add_argument('--out',type=Path,default=Path('s2-watch-rerun'))
    args=ap.parse_args()
    with tempfile.TemporaryDirectory(prefix='g0-s2-watch-') as tmp:
        compare(Path(tmp),args.archive,args.out)
