"""Check M37 scope and public API additions. Executions are verified separately."""
import csv
from pathlib import Path
import re

root = Path(__file__).resolve().parents[1]
plans = root / "plans"


def matrix(n):
    path = plans / f"m{n}/Hyperf_Go_M{n}_108组件迁移进度.csv"
    with path.open(encoding="utf-8-sig", newline="") as f:
        return list(csv.reader(f))


old, new = matrix(36), matrix(37)
fields = ["M37 判定", "M37 复核范围", "M37 直接证据", "M37 后续动作"]
if len(old) != 109 or len(new) != 109 or old[0] + fields != new[0]:
    raise SystemExit("M37: expected 108 rows and four review columns")
targets = {
    "database": "TestM37CommitOutcomes TestM37CommitReplyMySQL TestLiveConnectionRecovery",
    "db-connection": "TestM37PositionGuard TestLiveReplica/TestM37PositionSwitch TestM37CommitOutcomes",
    "database-pgsql": "TestM37InvalidationsPostgreSQL TestInvalidationsPostgreSQL",
    "model-cache": "TestM37InvalidationGuards TestM37InvalidationRecovery TestM37InvalidationsPostgreSQL TestLiveInvalidations",
    "cache": "TestM37InvalidationRecovery TestM37InvalidationsPostgreSQL",
    "redis": "TestM37SentinelFailover",
    "async-queue": "TestM37SentinelFailover",
}
tests = set()
for prior, row in zip(old[1:], new[1:]):
    name = prior[0].removeprefix("hyperf/")
    if row[:-4] != prior or row[-4] != prior[-4] or not all(s.strip() for s in row[-3:]):
        raise SystemExit(f"M37: history, classification or review drift for {name}")
    if name in targets:
        if row[-2] != targets[name]:
            raise SystemExit(f"M37: unexpected tests for {name}")
        tests.update(row[-2].split())
    elif row[-3:] != ["未作专项复核", "沿用 M36", "沿用原剩余边界"]:
        raise SystemExit(f"M37: unexpected scope for {name}")

missing = {test.split("/")[0] for test in tests}
for folder in ("data", "database", "modelcache", "queue/redisstream", "labs/dialects"):
    for f in (root / "src" / folder).glob("*_test.go"):
        missing.difference_update(re.findall(r"^func (Test\w+)\(", f.read_text(), re.M))
if missing or 't.Run("TestM37PositionSwitch"' not in (root / "src/database/replica_test.go").read_text():
    raise SystemExit(f"M37: missing witnesses or GTID switch subtest: {missing}")

base = (plans / "m34/api.txt").read_text().splitlines()
added = (plans / "m37/api-additions.txt").read_text().splitlines()
current = (plans / "m37/api.txt").read_text().splitlines()
if sorted(base + added) != current or len(set(current)) != len(base) + 1 or len(added) != 1:
    raise SystemExit("M37: expected exactly one new API entry")
print(f"M37: 108 rows, {len(targets)} targeted, {len(tests)} witnesses, one public API addition")
