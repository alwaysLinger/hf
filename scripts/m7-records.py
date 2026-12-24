"""Rebuild the framework index from M4 historical scopes and M6 component results."""
import argparse
import collections
import csv
import io
import re
from pathlib import Path

root = Path(__file__).resolve().parents[1]
out = root / "plans/m7"
# A current package does not imply a 1:1 implementation of the old API.
locations = """config config runtime
context contextx perf
di di runtime
event event demo
http-server web demo
http-message web/input.go demo
dispatcher web demo
server application perf
exception-handler web perf
framework kernel runtime
contract internal/compiler install
code-parser internal/compiler install
coordinator application perf
coroutine contextx perf
pipeline pipeline
signal kernel demo
pool poolguard
command kernel demo
devtool cmd/hf install
testing templates demo
logger -
support provider
stdlib event
collection config
stringable -
macroable -
codec web/input.go
serializer -
validation -
resource -
database data
db-connection data/tx.go
db archive/m3/lightdb
database-sqlite archive/m3/dialects/sqlite
database-pgsql archive/m3/dialects/pgsql
database-sqlserver archive/m3/dialects/sqlserver
migration-generator cmd/extended
model-cache modules/checkout
model-listener archive/m3/ormcheck
paginator data/record.go
cache modules/checkout
redis data/store.go
session archive/m3/sessioncheck
snowflake archive/m3/idcheck"""
index = {name: fields for name,*fields in (s.split() for s in locations.splitlines())}
checks = {
    "runtime": ["TestRuntimeSources", "TestRuntimeInvalidInputs", "TestRuntimePreflight",
                "TestRuntimeRollback", "TestRuntimeStartupPanic", "TestRuntimeCancellation",
                "TestRuntimeStopOnce", "TestRuntimeHTTP", "TestRuntimeExplicitAddress",
                "[acquire boot start1 start2 stop2 stop1 release]", "32 concurrent closes"],
    "demo": ["TestReceiptConcurrency", "TestOrderValidation", "TestSameAssembly",
             "TestNotificationWorker", "offline project moved and built with empty module cache",
             "HTTP 404/415/413/422/201/200/409", "in-flight POST completed with 201",
             "restart restored two receipts"],
    "perf": ["TestAcceptanceRollback", "TestAcceptanceDrain", "HTTP 200=3600",
             "CLI ok=3456", "drained=144", "closed pipe descriptors=12"],
    "install": ["module zip passed x/mod validation", "hf v0.1.0-alpha ",
                "module catalog dispatched; duplicate command rolled back", "all modules verified",
                "M6 offline -> M7 module -> M6 offline: original manifest and tests restored",
                "version pin, optional GraphQL and clean consumer passed"],
}

def verify_records():
    for name,terms in checks.items():
        for tag,version in (("126","1.26.12"), ("127","1.27.0")):
            path = out/f"{name}-go{tag}.txt"
            raw = path.read_text()
            required = ["--- PASS: "+x+" " if x.startswith("Test") else x for x in terms]
            if "FAIL" in raw or "--- SKIP" in raw or not raw.startswith("go version go"+version+" "):
                raise SystemExit(f"review {path.name}")
            for item in required:
                if item not in raw:
                    raise SystemExit(f"{path.name} missing {item}")
            if name == "perf":
                for test in ["Build","Resolve","Command","HTTP","Loopback"]:
                    if len(re.findall("^Benchmark"+test+r"-4\s", raw, re.MULTILINE))!=3:
                        raise SystemExit(f"{path.name} benchmark {test}")
    api=(out/"api.txt").read_text().splitlines()
    delta=(out/"api-additions.txt").read_text().splitlines()
    if len(set(api))!=754 or len({x.split("\t")[0] for x in api})!=49:
        raise SystemExit("Review the public API inventory")
    if len(set(delta))!=18 or any(not x.startswith("+") or x[1:] not in api for x in delta):
        raise SystemExit("Review the M6 API comparison")

