"""Validate the M39 review and recompute all three recorded long runs offline."""
import csv
import hashlib
import json
import re
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
VERSIONS = ("go1.26.12", "go1.27.0", "go1.28rc1")


def matrix(n):
    path = ROOT / "plans" / f"m{n}" / f"Hyperf_Go_M{n}_108组件迁移进度.csv"
    with path.open(encoding="utf-8-sig", newline="") as f:
        return list(csv.reader(f))


def review():
    old, new = matrix(38), matrix(39)
    fields = ["M39 判定", "M39 复核范围", "M39 直接证据", "M39 后续动作"]
    if len(old) != 109 or len(new) != 109 or old[0] + fields != new[0]:
        raise SystemExit("M39: expected 108 rows and four review columns")
    targets = {
        "config": "build.json latency.csv",
        "context": "latency.csv samples.csv",
        "di": "samples.csv run.json",
        "http-server": "latency.csv TestSentryHTTPTransaction",
        "exception-handler": "TestSentryDiagnostics TestErrorReportingSignals TestLiveSentryRelay",
        "tracer": "TestSentryHTTPTransaction TestComponentHTTP TestLiveSentryRelay",
        "server": "samples.csv run.json",
        "framework": "build.json run.json",
        "signal": "run.json",
        "cache": "latency.csv",
        "redis": "latency.csv run.json",
        "async-queue": "samples.csv run.json",
    }
    for test, file in (
        ("TestSentryDiagnostics", "sentry/diagnostics_test.go"),
        ("TestErrorReportingSignals", "telemetry/fault_test.go"),
        ("TestSentryHTTPTransaction", "sentry/http_transaction_test.go"),
        ("TestLiveSentryRelay", "sentry/relay_test.go"),
        ("TestComponentHTTP", "fixtures/m33/components_test.go.tmpl"),
    ):
        if f"func {test}(" not in (ROOT / "src" / file).read_text():
            raise SystemExit(f"M39: missing {file}/{test}")
    for prior, row in zip(old[1:], new[1:]):
        name = prior[0].removeprefix("hyperf/")
        if row[:-4] != prior or row[-4] != prior[-4] or not all(v.strip() for v in row[-3:]):
            raise SystemExit(f"M39: history or review drift for {name}")
        if name in targets:
            if row[-2] != targets.pop(name):
                raise SystemExit(f"M39: wrong witnesses for {name}")
        elif row[-3:] != ["未作专项复核", "沿用 M38", "沿用原剩余边界"]:
            raise SystemExit(f"M39: unexpected review of {name}")
    if targets:
        raise SystemExit(f"M39: missing reviews {targets}")


def evidence():
    fixture = ROOT / "src/fixtures/m39/entry.go.tmpl"
    digest = hashlib.sha256(fixture.read_bytes()).hexdigest()
    images = None
    for version in VERSIONS:
        path = ROOT / "plans/m39/evidence" / version
        build = json.loads((path / "build.json").read_text())
        if build["go"] != version or build["fixture_sha256"] != digest:
            raise SystemExit(f"M39: wrong toolchain or fixture for {version}")
        run = json.loads((path / "run.json").read_text())
        if images is None:
            images = run["images"]
        if (run["platform"] != "Linux/x86_64" or run["gomaxprocs"] != 2 or
                run["images"] != images or len(set(images)) != 2 or len(images) != 2 or
                not all(re.fullmatch("sha256:[0-9a-f]{64}", image) for image in images)):
            raise SystemExit(f"M39: inconsistent run environment for {version}")
        subprocess.run([sys.executable, ROOT / "scripts/m39-report.py", path], check=True)


if __name__ == "__main__":
    review()
    before = (ROOT / "plans/m37/api.txt").read_text().splitlines()
    additions = (ROOT / "plans/m39/api-additions.txt").read_text().splitlines()
    current = (ROOT / "plans/m39/api.txt").read_text().splitlines()
    if sorted(before + additions) != current or len(additions) != 7 or len(set(current)) != 1378:
        raise SystemExit("M39: expected seven additional Sentry and telemetry entries")
    evidence()
    print("M39: 108 rows, 12 targeted, 96 inherited, 3 full runs recomputed")
