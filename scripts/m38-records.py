"""Check M38 inventory and evidence locations. Live runs verify the actual outcomes."""
import csv
from pathlib import Path
import re

root = Path(__file__).resolve().parents[1]


def matrix(n):
    path = root / "plans" / f"m{n}" / f"Hyperf_Go_M{n}_108组件迁移进度.csv"
    with path.open(encoding="utf-8-sig", newline="") as f:
        return list(csv.reader(f))


old, new = matrix(37), matrix(38)
fields = ["M38 判定", "M38 复核范围", "M38 直接证据", "M38 后续动作"]
if len(old) != 109 or len(new) != 109 or old[0] + fields != new[0]:
    raise SystemExit("M38: expected 108 rows with four review columns")

targets = {
    "service-governance": ("discovery", "TestGroupRollback TestM38GroupOwnership TestM38ConsulRollback TestM38NacosRollback"),
    "service-governance-consul": ("discovery", "TestM38ConsulRollback"),
    "service-governance-nacos": ("discovery", "TestM38NacosRollback"),
    "consul": ("discovery", "TestM38GroupOwnership TestM38ConsulRollback"),
    "nacos": ("discovery", "TestM38NacosRollback"),
    "kafka": ("queue/kafka", "TestDeliveryFence TestM38KafkaFailover"),
    "nats": ("queue/nats", "TestM38JetStreamFailover"),
    "amqp": ("queue/rabbit", "TestM38QuorumFailover"),
    "async-queue": ("queue/rabbit", "TestM38QuorumFailover"),
}
witnesses = set()
for prior, row in zip(old[1:], new[1:]):
    name = prior[0].removeprefix("hyperf/")
    if row[:-4] != prior or row[-4] != prior[-4] or not all(s.strip() for s in row[-3:]):
        raise SystemExit(f"M38: history or review drift for {name}")
    if name in targets:
        folder, expected = targets.pop(name)
        if row[-2] != expected:
            raise SystemExit(f"M38: wrong witnesses for {name}")
        witnesses.update((folder, test) for test in expected.split())
    elif row[-3:] != ["未作专项复核", "沿用 M37", "沿用原剩余边界"]:
        raise SystemExit(f"M38: unexpected review of {name}")
if targets or len(witnesses) != 8:
    raise SystemExit(f"M38: missing reviews {targets} or incomplete evidence")
for folder, test in witnesses:
    files = (root / "src" / folder).glob("*_test.go")
    if not any(re.search(rf"^func {test}\(", f.read_text(), re.M) for f in files):
        raise SystemExit(f"M38: missing {folder}/{test}")
print("M38: 108 rows, 9 targeted, 99 inherited, 8 witnesses")
