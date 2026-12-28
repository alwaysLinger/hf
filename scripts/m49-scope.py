"""Verify M49 P0 coverage offline, or match a single core/live go test -json stream."""
import argparse
from collections import Counter
import csv
from hashlib import sha256
import io
import json
from pathlib import Path
import re
import sys

ROOT = Path(__file__).resolve().parents[1]
PLAN = ROOT / "plans/m49"
MATRIX = PLAN / "Hyperf_Go_M49_108组件迁移进度.csv"
PREVIOUS = ROOT / "plans/m48/Hyperf_Go_M48_108组件迁移进度.csv"
DIGEST = "cb1b998d28603cd97caa15defe0b82bd3c0f749651d98436c339d190f0a8b57d"
BASE = "09b2d8b8db6828e401c9d750ca99815506fd19df"
RUN = "https://github.com/hyperf/hf/actions/runs/52339008506"
PHP = "111f4122bbd2551726df980a01c040e88bdb4d09"
ARCHIVE = "5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33"

# Extend the per-component M36 cases recorded in the pinned M48 matrix.
EXTRA = {
    "config": "kernel:TestRuntimeHTTP",
    "di": "di:TestM15ScopeCancellation",
    "http-server": "kernel:TestM15ScopeHTTP web:TestClientDisconnect",
    "http-message": "web:TestUploadCancellation",
    "dispatcher": "web:TestCancellationAtEntryAndAfterReceived",
    "exception-handler": "web:TestRecoveryAndOrderedExceptionHandlers",
    "framework": "kernel:TestRuntimeHTTP",
    "validation": "web:TestBindAuthorizationAndCancellation",
    "database": "data:TestM37CommitOutcomes data:TestM37CommitReplyMySQL",
    "db-connection": "database:TestM37PositionGuard",
    "cache": "modelcache:TestM37InvalidationGuards modelcache:TestM37InvalidationRecovery",
    "redis": "queue/redisstream:TestM37SentinelFailover queue/redisstream:TestM41LostXACK",
    "async-queue": "queue/reliable:TestM18CanceledAdmin queue/reliable:TestM49ExternalEffect",
}
LIVE = {
    "cache:TestLiveCacheLeaseAndFill", "data:TestM37CommitReplyMySQL",
    "modelcache:TestM37InvalidationRecovery", "orm:TestM22SaveMySQL",
    "queue/redisstream:TestLiveExclusiveAck", "queue/reliable:TestLiveJobCrash",
    "queue/reliable:TestM49ExternalEffect",
}
SEPARATE = {
    "database:TestLiveReplica", "validation:TestM19HyperfValidation",
    "queue/redisstream:TestM37SentinelFailover", "queue/redisstream:TestM41LostXACK",
}
SUBTESTS = {
    "data:TestM37CommitOutcomes": "commit_lost rejected rollback_lost observer_failed",
    "kernel:TestM36ShutdownHTTP": "drain timeout",
    "queue/reliable:TestLiveJobCrash": "recover exhausted",
    "queue/reliable:TestM49ExternalEffect": "keyed unprotected",
    "web:TestM21CommittedResponse": "write short panic mapped",
    "web:TestM21HTTPValidation": "integer boolean condition null spaces",
    "web:TestM21InterruptedUpload": "disconnect shutdown",
    "web:TestM36Delegate": "short-circuit once twice second-error concurrent",
}
CASE = re.compile(r"`([a-z/]+:Test\w+)`")


def check(ok, message):
    if not ok:
        raise SystemExit("M49 P0: " + message)


def table(text):
    return [[col.strip() for col in line.split("|")[1:-1]]
            for line in text.splitlines() if line.startswith("| `")]


