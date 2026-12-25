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


old, new = matrix(30), matrix(31)
if len(old) != 109 or len(new) != 109:
    raise SystemExit("expected 108 components")
targets = {
    "hyperf/tracer": "TestBridge TestBridgeMixedParents TestOTLPSDK TestOTLPCollector TestLiveQueueTrace",
    "hyperf/metric": "TestSignalsPrometheus TestSignalsConcurrent TestGuardSignals",
    "hyperf/logger": "TestSignalsCorrelation TestSignalsRecorder",
    "hyperf/exception-handler": "TestReportFailures TestSentryEnvelope TestSentryBackpressure TestSentryShutdown",
    "hyperf/async-queue": "TestDelayedTrace TestLiveQueueTrace",
}
tests = set()
for i, (previous, current) in enumerate(zip(old, new)):
    if current[:-2] != previous or len(current) != len(new[0]):
        raise SystemExit(f"M30 matrix drift at {i+1}")
    if not i:
        continue
    pkg = current[0]
    if pkg in targets:
        if current[-2] != targets[pkg] or not current[-1]:
            raise SystemExit(pkg)
        tests.update(current[-2].split())
    elif current[-2:] != ["沿用 M30", "未作专项复核"]:
        raise SystemExit(pkg)
if len(tests) != 15:
    raise SystemExit("need fifteen test witnesses")
for folder in ("telemetry", "telemetry/otel", "telemetry/otlp", "sentry", "web"):
    for src in (root / "src" / folder).glob("*_test.go"):
        tests.difference_update(re.findall(r"^func (Test\w+)\(", src.read_text(), re.M))
if tests:
    raise SystemExit(f"missing tests: {tests}")
base = (plans / "m30/api.txt").read_text().splitlines()
added = (plans / "m31/api-additions.txt").read_text().splitlines()
current = (plans / "m31/api.txt").read_text().splitlines()
if sorted(base + added) != current or len(set(current)) != len(base) + 20:
    raise SystemExit("unexpected public API change")
print("M31 scope: 5 targeted packages, 103 inherited, 15 witnesses, 20 API entries added")
