"""Replay a post-hoc, project-local test adjustment, offline in a disposable copy."""
import argparse
import csv
import difflib
import hashlib
import json
import os
import re
import runpy
import shutil
import subprocess
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
v = runpy.run_path(str(HERE.parent/'s1'/'variants.py'))
testpath = 'model/channel_priority_test.go'
wanted = {"S1-00":[], "S1-07":["PREVIEW"], "S1-08":["REPLAY","ROLLBACK"], "S1-09":["APPLY"]}

def modify(old):
    text=old
    def sub(s, updated):
        nonlocal text
        if text.count(s)!=1:
            raise ValueError("ambiguous patch anchor "+s)
        text=text.replace(s,updated)
    sub('DropTable(&Ability{}, &Channel{})','DropTable(&SystemTask{}, &Ability{}, &Channel{})')
    sub('db.AutoMigrate(&Channel{}, &Ability{}))', '''db.AutoMigrate(&Channel{}, &Ability{}, &SystemTask{}))
            syncCount := func() int64 {
                var n int64
                require.NoError(t, db.Model(&SystemTask{}).Where("type = ?", SyncTaskType(SyncTopicChannels)).Count(&n).Error)
                return n
            }''')
    def after(anchor, line):
        sub(anchor,anchor+'\n            '+line)
    after('assert.Equal(t, initial, unchanged, "preview does not persist")',
          'afterPreview := syncCount()\n            assert.Zero(t, afterPreview, "G0_PREVIEW")')
    after('assert.Equal(t, preview, applied)',
          'afterApply := syncCount()\n            assert.Equal(t, int64(1), afterApply-afterPreview, "G0_APPLY")')
    after('assert.ErrorIs(t, err, ErrChannelPriorityConflict)',
          'assert.Equal(t, afterApply, syncCount(), "G0_REPLAY")')
    after('// An ability write failure must roll back every channel change too.',
          'beforeFailure := syncCount()')
    after('require.ErrorContains(t, err, "forced routing write failure")',
          'assert.Equal(t, beforeFailure, syncCount(), "G0_ROLLBACK")')
    return text

def sha(data):
    return hashlib.sha256(data).hexdigest()

def run():
    ap=argparse.ArgumentParser()
    ap.add_argument('source',type=Path,help='Trusted checkout of New API v1.0.0-rc.53')
    ap.add_argument('--out',type=Path,required=True,help='New output directory outside source')
    a=ap.parse_args()
    src=a.source.resolve()
    out=a.out.resolve()
    if src==out or src in out.parents:
        raise ValueError("use a separate output directory")
    prod=(src/v['TARGET']).read_bytes()
    tests=(src/testpath).read_bytes()
    if sha(prod)!=v['SOURCE'] or sha(tests)!=v['SUITE']:
        raise ValueError("source hash mismatch")
    out.mkdir(exist_ok=False,parents=True)
    env={k:val for k,val in os.environ.items() if k in {'PATH','HOME','TMPDIR','GOROOT','GOPATH','GOMODCACHE','GOCACHE','CGO_ENABLED','LANG','LC_ALL'}}
    env.update(GOFLAGS="-buildvcs=false",GOTOOLCHAIN=os.getenv("GOTOOLCHAIN","local"),GOMAXPROCS="1",GOMEMLIMIT="740MiB",GOWORK="off",GOPROXY="off",GOENV="off")
    gover=subprocess.check_output(['go','version'],env=env,text=True).strip()
    goroot=subprocess.check_output(['go','env','GOROOT'],env=env,text=True).strip()
    updated=subprocess.check_output([str(Path(goroot)/'bin'/'gofmt')],input=modify(tests.decode()),env=env,text=True)
    patch=list(difflib.unified_diff(tests.decode().splitlines(True),updated.splitlines(True),'a/'+testpath,'b/'+testpath,n=2))
    (out/'sync-count.patch').write_text(''.join(patch))
    manifest={'go':gover,'upstream_lines':len(tests.splitlines()),'patched_lines':len(updated.splitlines()),'additions':sum(s.startswith('+') for s in patch[2:]),'deletions':sum(s.startswith('-') for s in patch[2:]),'source':sha(prod),'upstream_suite':sha(tests),'patched_suite':sha(updated.encode()),'variants_file':sha((HERE.parent/'s1'/'variants.py').read_bytes())}
    print(manifest,flush=True)
    (out/'manifest.json').write_text(json.dumps(manifest,indent=2)+'\n')
    with tempfile.TemporaryDirectory() as tmp, (out/'comparison.csv').open('w',encoding='utf-8-sig',newline='') as stream:
        repo=Path(tmp)/'app'
        shutil.copytree(src,repo,ignore=shutil.ignore_patterns(".git",".env",".env.*","node_modules","g0_s1_test.go"))
        (repo/testpath).write_text(updated)
        writer=csv.writer(stream)
        writer.writerow(['case','variant','repeats','exit','passed','failed','assertions','missing_table_warnings','match','sha256'])
        successful=[]
        for key, expected in wanted.items():
            case=next(c for c in v['CASES'] if c[0]==key)
            source=v['variant'](prod,case)
            (repo/v['TARGET']).write_bytes(source)
            cmd=['go','test','-p','1','-mod=readonly','-timeout=15s','-count=3','-v','-run','^TestChannelPriorityDatabaseMatrix$/^sqlite$','./model']
            p=subprocess.run(cmd,cwd=repo,env=env,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True)
            log=re.sub(r'\x1b\[[0-9;]*m','',p.stdout.replace(str(repo),'<S1>'))
            (out/f'{key}.log').write_text(log)
            tags=re.findall(r'Messages:\s+G0_(\w+)',log)
            missing=log.count('no such table')
            passed=log.count('--- PASS: TestChannelPriorityDatabaseMatrix/sqlite')
            failed=log.count('--- FAIL: TestChannelPriorityDatabaseMatrix/sqlite')
            match=(p.returncode==int(bool(expected)) and not missing and tags==expected*3 and (passed,failed)==((0,3) if expected else (3,0)))
            row=[key,case[3],3,p.returncode,passed,failed,','.join(sorted(set(tags))),missing,match,sha(source)]
            writer.writerow(row)
            stream.flush()
            print(row,flush=True)
            successful.append(match)
    if (src/v['TARGET']).read_bytes()!=prod or (src/testpath).read_bytes()!=tests:
        raise RuntimeError('source changed')
    if not all(successful):
        raise RuntimeError("inspect logs before interpreting results")

if __name__=='__main__':
    run()
