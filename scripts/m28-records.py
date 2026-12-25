"""Check inherited scope and exact exported API changes without external services."""
import csv
from pathlib import Path
import re

root = Path(__file__).resolve().parents[1]
plans = root / "plans"


def matrix(stage):
    path = plans / f"m{stage}/Hyperf_Go_M{stage}_108组件迁移进度.csv"
    with path.open(encoding="utf-8-sig", newline="") as f:
        return list(csv.reader(f))


old, new = matrix(27), matrix(28)
if len(old) != 109 or len(new) != 109:
    raise SystemExit("expected 108 components")
targets = {
    "hyperf/rate-limit": "TestBudgetBounds TestSharedAdmission TestLiveSharedBudget",
    "hyperf/retry": "TestRetrySchedule",
    "hyperf/circuit-breaker": "TestWindowBreaker",
    "hyperf/load-balancer": "TestWeightedRandom TestNodeRecovery TestPoolFailover",
    "hyperf/service-governance": "TestGroupRollback",
}
tests = set()
for i, (previous, current) in enumerate(zip(old, new)):
    if current[:-2] != previous or len(current) != len(new[0]):
        raise SystemExit(f"M27 matrix drift at {i+1}")
    if not i:
        continue
    pkg = current[0]
    if pkg in targets:
        if current[-2] != targets[pkg] or not current[-1]:
            raise SystemExit(pkg)
        tests.update(current[-2].split())
    elif current[-2:] != ["沿用 M27", "未作专项复核"]:
        raise SystemExit(pkg)
if len(tests) != 9:
    raise SystemExit("need nine test witnesses")
for folder in ("web", "cache", "governance", "discovery", "rpc"):
    for src in (root / "src" / folder).glob("*_test.go"):
        tests.difference_update(re.findall(r"^func (Test\w+)\(", src.read_text(), re.M))
if tests:
    raise SystemExit(f"missing tests: {tests}")
base = (plans / "m27/api.txt").read_text().splitlines()
added = (plans / "m28/api-additions.txt").read_text().splitlines()
current = (plans / "m28/api.txt").read_text().splitlines()
if sorted(base + added) != current or len(set(current)) != len(base) + 10:
    raise SystemExit("unexpected public API change")
print("M28 scope: 5 targeted packages, 103 inherited, 9 witnesses, 10 API entries added")
