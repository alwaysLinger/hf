"""Check the support table and matrix, optionally replaying offline witnesses."""
import argparse
import csv
import json
import os
from pathlib import Path
import re
import subprocess

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--offline", action="store_true", help="run the offline support cases with the race detector")
args = parser.parse_args()
root = Path(__file__).resolve().parents[1]


def matrix(n):
    path = root / f"plans/m{n}/Hyperf_Go_M{n}_108组件迁移进度.csv"
    with path.open(encoding="utf-8-sig", newline="") as f:
        return list(csv.reader(f))


old, new = matrix(35), matrix(36)
fields = ["M36 判定", "M36 复核范围", "M36 直接证据", "M36 后续动作"]
if len(old) != 109 or len(new) != 109 or old[0] + fields != new[0]:
    raise SystemExit("M36: expected 108 rows and four review columns")

support = (root / "docs/core/support.md").read_text().splitlines()
supported = []
for line in support:
    if line.startswith("| `"):
        cols = [s.strip() for s in line.strip("|").split("|")]
        if len(cols) != 4 or not all(cols):
            raise SystemExit(f"incomplete support table row: {line}")
        supported.append("hyperf/" + cols[0].strip("`"))

p0 = []
faults = {
    "hyperf/http-message": "web:TestM36UploadDiskFull",
    "hyperf/dispatcher": "web:TestM36Delegate",
    "hyperf/server": "kernel:TestM36ShutdownHTTP",
}
live = {
    "validation:TestM19HyperfValidation", "orm:TestM22SaveMySQL", "database:TestLiveReplica",
    "cache:TestLiveCacheLeaseAndFill", "queue/redisstream:TestLiveExclusiveAck", "queue/reliable:TestLiveJobCrash",
}
selected = set()
tests = {}
for base, row in zip(old[1:], new[1:]):
    name = base[0]
    if row[:-4] != base or row[-4] != base[3] or not all(s.strip() for s in row[-3:]):
        raise SystemExit(f"M36: history, classification or review drift for {name}")
    if base[4] != "P0":
        if row[-3:] != ["未作专项复核", "沿用 M35", "沿用原剩余边界"]:
            raise SystemExit(f"M36: unexpected scope for {name}")
        continue
    p0.append(name)
    witnesses = row[-2].split()
    if name in faults and faults[name] not in witnesses:
        raise SystemExit(f"M36: missing fault case for {name}")
    selected.update(witnesses)
    for witness in witnesses:
        package, test = witness.split(":")
        if package not in tests:
            tests[package] = {
                t for f in (root / "src" / package).glob("*_test.go")
                for t in re.findall(r"^func (Test\w+)\(", f.read_text(), re.M)
            }
        if test not in tests[package]:
            raise SystemExit(f"M36: missing {witness} for {name}")
if len(set(p0)) != 15 or supported != p0:
    raise SystemExit("M36: expected exactly the 15 P0 components in matrix order")
if len(selected - live) != 25:
    raise SystemExit("M36: expected 25 distinct offline witnesses")
if live - selected:
    raise SystemExit(f"M36: missing integration cases: {live - selected}")
print("M36: 108 rows, 15 support entries, 93 inherited, three HTTP fault groups")

if args.offline:
    expected = selected - live
    packages = sorted({w.split(":")[0] for w in expected})
    names = sorted({w.split(":")[1] for w in expected})
    cmd = ["go", "test", "-race", "-count=1", "-mod=readonly", "-json", "-run", "^(" + "|".join(names) + ")$"]
    result = subprocess.run(cmd + ["./src/" + p for p in packages], cwd=root, text=True,
                            env=dict(os.environ, GOWORK="off", GOTOOLCHAIN="local"), stdout=subprocess.PIPE)
    passed, skipped = set(), set()
    for line in result.stdout.splitlines():
        event = json.loads(line)
        if result.returncode:
            print(event.get("Output", ""), end="")
        if event["Action"] == "skip":
            skipped.add((event["Package"], event.get("Test")))
        if event["Action"] == "pass" and "Test" in event:
            package = event["Package"].removeprefix("github.com/hyperf/hyperf-go/src/")
            passed.add(package + ":" + event["Test"])
    if skipped:
        raise SystemExit(f"M36: unexpected skips: {skipped}")
    if result.returncode or expected - passed:
        raise SystemExit(f"M36: failed run or missing passes: {sorted(expected - passed)}")
    for witness in sorted(expected):
        print("pass", witness)
    print(f"M36: {len(expected)} offline witnesses passed, {len(live)} require separate integration logs")
