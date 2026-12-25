"""Run the selected Go witnesses without enabling live dependencies; preserve skips."""
import argparse
import collections
import json
import os
from pathlib import Path
import re
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]


def cases():
    index = collections.defaultdict(list)
    for file in (ROOT / "src").rglob("*_test.go"):
        if set(file.relative_to(ROOT).parts) & {"archive", "vendor", "testdata", "fixtures"}:
            continue
        for name in re.findall(r"^func (Test\w+)\(", file.read_text(), re.M):
            index[name].append(file.relative_to(ROOT))
    results = {}
    for line in (ROOT / "plans/m19/scope.psv").read_text().splitlines():
        name, priority, symbol, topic, entry, test, verified, gap = line.split("|")
        if name in results or not all((symbol, verified, topic, gap)):
            raise SystemExit(f"invalid/duplicate component: {name}")
        file = None
        if priority == "X":
            if entry != "-" or test != "-":
                raise SystemExit(f"unexpected Go witness for {name}")
        else:
            if entry.startswith("@"):
                if priority != "N":
                    raise SystemExit(f"native alternative requires N: {name}")
            else:
                path = Path(f"src/{entry}.go")
                if (not (ROOT / path).is_file() or path.name.endswith("_test.go")
                        or set(path.parts) & {"archive", "labs", "testdata", "fixtures", ".."}):
                    raise SystemExit(f"missing mainline implementation: {path}")
            found = index[test]
            if len(found) > 1:
                found = [p for p in found if p.parent == Path(f"src/{entry}").parent]
            if len(found) != 1:
                raise SystemExit(f"ambiguous or missing test: {name} {test}")
            file = found[0]
        results[name] = (priority, symbol, topic, entry, test, verified, gap, file)
    return results


def run():
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true", help="reject missing tests or a new skip")
    args = parser.parse_args()
    selected = cases()
    env = {k: v for k, v in os.environ.items()
           if not re.match(r"^(M\d+[A-Z]?_|HF_|HYPERF_|OTEL_)", k)}
    env.update(GOWORK="off", GOTOOLCHAIN="local", GORACE="atexit_sleep_ms=0")
    groups = collections.defaultdict(dict)
    for _, _, _, _, test, _, _, file in selected.values():
        if file:
            root = next(p for p in (ROOT / file).parents if (p / "go.mod").is_file())
            package = (ROOT / file).parent.relative_to(root)
            mod = (root / "go.mod").read_text().split()[1]
            groups[root][(str(Path(mod) / package), test)] = "./" + str(package)
    version = subprocess.check_output(["go", "version"], text=True, env=env).strip()
    print(version, flush=True)
    expected = {}
    if args.check:
        # The two stable inventories agree. Check newer compilers, including
        # release candidates, against the most recent stable inventory.
        tag = "126" if "go1.26." in version else "127"
        baseline = ROOT / f"plans/m19/audit-go{tag}.txt"
        for line in baseline.read_text().splitlines()[1:]:
            action, package, test = line.split("\t")
            # Historical logs keep the import path used at the time of the run.
            legacy = "github.com/huangdijia/hyperf-go/"
            if package.startswith(legacy):
                package = "github.com/hyperf/hyperf-go/" + package[len(legacy):]
            expected[package, test] = action
        if set(expected) != {key for group in groups.values() for key in group}:
            raise SystemExit("wrong set of M19 tests")
    for root, tests in sorted(groups.items()):
        expr = "^(" + "|".join(sorted({t for _, t in tests})) + ")$"
        cmd = ["go", "test", "-mod=readonly", "-race", "-count=1", "-json", "-run", expr]
        p = subprocess.run(cmd + sorted(set(tests.values())), cwd=root, text=True, env=env,
                           stdout=subprocess.PIPE)
        seen = {}
        for line in p.stdout.splitlines():
            event = json.loads(line)
            key = event.get("Package"), event.get("Test")
            if key in tests and event["Action"] in ("pass", "skip", "fail"):
                seen[key] = event["Action"]
            if p.returncode and event.get("Output"):
                print(event["Output"], file=sys.stderr, end="")
        if p.returncode or set(tests) != set(seen):
            raise SystemExit(f"missing or failed tests: {set(tests)-set(seen)}")
        for (package, test), action in sorted(seen.items()):
            if action == "skip" and expected.get((package, test)) == "pass":
                raise SystemExit(f"unexpected skipped test: {package}.{test}")
            print(action, package, test, sep="\t", flush=True)


if __name__ == "__main__":
    run()
