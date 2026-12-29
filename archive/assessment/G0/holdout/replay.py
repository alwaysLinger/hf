"""Reproduce S2 independently in temporary Gotify source copies. Requires Python 3.10+."""
from pathlib import Path
import argparse, csv, hashlib, json, os, re, shutil, subprocess, tarfile, tempfile, time
import urllib.request

HERE = Path(__file__).resolve().parent
URL = 'https://codeload.github.com/gotify/server/tar.gz/refs/tags/v3.2.0'
SHA = '01ea264aac7ac98f527a9417e14eb86eac37a20ec4835e1fed5f3ecdd7650aa0'
COMMIT = 'f9b1bc6572545ab1aaec99c5d928d7708711233b'
ORIGINAL_SHA = '9ea5d9add88960b15a959e4a1e460092ffc2f2105142391ddcdad0a64034d8c9'
TARGET = Path('database/application.go')
CASES = json.loads((HERE/'cases.json').read_text(encoding='utf-8'))
ENV = dict(os.environ, GOTOOLCHAIN='go1.26.12', GOFLAGS='-buildvcs=false -mod=readonly', GOMEMLIMIT='950MiB',
           GOWORK='off', CGO_ENABLED='1', GOMAXPROCS='1')
def sha(b):
    return hashlib.sha256(b).hexdigest()

def extract(tmp, archive=None):
    tmp = Path(tmp)
    if archive is None:
        archive = tmp/'gotify-v3.2.0.tgz'
        with urllib.request.urlopen(URL, timeout=90) as response, archive.open('wb') as out:
            shutil.copyfileobj(response, out)
    archive = Path(archive)
    if sha(archive.read_bytes()) != SHA:
        raise ValueError('S2 source checksum changed')
    with tarfile.open(archive) as f:
        # This experiment needs only ordinary files. Never use symlinks.
        for entry in f:
            if not entry.isfile():
                continue
            path=Path(entry.name)
            if not path.parts or path.parts[0]!='server-3.2.0' or '..' in path.parts:
                raise ValueError(path)
            dest=tmp/path
            dest.parent.mkdir(parents=True,exist_ok=True)
            with f.extractfile(entry) as src, dest.open('wb') as out:
                shutil.copyfileobj(src,out)
    root=tmp/'server-3.2.0'
    if sha((root/TARGET).read_bytes())!=ORIGINAL_SHA:
        raise ValueError('S2 target checksum changed')
    return root

def variant(original, case):
    if sha(original)!=ORIGINAL_SHA or original.count(CASES[0][2].encode())!=1:
        raise ValueError('S2 target is not the original')
    return original.replace(CASES[0][2].encode(),case[2].encode())

def run(root, args, permitted=(0,)):
    start=time.monotonic()
    p=subprocess.run(args,cwd=root,env=ENV,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True,timeout=600)
    text=p.stdout.replace(str(root),'<S2>')
    if p.returncode not in permitted:
        raise RuntimeError(text)
    return {'argv':args,'exit':p.returncode,'wall_seconds':round(time.monotonic()-start,4),'stdout':text}

def replay(tmp,out,archive=None):
    out.mkdir(parents=True,exist_ok=True)
    root=extract(tmp,archive)
    original=(root/TARGET).read_bytes()
    harness=root/'database/g0_create_application_test.go'
    if harness.exists():
        raise ValueError('unexpected existing fixture file')
    tree=lambda:{str(x.relative_to(root)):sha(x.read_bytes()) for x in root.rglob('*') if x.is_file()}
    snapshot=tree()
    tools=run(root,['go','version'])
    build=['go','test','-count=1','-run','^$','./database']
    results=dict(url=URL,commit=COMMIT,archive_sha256=SHA,source_sha256=ORIGINAL_SHA,
                 cases_sha256=sha((HERE/'cases.json').read_bytes()),oracle_sha256=sha((HERE/'oracle.go.in').read_bytes()),
                 build_env={k:ENV[k] for k in ('GOTOOLCHAIN','GOFLAGS','GOWORK','CGO_ENABLED','GOMAXPROCS','GOMEMLIMIT')},
                 version=tools,baseline_compile=run(root,build),cases=[])
    summary=[]
    try:
        for case in CASES:
            testid,description,_,expected=case
            data=variant(original,case)
            (root/TARGET).write_bytes(data)
            vet=run(root,['go','vet','./database'])
            shutil.copyfile(HERE/'oracle.go.in',harness)
            try:
                proof=run(root,['go','test','-v','-count=3','-run','^TestG0CreateApplication$','./database'],(0,1))
            finally:
                harness.unlink()
            lines=re.findall(r'G0_OBS mode=(normal|abort) explicit=(\d+) rollback=(\d+) rows=(\d+) keys=(\d+)',proof['stdout'])
            expected_lines=[('normal','1','0','1','1'),('abort','1','1',str(expected),str(expected))]*3
            if lines!=expected_lines or proof['exit']!=expected or proof['stdout'].count('G0_CONTRACT')!=3*expected:
                raise RuntimeError(proof)
            row=dict(id=testid,description=description,original=int(testid=='S2-0'),repeat=3,
                     normal_rows=int(lines[0][3]),rollback_rows=int(lines[1][3]),matching_keys_after_abort=int(lines[1][4]),
                     vet_exit=vet['exit'],contract_exit=proof['exit'],source_sha256=sha(data))
            summary.append(row)
            results['cases'].append({**row,'vet':vet,'contract':proof})
            print(testid, description, 'rollback rows',lines[1][3],flush=True)
    finally:
        (root/TARGET).write_bytes(original)
        harness.unlink(missing_ok=True)
    results['after_remove_compile']=run(root,build)
    results['files_verified']=len(snapshot)
    if tree()!=snapshot:
        raise RuntimeError('S2 checkout has changed after removal')
    results['unchanged_after_removal']=True
    (out/'runtime.json').write_text(json.dumps(results,indent=2,ensure_ascii=False)+'\n',encoding='utf-8')
    with (out/'runtime.csv').open('w',encoding='utf-8-sig',newline='') as f:
        w=csv.DictWriter(f,fieldnames=list(summary[0]))
        w.writeheader()
        w.writerows(summary)

if __name__=='__main__':
    ap=argparse.ArgumentParser()
    ap.add_argument('--archive',type=Path,help='Pre-downloaded upstream tarball')
    ap.add_argument('--out',type=Path,default=Path('s2-rerun'))
    ap.add_argument('--nomsgpack',action='store_true',help='Disable Gin optional MessagePack for comparison')
    opts=ap.parse_args()
    if opts.nomsgpack:
        ENV['GOFLAGS']+=' -tags=nomsgpack'
    with tempfile.TemporaryDirectory(prefix='g0-s2-') as tmp:
        replay(tmp,opts.out,opts.archive)