def previous(stage):
    with next((out.parent/stage).glob("*108*csv")).open(encoding="utf-8-sig") as f:
        rows=list(csv.DictReader(f))
    by_name = {r["Composer 包"].removeprefix("hyperf/"):r for r in rows}
    if len(rows)!=108 or len(by_name)!=108:
        raise SystemExit(stage+" component count mismatch")
    return by_name

def matrix():
    old,current=previous("m4"),previous("m6")
    if old.keys()!=current.keys() or set(index)!={k for k,r in current.items() if r["阶段"] in ("M1","M2","M3")}:
        raise SystemExit("component index drift")
    buf=io.StringIO()
    writer=csv.writer(buf,lineterminator="\n")
    writer.writerow(["阶段","Composer 包","领域","关键能力","当前定位","实现或复测入口",
                     "原验证范围或替代措施","剩余边界","证据来源","Go 1.26.12","Go 1.27.0","原始文档"])
    counts=collections.Counter()
    for name,r in current.items():
        h=old[name]
        stage=r["阶段"]
        if stage!=h["阶段"]:
            raise SystemExit(name+" changed stage")
        counts[stage]+=1
        group=None
        evidence=["",""]
        if name in index:
            entry,*groups=index[name]
            path="" if entry=="-" else "src/"+entry
            if stage=="M3":
                result=h["M3 本轮发现"]
                limit=h["M3 剩余边界"]
                label="归档复测" if entry.startswith("archive/") else "订单样例或局部实现"
                source="plans/m3"
            else:
                result=h["M2 验证范围"] or h["M1 范围"]
                limit=h["后续验收"] or h["原验收重点"]
                label="局部覆盖" if path else "待专项验证"
                source="plans/m2"
            if groups:
                group=groups[0]
        elif stage=="X":
            path=""
            result=h["Go 实现或候选方案"]
            limit=h["原验收重点"]
            label="不单独重写"
            source="plans/m1"
        else:
            path=r["源码"]
            result=r["实测与对照"]
            limit=r["剩余边界"]
            label="沿用分项结果"
            source="plans/m4-b" if stage=="M4" else "plans/"+stage.lower()
            evidence=[r["Go 1.26.12"],r["Go 1.27.0"]]
            if name in ("filesystem","async-queue"):
                group="demo"
            elif name=="graphql":
                group="install"
        if group:
            source+=" + plans/m7"
            label="M7 组合用例涉及"
            evidence=[f"plans/m7/{group}-go{v}.txt" for v in (126,127)]
        for p in [path,*evidence]:
            if p and not (root/p).exists():
                raise SystemExit(name+" missing "+p)
        if not result or not limit:
            raise SystemExit(name+" missing historical scope")
        writer.writerow([*[r[k] for k in ("阶段","Composer 包","领域","关键能力")],label,path,result,limit,
                         source,*evidence,r["原始文档"]])
    if counts!=dict(M1=9,M2=21,M3=14,M4=10,M5=30,M6=15,X=9):
        raise SystemExit("Unexpected stage totals")
    return buf.getvalue()

if __name__=="__main__":
    parser=argparse.ArgumentParser()
    parser.add_argument("--check",action="store_true")
    parser.add_argument("--previous-api", type=Path)
    args=parser.parse_args()
    if args.previous_api:
        old=set(args.previous_api.read_text().splitlines())
        live=set((out/"api.txt").read_text().splitlines())
        added={line.removeprefix("+") for line in (out/"api-additions.txt").read_text().splitlines()}
        if live-old!=added or old-live:
            raise SystemExit("M6 public API delta drift")
    verify_records()
    data=matrix()
    target=out/"Hyperf_Go_M7_108组件迁移进度.csv"
    if args.check:
        if target.read_text(encoding="utf-8-sig")!=data:
            raise SystemExit("Stale matrix. Run python3 scripts/m7-records.py")
    else:
        target.write_text(data,encoding="utf-8-sig")
    print("M7: 108 entries, 49 API packages and 8 dual-version records checked")
