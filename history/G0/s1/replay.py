"""Run the upstream SQLite test and the independent oracle, without editing the source."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time

HERE=Path(__file__).resolve().parent
parser=argparse.ArgumentParser()
parser.add_argument("source",type=Path,help="trusted New API v1.0.0-rc.53 checkout, or a local test variant")
parser.add_argument("--count",type=int,default=1)
parser.add_argument("--timeout",type=int,default=10,help="seconds per test binary, excluding compilation")
parser.add_argument("--out",type=Path,default=Path("s1-replay"),help="new log directory")
args=parser.parse_args()
if args.count < 1 or args.timeout < 1:
    parser.error("count/timeout must be positive")
source=args.source.resolve()
prod=source/"model"/"channel_priority.go"
if not prod.is_file() or not (source/"model"/"channel_priority_test.go").is_file():
    parser.error("missing S1 model files")
out=args.out.resolve()
if out==source or source in out.parents:
    parser.error("write logs outside the source tree")
out.mkdir(exist_ok=False,parents=True)
env={k:v for k,v in os.environ.items() if k in {
    "PATH","HOME","TMPDIR","GOCACHE","GOMODCACHE","GOROOT","GOPATH","CGO_ENABLED","LC_ALL","LANG"
}}
env.update(GOFLAGS="-buildvcs=false",GOTOOLCHAIN=os.getenv("GOTOOLCHAIN","local"),GOMAXPROCS="2",GOMEMLIMIT="850MiB",GOWORK="off",GOPROXY="off",GOENV="off")
summary={"source_sha256":hashlib.sha256(prod.read_bytes()).hexdigest(),"oracle_sha256":hashlib.sha256((HERE/"g0_s1_test.go").read_bytes()).hexdigest(),"go":subprocess.check_output(["go","version"],env=env,text=True).strip(),"count":args.count}
with tempfile.TemporaryDirectory() as d:
    repo=Path(d)/"source"
    shutil.copytree(source,repo,ignore=shutil.ignore_patterns(".git",".env",".env.*","node_modules","g0_s1_test.go"))
    for label,regex in [("baseline","^TestChannelPriority(Plan|DatabaseMatrix)$"),("oracle","^TestG0S1$")]:
        if label=="oracle":
            shutil.copyfile(HERE/"g0_s1_test.go",repo/"model"/"g0_s1_test.go")
        cmd=["go","test","-mod=readonly","-p=1",f"-timeout={args.timeout}s",f"-count={args.count}","-v","-run",regex,"./model"]
        start=time.monotonic()
        p=subprocess.run(cmd,cwd=repo,env=env,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True)
        raw=p.stdout.replace(str(repo),"<S1>")
        (out/f"{label}.log").write_text(raw,encoding="utf-8")
        status="timeout" if "test timed out after" in raw else "pass" if p.returncode==0 else "failed"
        if status=="pass" and (("TestChannelPriorityDatabaseMatrix/sqlite" if label=="baseline" else "TestG0S1/trigger_failure") not in raw):
            status="missing_test"
        summary[label]={"status":status,"exit":p.returncode,"wall_seconds_including_build":round(time.monotonic()-start,3)}
        if label=="oracle":
            rows=[json.loads(s.removeprefix("G0JSON ")) for s in raw.splitlines() if s.startswith("G0JSON ")]
            (out/"observed.jsonl").write_text("".join(json.dumps(r,ensure_ascii=False)+"\n" for r in rows),encoding="utf-8")
            expected=sorted(["apply","preview","replay","callback_failure","trigger_failure"]*args.count)
            if status=="pass" and (sorted(r["case"] for r in rows)!=expected or any(r.get("pass") is not True for r in rows)):
                summary[label]["status"]="incomplete"
summary["source_unchanged"]=hashlib.sha256(prod.read_bytes()).hexdigest()==summary["source_sha256"]
s=json.dumps(summary,indent=2,ensure_ascii=False)
(out/"summary.json").write_text(s+"\n",encoding="utf-8")
print(s)
sys.exit(0 if summary["source_unchanged"] and all(summary[k]["status"]=="pass" for k in ("baseline","oracle")) else 1)
