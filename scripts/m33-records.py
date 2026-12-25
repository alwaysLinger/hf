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


old, new = matrix(32), matrix(33)
if len(old) != 109 or len(new) != 109:
    raise SystemExit("expected 108 components")
targets = {
    "hyperf/config": "TestM16CompilerProfile TestComponentProfiles",
    "hyperf/di": "TestComponentGraph TestComponentGraphErrors TestM15Components",
    "hyperf/framework": "TestStarterComponents TestComponentProfiles",
    "hyperf/db-connection": "TestComponentProfiles TestComponentLive",
    "hyperf/redis": "TestComponentProfiles TestComponentLive",
    "hyperf/async-queue": "TestComponentLive",
    "hyperf/tracer": "TestSentryProvider TestComponentHTTP TestComponentProfiles",
}
tests = set()
for i, (previous, current) in enumerate(zip(old, new)):
    if current[:-2] != previous or len(current) != len(new[0]):
        raise SystemExit(f"M32 matrix drift at {i+1}")
    if not i:
        continue
    pkg = current[0]
    if pkg in targets:
        if current[-2] != targets[pkg] or not current[-1]:
            raise SystemExit(pkg)
        tests.update(current[-2].split())
    elif current[-2:] != ["沿用 M32", "未作专项复核"]:
        raise SystemExit(pkg)
if len(tests) != 9:
    raise SystemExit("need nine test witnesses")
for folder in (".", "cmd/hf", "internal/compiler", "sentry", "fixtures/m33"):
    for src in (root / "src" / folder).glob("*_test.go*"):
        tests.difference_update(re.findall(r"^func (Test\w+)\(", src.read_text(), re.M))
if tests:
    raise SystemExit(f"missing tests: {tests}")
base = (plans / "m32/api.txt").read_text().splitlines()
added = (plans / "m33/api-additions.txt").read_text().splitlines()
current = (plans / "m33/api.txt").read_text().splitlines()
if sorted(base + added) != current or len(set(current)) != len(base) + 35:
    raise SystemExit("unexpected public API change")
print("M33 scope: 7 targeted packages, 101 inherited, 9 witnesses, 35 API entries added")
