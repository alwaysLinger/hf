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


old, new = matrix(28), matrix(29)
if len(old) != 109 or len(new) != 109:
    raise SystemExit("expected 108 components")
targets = {
    "hyperf/async-queue": "TestInboxInputs TestRetryHint TestReliableConfig TestReliableAttempt TestM17InvocationReliable TestLiveInboxCommit TestLiveDeferredReplay TestLiveReliableRace TestLiveReliableRestart TestLiveJobCrash TestM23LostReceipts TestLiveGenerationAndStats",
    "hyperf/amqp": "TestDeadQueueInputs TestLiveNativeDeadLetter TestLiveDisconnectAfterCommit TestLiveMandatoryAndRecovery",
}
tests = set()
for i, (previous, current) in enumerate(zip(old, new)):
    if current[:-2] != previous or len(current) != len(new[0]):
        raise SystemExit(f"M28 matrix drift at {i+1}")
    if not i:
        continue
    pkg = current[0]
    if pkg in targets:
        if current[-2] != targets[pkg] or not current[-1]:
            raise SystemExit(pkg)
        tests.update(current[-2].split())
    elif current[-2:] != ["沿用 M28", "未作专项复核"]:
        raise SystemExit(pkg)
if len(tests) != 16:
    raise SystemExit("need sixteen test witnesses")
for folder in ("queue/outbox", "queue/rabbit", "queue/reliable"):
    for src in (root / "src" / folder).glob("*_test.go"):
        tests.difference_update(re.findall(r"^func (Test\w+)\(", src.read_text(), re.M))
if tests:
    raise SystemExit(f"missing tests: {tests}")
base = (plans / "m28/api.txt").read_text().splitlines()
added = (plans / "m29/api-additions.txt").read_text().splitlines()
current = (plans / "m29/api.txt").read_text().splitlines()
if sorted(base + added) != current or len(set(current)) != len(base) + 5:
    raise SystemExit("unexpected public API change")
print("M29 scope: 2 targeted packages, 106 inherited, 16 witnesses, 5 API entries added")
