"""Verify the M40 evidence without contacting GitHub or running live services."""
from collections import Counter
import csv
import hashlib
import json
from pathlib import Path
import re
import runpy
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
PLAN = ROOT / "plans/m40"
CANDIDATE = "140a59e3ff5b4873545dd1a9c2a8114d8796bdb0"
VERSIONS = ("go1.26.12", "go1.27.0")
LIVE = {
    "160066685423": {"validation:TestM19HyperfValidation"},
    "160066684740": {"database:TestLiveReplica"},
    "160066684904": {"orm:TestM22SaveMySQL", "cache:TestLiveCacheLeaseAndFill",
                     "queue/redisstream:TestLiveExclusiveAck", "queue/reliable:TestLiveJobCrash"},
}
EXTRA = {
    "config": "build.json",
    "context": "samples.csv",
    "di": "di:TestM15ScopeCancellation run.json",
    "http-server": "web:TestCancellationAtEntryAndAfterReceived latency.csv",
    "server": "run.json",
    "framework": "kernel:TestM15ScopeHTTP build.json run.json",
    "validation": "web:TestBindAuthorizationAndCancellation",
    "database": "data:TestM37CommitReplyMySQL database:TestLiveConnectionRecovery",
    "db-connection": "database:TestLiveConnectionRecovery",
    "cache": "modelcache:TestM37InvalidationRecovery latency.csv",
    "redis": "queue/redisstream:TestM37SentinelFailover run.json",
    "async-queue": "queue/outbox:TestLiveInboxCommit queue/reliable:TestM23LostReceipts job-tail.csv",
    "model-cache": "modelcache:TestM37InvalidationRecovery modelcache:TestLiveInvalidations",
    "database-pgsql": "labs/dialects:TestM37InvalidationsPostgreSQL",
    "amqp": "queue/rabbit:TestLiveDisconnectAfterCommit",
    "signal": "run.json",
}


def check(ok, message):
    if not ok:
        raise SystemExit("M40: " + message)


def matrix(n):
    path = ROOT / f"plans/m{n}/Hyperf_Go_M{n}_108组件迁移进度.csv"
    with path.open(encoding="utf-8-sig", newline="") as f:
        return list(csv.reader(f))


def review():
    old, new = matrix(39), matrix(40)
    fields = ["M40 判定", "M40 复核范围", "M40 直接证据", "M40 后续动作"]
    check(len(new) == len(old) == 109 and new[0] == old[0] + fields, "matrix shape")
    check(Counter(r[-4] for r in new[1:]) == {"部分迁移": 94, "Go 原生替代": 10, "无需迁移": 2, "尚未实现": 2},
          "component totals changed")
    original = old[0].index("M36 直接证据")
    p0, direct, witnesses = set(), set(), set()
    for prior, row in zip(old[1:], new[1:]):
        name = prior[0].removeprefix("hyperf/")
        check(row[:-4] == prior and row[-4] == prior[-4] and all(c.strip() for c in row[-3:]), name)
        expected = []
        if prior[4] == "P0":
            p0.add(name)
            expected.extend(prior[original].split())
            witnesses.update(expected)
        if name in EXTRA:
            expected.extend(EXTRA[name].split())
        if expected:
            direct.add(name)
            check(row[-2].split() == expected, "wrong evidence for " + name)
        else:
            check(row[-3:] == ["未列入候选专项", "沿用 M39", "沿用原剩余边界"], "unexpected scope for " + name)
    check(len(p0) == 15 and len(direct) == 19 and len(witnesses) == 31, "review scope")
    return witnesses


def actions(witnesses):
    parts = (PLAN / "evidence/actions.txt").read_text().strip().split("\n\n")
    check(parts[0] == f"candidate {CANDIDATE}\nrun https://github.com/hyperf/hyperf-go/actions/runs/51776787134",
          "candidate CI source")
    jobs = {}
    for part in parts[1:]:
        heading, log = part.split("\n", 1)
        key = heading.removeprefix("job ")
        check(key not in jobs, "duplicate job")
        jobs[key] = log
    offline = witnesses - set.union(*LIVE.values())
    check(len(offline) == 25, "offline witness list")
    for job in ("160066685079", "160066685208"):
        log = jobs[job]
        names = re.findall(r"Z pass (\S+)", log)
        check(set(names) == offline and len(names) == 25, "P0 passes in job " + job)
        for item in ("M36 HTTP core: 3 rounds passed", "M36 HTTP tmpfs: 3 rounds passed",
                     "public API matches api.txt (1378 declarations and fields)"):
            check(item in log, job + ": " + item)
    for job, tests in LIVE.items():
        for test in tests:
            check("--- PASS: " + test.split(":")[1] + " (" in jobs[job], "missing service pass " + test)
    php = jobs["160066685423"]
    check("M35: 108 pinned PHP entry declarations matched" in php and
          "42 cases, 37 matched, 5 intentional differences" in php and
          re.findall(r'case (.*? Go ".*?" PHP ".*?")', php) == [
              '38 integer: Go "x:integer" PHP ""',
              '39 boolean: Go "x:boolean" PHP ""',
              '40 required_if:id,1: Go "" PHP "x:required_if"',
              '41 same:y: Go "x:same" PHP ""',
              '42 same:y: Go "x:same" PHP ""',
          ], "PHP differences")
    check("--- PASS: TestLiveReplica/TestM37PositionSwitch (" in jobs["160066684740"], "promotion")
    skipped = set(re.findall(r"--- SKIP: (\w+) ", jobs["160066684904"]))
    check(skipped == {"TestM37CommitReplyMySQL", "TestLiveInboxCommit", "TestM37SentinelFailover",
                      "TestLiveConnectionRecovery"}, "expected candidate skips in the excerpt")
    return skipped


