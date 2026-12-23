"""Check the two complete runs, keeping contract cases and probe traces separate."""
from collections import Counter
from pathlib import Path
import hashlib
import json
import re

root = Path(__file__).resolve().parent
hosts = ("std", "kratos", "gf", "zero", "laravel")
cases = ("submit retry invalid malformed unknown backend panic canceled expired "
         "consumer consumeInvalid consumeStore consumePanic consumeCanceled "
         "cross instance stop listener_failure concurrent").split()
modes = {"regular": (".log", 3), "race": (".race.log", 1)}
methods = ["manual", "generated"]
expected = {f"TestHost/{method}/{case}" for method in methods for case in cases}
report = {
    "go": (root / "raw" / "go-version.txt").read_text().splitlines()[0],
    "assemblies": methods, "contract_cases": cases,
    "hosts": {}, "unique_contract_cells": 0, "unique_transport_probes": 0,
    "runs": {k: v[1] for k, v in modes.items()},
}

def check(ok, cause):
    if not ok:
        raise SystemExit(cause)

def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()

for line in (root / "raw" / "inputs.sha256").read_text().splitlines():
    saved, name = line.split("  ", 1)
    check(digest(root / name) == saved, f"Input changed after test: {name}")

for host in hosts:
    check(digest(root / host / "check_test.go") == digest(root / "std/check_test.go"),
          f"Probe implementation differs: {host}")
    probes = {"TestHTTPBoundary"}
    if host == "laravel":
        probes |= {"TestNativeContext", "TestOuterHTTP"}
    counts = {}
    traces = {}
    for mode, (extension, repeats) in modes.items():
        path = root / "raw" / (host + extension)
        data = path.read_text()
        check(re.search(r"^ok\s+g0e\.local/hosts/" + host + r"\s", data, re.M)
              and "--- SKIP" not in data and "--- FAIL" not in data
              and "DATA RACE" not in data, f"Unsuccessful run: {path}")
        if mode == "regular":
            for token in ("all modules verified", "+ go mod tidy -diff", "+ go vet -mod=readonly"):
                check(token in data, f"{token} missing from {path}")
        passed = Counter(re.findall(r"^\s*--- PASS: (\S+) ", data, re.M))
        check(passed == Counter({x: repeats for x in expected | probes |
              {"TestHost", "TestHost/manual", "TestHost/generated"}}), f"Wrong case counts: {path}")
        counts[mode] = {"contract_pass": sum(passed[x] for x in expected),
                        "probe_pass": sum(passed[x] for x in probes)}
        for name in sorted(probes):
            runs = re.findall(r"=== RUN\s+" + name + r"\n(.*?)--- PASS: " + name + r" ", data, re.S)
            values = [re.search(r"transport trace (\S+)", v).group(1) for v in runs]
            check(len(values) == repeats and len(set(values)) == 1, f"Trace drift: {path} {name}")
            check(traces.setdefault(name, values[0]) == values[0], f"Race trace differs: {path} {name}")
    report["hosts"][host] = {"counts": counts, "traces": traces}
    report["unique_contract_cells"] += len(expected)
    report["unique_transport_probes"] += len(probes)
(root / "summary.json").write_text(json.dumps(report, indent=2) + "\n")
print(f'{report["unique_contract_cells"]} host/assembly/case combinations, '
      f'{report["unique_transport_probes"]} transport probes confirmed.')
