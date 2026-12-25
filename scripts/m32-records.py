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


old, new = matrix(31), matrix(32)
if len(old) != 109 or len(new) != 109:
    raise SystemExit("expected 108 components")
targets = {
    "hyperf/logger": "TestSentryStreams TestLiveSentryRelay",
    "hyperf/metric": "TestSentryStreams TestSentryProvider TestLiveSentryRelay",
    "hyperf/tracer": "TestBridge TestSentryProvider TestCPUProfile TestCPUProfileCancel",
    "hyperf/di": "TestSentryProvider TestSentryProviderRollback",
    "hyperf/exception-handler": "TestReportFailures TestSentryEnvelope TestSentryBackpressure TestSentryShutdown TestLiveSentryRelay",
}
tests = set()
for i, (previous, current) in enumerate(zip(old, new)):
    if current[:-2] != previous or len(current) != len(new[0]):
        raise SystemExit(f"M31 matrix drift at {i+1}")
    if not i:
        continue
    pkg = current[0]
    if pkg in targets:
        if current[-2] != targets[pkg] or not current[-1]:
            raise SystemExit(pkg)
        tests.update(current[-2].split())
    elif current[-2:] != ["沿用 M31", "未作专项复核"]:
        raise SystemExit(pkg)
if len(tests) != 11:
    raise SystemExit("need eleven test witnesses")
for folder in ("telemetry", "telemetry/otel", "telemetry/otlp", "sentry", "web"):
    for src in (root / "src" / folder).glob("*_test.go"):
        tests.difference_update(re.findall(r"^func (Test\w+)\(", src.read_text(), re.M))
if tests:
    raise SystemExit(f"missing tests: {tests}")
base = (plans / "m31/api.txt").read_text().splitlines()
added = (plans / "m32/api-additions.txt").read_text().splitlines()
current = (plans / "m32/api.txt").read_text().splitlines()
if sorted(base + added) != current or len(set(current)) != len(base) + 21:
    raise SystemExit("unexpected public API change")
print("M32 scope: 5 targeted packages, 103 inherited, 11 witnesses, 21 API entries added")