def review(write=False):
    raw = PREVIOUS.read_bytes()
    check(sha256(raw).hexdigest() == DIGEST, "M48 matrix changed")
    old = list(csv.reader(io.StringIO(raw.decode("utf-8-sig"))))
    text = (PLAN / "support.md").read_text()
    check(f"`{BASE}`" in text and f"/commit/{BASE})" in text and f"/blob/{BASE}/plans/m48/support.md)" in text
          and f"]({RUN})" in text and "31 项成功、0 项失败、0 项取消、22 项跳过" in text
          and all(f"]({RUN}/job/{job})" in text for job in (161877194695, 161877194898, 161877194807)),
          "M48 baseline or Actions evidence")
    check(f"](https://github.com/hyperf/hyperf/tree/{PHP})" in text
          and ARCHIVE in text and ARCHIVE in (ROOT / "scripts/m19-php.sh").read_text(), "PHP reference")

    paths = table(text)
    manual = table((ROOT / "docs/core/support.md").read_text())
    prior = table((ROOT / "plans/m48/support.md").read_text())
    names = [f"`{r[0].removeprefix('hyperf/')}`" for r in old[1:] if r[4] == "P0"]
    check(len(names) == len(set(names)) == 15 and all([r[0] for r in t] == names for t in (paths, manual, prior)),
          "P0 names or order")
    check([r[:2] for r in paths] == [r[:2] for r in prior]
          and Counter(r[1] for r in prior) == {"静态": 7, "负载": 8}, "M48 scope")
    check(len(old) == 109 and Counter(r[-4] for r in old[1:]) ==
          {"部分迁移": 94, "Go 原生替代": 10, "无需迁移": 2, "尚未实现": 2}, "classification totals")

    rows = [old[0] + ["M49 判定", "M49 复核范围", "M49 直接证据", "M49 后续动作"]]
    evidence = old[0].index("M36 直接证据")
    cases = set()
    by_name = {r[0].strip("`"): r for r in paths}
    for row in old[1:]:
        if row[4] != "P0":
            rows.append(row + [row[-4], "未作专项复核", "沿用 M48", "沿用原剩余边界"])
            continue
        name = row[0].removeprefix("hyperf/")
        entry = by_name[name]
        check(len(entry) == 6 and entry[-1], f"{name}: missing scope or follow-up")
        scope, tests = [], []
        for kind, cell in zip(("正常", "失败", "取消或清理"), entry[2:5], strict=True):
            refs = CASE.findall(cell)
            description = CASE.sub("", cell).strip().replace("， ", "，")
            check(refs and description, f"{name}: missing {kind} evidence")
            tests.extend(refs)
            scope.append(f"{kind}（{description}）")
        required = set(row[evidence].split() + EXTRA.get(name, "").split())
        check(set(tests) == required, f"{name}: test mismatch {set(tests) ^ required}")
        cases.update(required)
        rows.append(row + [row[-4], "、".join(scope), " ".join(dict.fromkeys(tests)), entry[-1]])

    check((LIVE | SEPARATE | SUBTESTS.keys()) <= cases, "missing required cases")
    sources = {}
    for case in sorted(cases):
        package, test = case.split(":")
        if package not in sources:
            sources[package] = Counter(t for path in (ROOT / "src" / package).glob("*_test.go")
                                       for t in re.findall(r"^func (Test\w+)\(t \*testing\.T\)", path.read_text(), re.M))
        check(sources[package][test] == 1, f"{case}: missing or duplicate test definition")
    output = io.StringIO()
    csv.writer(output, lineterminator="\n").writerows(rows)
    expected = output.getvalue().encode("utf-8-sig")
    if write and not MATRIX.exists():
        with MATRIX.open("xb") as f:
            f.write(expected)
    check(MATRIX.is_file() and MATRIX.read_bytes() == expected, "matrix differs from M48 history and M49 scope")
    return {"core": cases - LIVE - SEPARATE, "live": LIVE}


def verify_stream(mode, cases):
    # A package can pass with no matching tests, or with skipped subtests.
    expected = cases | {f"{case}/{name}" for case in cases for name in SUBTESTS.get(case, "").split()}
    packages = {case.split(":")[0] for case in cases}
    passed, ran, finished = Counter(), Counter(), Counter()
    bad = []
    for line in sys.stdin:
        event = json.loads(line)
        if "Output" in event:
            print(event["Output"], end="", flush=True)
        package = event.get("Package", "").removeprefix("github.com/hyperf/hf/src/")
        test, action = event.get("Test"), event["Action"]
        case = f"{package}:{test}" if test else package
        if action in ("fail", "skip", "build-fail"):
            bad.append((case, action))
        if action == "run":
            ran[case] += 1
        if action == "pass":
            if test:
                passed[case] += 1
            else:
                finished[package] += 1
    check(not bad, f"unexpected results {bad}")
    check(finished == Counter(packages), f"package results {finished}, expected {sorted(packages)}")
    check(ran == passed, f"unfinished {ran - passed}, missing starts {passed - ran}")
    check({case for case in ran if "/" not in case.split(":")[1]} == cases, "unexpected top-level selection")
    check(all(passed[case] == 1 for case in expected), f"missing or duplicate {sorted(c for c in expected if passed[c] != 1)}")
    print(f"M49 P0 {mode}: {len(cases)} top-level cases, {len(expected - cases)} required subtests, 0 skips")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    options = parser.add_mutually_exclusive_group()
    options.add_argument("--write-matrix", action="store_true", help="create the matrix only if absent")
    options.add_argument("--select", choices=("core", "live"))
    options.add_argument("--verify-stream", choices=("core", "live"))
    args = parser.parse_args()
    groups = review(args.write_matrix)
    if args.select:
        print(*sorted(groups[args.select]), sep="\n")
    elif args.verify_stream:
        verify_stream(args.verify_stream, groups[args.verify_stream])
    else:
        print(f"M49 P0 scope only: 108 rows, 15 P0 × 3 paths, 93 inherited, "
              f"{len(groups['core'])} core + {len(LIVE)} live + {len(SEPARATE)} separate cases, "
              "tmpfs repeats the upload case")