def results(path, skipped):
    log = (path / "tests.txt").read_text()
    for suite in ("contracts", "queue", "recovery"):
        check(f"M40 {suite} {CANDIDATE}\ngo version {path.name} linux/amd64" in log and
              f"M40 {suite} passed" in log, f"{path.name}: {suite}")
    check(not re.search(r"--- (FAIL|SKIP):|WARNING: DATA RACE", log), "failed or skipped supplement")
    passed = set(re.findall(r"^--- PASS: (\w+) ", log, re.M))
    tests = {w for evidence in EXTRA.values() for w in evidence.split() if ":" in w}
    for witness in tests:
        folder, test = witness.split(":")
        check(test in passed and any(f"func {test}(" in f.read_text()
                                     for f in (ROOT / "src" / folder).glob("*_test.go")), witness)
    check(skipped <= passed, "a skipped candidate test lacks an independent rerun")
    for item in ("API baseline 427945e166552b2499e9e1eb25f88aced9f6989b",
                 "API baseline 618fea93c2964af1e8b54e949a3fee97d09c15dd",
                 "1262 previous entries, 116 additions, 250 baseline contracts checked",
                 "1371 previous entries, 7 additions, 270 baseline contracts checked",
                 "hf build info matches the CLI dependency list", "license and notice files=44",
                 "TestLiveReplica/TestM37PositionSwitch (", "calls=1 hooks=0 reconciled=7",
                 "deliveries=2 business=1 writes=1 pending=0 stream=0", "billing commits=1 audit commits=1",
                 "attempts=2 ledger=1 total=75 pending=0", "SQL writes=1 amount=75 ready=0"):
        check(item in log, f"{path.name}: {item}")


def runs(skipped):
    report = runpy.run_path(str(ROOT / "scripts/m39-report.py"))
    fixture = hashlib.sha256((ROOT / "src/fixtures/m39/entry.go.tmpl").read_bytes()).hexdigest()
    intervals = []
    for name in (*VERSIONS, "go1.27.0-control"):
        path = PLAN / "evidence" / name
        version = name.removesuffix("-control")
        control = version != name
        if control:
            sibling = path.with_name(version)
            check((path / "build.json").read_bytes() == (sibling / "build.json").read_bytes(),
                  "control must reuse the same binaries")
        else:
            results(path, skipped)
        previous = PLAN.parent / "m39/evidence" / version
        build = json.loads((path / "build.json").read_text())
        check(build["go"] == version and build["fixture_sha256"] == fixture and
              build["stages"]["current"]["commit"] == CANDIDATE, "wrong candidate build")
        old = json.loads((previous / "build.json").read_text())["stages"]["current"]
        for field in ("commit", "version", "app_sha256", "hf_sha256", "config_sha256", "manifest_sha256", "go_mod_sha256"):
            check(old[field] == build["stages"]["old"][field], version + ": M38 input drift " + field)
        run = json.loads((path / "run.json").read_text())
        prior = json.loads((previous / "run.json").read_text())
        for field in ("platform", "images", "gomaxprocs"):
            check(run[field] == prior[field], version + ": unmatched " + field)
        # The control commits 180 additional IDs after the first three checkpoints.
        common = 3 if control else 5
        check(run["checkpoints"][:common] == prior["checkpoints"][:common], name + ": unmatched ledger")
        intervals.append(tuple(report["utc"](run[k]) for k in ("started_utc", "finished_utc")))
        data = report["report"](path, False, m40=True, control=control)
        check(data["totals"]["current_online_seconds"] >= 3660, "short candidate run")
        raw = json.dumps(data, sort_keys=True, indent=2, allow_nan=False) + "\n"
        check(raw.encode() == (path / "summary.json").read_bytes(), "unexpected summary for " + version)
    intervals.sort()
    check(all(a[1] <= b[0] for a, b in zip(intervals, intervals[1:])), "candidate runs overlapped")
    subprocess.run([sys.executable, ROOT / "scripts/m40-tail.py"], check=True)


if __name__ == "__main__":
    runs(actions(review()))
    print("M40: 108 rows, 15 P0 and 4 related reviews, 2 serial candidate runs and 1 control recomputed")
