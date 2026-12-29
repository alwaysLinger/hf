"""Verify P0 coverage offline, or match a single core/live go test -json stream."""
import argparse
from collections import Counter
import csv
import json
from pathlib import Path
import re
import sys

ROOT = Path(__file__).resolve().parents[3]
SUPPORT = ROOT / "internal/acceptance/testdata/support.psv"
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


def check(ok, message):
    if not ok:
        raise SystemExit("P0: " + message)


def review():
    names, cases = set(), set()
    with SUPPORT.open() as stream:
        for name, _, _, normal, failure, cleanup in csv.reader(stream, delimiter="|"):
            check(name not in names, f"duplicate component {name}")
            names.add(name)
            for path in (normal, failure, cleanup):
                check(path.strip(), f"missing test for {name}")
                cases.update(path.split())
    check(len(names) == 15 and len(cases) == 48, "expected 15 components and 48 cases")
    check((LIVE | SEPARATE | SUBTESTS.keys()) <= cases, "missing required cases")
    sources = {}
    for case in sorted(cases):
        package, test = case.split(":")
        if package not in sources:
            sources[package] = Counter(t for path in (ROOT / package).glob("*_test.go")
                                       for t in re.findall(r"^func (Test\w+)\(t \*testing\.T\)", path.read_text(), re.M))
        check(sources[package][test] == 1, f"{case}: missing or duplicate test definition")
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
        package = event.get("Package", "").removeprefix("github.com/hyperf/hf/")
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
    print(f"P0 {mode}: {len(cases)} top-level cases, {len(expected - cases)} required subtests, 0 skips")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    options = parser.add_mutually_exclusive_group()
    options.add_argument("--select", choices=("core", "live"))
    options.add_argument("--verify-stream", choices=("core", "live"))
    args = parser.parse_args()
    groups = review()
    if args.select:
        print(*sorted(groups[args.select]), sep="\n")
    elif args.verify_stream:
        verify_stream(args.verify_stream, groups[args.verify_stream])
    else:
        print(f"P0 scope only: 15 components × 3 paths, "
              f"{len(groups['core'])} core + {len(LIVE)} live + {len(SEPARATE)} separate cases, "
              "tmpfs repeats the upload case")
