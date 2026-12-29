"""Check HF component coverage, optionally running Go witnesses or verifying Hyperf 3.2.9."""
import argparse
from collections import Counter, defaultdict, namedtuple
import csv
from hashlib import sha256
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tarfile

ROOT = Path(__file__).resolve().parents[3]
INVENTORY = ROOT / "internal/acceptance/testdata/components/inventory.csv"
COVERAGE = ROOT / "internal/skills/testdata/coverage.json"
# hyperf/hyperf v3.2.9 at 111f4122bbd2551726df980a01c040e88bdb4d09
ARCHIVE = "5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33"
Component = namedtuple("Component", "name priority entry symbol topic php_files implementation test_file test lane")


def require(ok, reason):
    if not ok:
        raise SystemExit(f"Components: {reason}")


def go_source(name, test=False):
    path = ROOT / name
    excluded = {"archive", "vendor", "testdata", "fixtures", ".."}
    if not test:
        excluded.add("labs")
    require(not Path(name).is_absolute() and name.endswith(".go") and name.endswith("_test.go") == test
            and not excluded.intersection(Path(name).parts) and path.resolve() == path and path.is_file(),
            f"missing or invalid Go source: {name}")
    return path


def inventory():
    with INVENTORY.open(encoding="utf-8", newline="") as stream:
        reader = csv.reader(stream)
        require(next(reader, []) == list(Component._fields), "inventory columns")
        rows = []
        for line, fields in enumerate(reader, 2):
            require(len(fields) == len(Component._fields) and all(s.strip() for s in fields), f"line {line}")
            rows.append(Component(*fields))
    status = json.loads(COVERAGE.read_text(encoding="utf-8"))["components"]
    require(len(rows) == 108 and [r.name for r in rows] == list(status), "package names or order changed")
    require(Counter(status.values()) == {"部分迁移": 94, "Go 原生替代": 10, "无需迁移": 2, "尚未实现": 2},
            "classification totals")
    require(Counter(r.priority for r in rows) == {"P0": 15, "P1": 48, "P2": 31, "—": 14}, "priority totals")
    require(Counter(r.lane for r in rows) == {"离线": 78, "数据服务": 9, "PHP": 5, "配置中心": 5,
                                             "消息代理": 4, "服务发现": 3, "无": 2, "GTID": 1, "PostgreSQL": 1},
            "test environment totals")
    tests = {}
    for r in rows:
        require(r.entry.startswith(f"src/{r.name}/") and r.entry.endswith(".php")
                and r.php_files.isdecimal() and int(r.php_files) > 0, f"{r.name}: invalid PHP entry")
        require((r.priority != "—") == (status[r.name] == "部分迁移"), f"{r.name}: priority")
        if r.name in {"reactive-x", "config-aliyun-acm"}:
            require(status[r.name] == "尚未实现" and (r.implementation, r.test_file, r.test, r.lane)
                    == ("-", "—", "-", "无"), f"{r.name}: unsupported claim")
            continue
        if r.implementation.endswith(".go"):
            go_source(r.implementation)
        else:
            require(status[r.name] in {"Go 原生替代", "无需迁移"}, f"{r.name}: Go source required")
        file = go_source(r.test_file, test=True)
        require(re.fullmatch(r"Test\w+", r.test) and
                re.search(rf"^func {r.test}\(", file.read_text(), re.M), f"{r.test_file}: missing {r.test}")
        key = (file.parent, r.test)
        require(tests.setdefault(key, r.lane) == r.lane, f"{r.name}: conflicting test environments")
    require(sum(int(r.php_files) for r in rows) == 2011, "PHP file count")
    require(len(tests) == 99 and Counter(tests.values())["离线"] == 72, "expected 72 offline + 27 conditional tests")
    print("108 components, 72 offline + 27 conditional distinct Go tests, 2 unimplemented", flush=True)
    return rows, tests


def verify_upstream(source, rows):
    # Compare the extracted files used by PHP to the pinned archive. Never extract here.
    archive = source.parent / "hyperf.tar.gz"
    require(archive.is_file() and sha256(archive.read_bytes()).hexdigest() == ARCHIVE, f"invalid {archive}")
    topics = {f"docs/zh-cn/{r.topic}.md" for r in rows}
    files = set()
    counts = Counter()
    with tarfile.open(archive, "r:gz") as tar:
        for member in tar:
            if not member.isfile():
                continue
            path = member.name.partition("/")[2]
            if path not in topics and not re.fullmatch(r"src/[^/]+/(composer\.json|(?:src|output)/.+\.php)", path):
                continue
            file = source / path
            raw = tar.extractfile(member).read()
            require(raw and file.resolve() == file and file.is_file() and file.read_bytes() == raw,
                    f"upstream mismatch: {path}")
            files.add(path)
            if path.endswith(".php"):
                counts[path.split("/")[1]] += 1
    packages = {p.split("/")[1] for p in files if p.endswith("/composer.json")}
    require(packages == {r.name for r in rows}, "Composer package drift")
    require(topics <= files, f"missing topics: {sorted(topics - files)}")
    for pattern in ("src/*/composer.json", "src/*/src/**/*.php", "src/*/output/**/*.php"):
        for path in source.glob(pattern):
            require(path.relative_to(source).as_posix() in files, f"extra upstream file: {path}")
    for r in rows:
        composer = source / "src" / r.name / "composer.json"
        require(json.loads(composer.read_bytes())["name"] == f"hyperf/{r.name}", f"invalid {composer}")
        require(counts[r.name] == int(r.php_files) and r.entry in files, f"{r.name}: PHP inventory drift")
        pattern = rf"\b(?:trait|interface|class|enum|function)\s+&?{re.escape(r.symbol)}\b"
        require(re.search(pattern, (source / r.entry).read_text()), f"{r.entry}: missing declaration {r.symbol}")
    print(f"Hyperf 3.2.9: {len(rows)} packages and declarations, {sum(counts.values())} PHP files, "
          f"{len(topics)} documentation pages matched")


def verify_events(events, expected):
    actions = defaultdict(list)
    for event in events:
        test = event.get("Test", "")
        package = event.get("Package")
        action = event["Action"]
        if action == "skip" and expected.get((package, test.partition("/")[0])) == "离线":
            raise SystemExit(f"unexpected skip: {package}.{test}")
        key = package, test
        if key in expected and action in ("run", "pass", "skip", "fail"):
            actions[key].append(action)
    for key, lane in sorted(expected.items()):
        require(actions[key] in (["run", "pass"], ["run", "skip"]), f"missing or failed {key}: {actions[key]}")
        print(actions[key][-1], *key, lane, sep="\t")
    return Counter(a[-1] for a in actions.values())


def run(tests):
    env = {k: v for k, v in os.environ.items() if not re.match(r"^(M\d+[A-Z]?_|HF_|HYPERF_|OTEL_)", k)}
    env.update(GOWORK="off", GOTOOLCHAIN="local", GORACE="atexit_sleep_ms=0")
    groups = defaultdict(dict)
    for (directory, test), lane in tests.items():
        module = next(p for p in (directory, *directory.parents) if (p / "go.mod").is_file())
        package = f"github.com/hyperf/hf/{directory.relative_to(ROOT)}"
        groups[module][package, test] = lane
    print(subprocess.check_output(["go", "version"], cwd=ROOT, text=True, env=env).strip(), flush=True)
    totals = Counter()
    for module, expected in sorted(groups.items()):
        expr = "^(" + "|".join(sorted({test for _, test in expected})) + ")$"
        cmd = ["go", "test", "-mod=readonly", "-race", "-count=1", "-json", "-run", expr]
        result = subprocess.run(cmd + sorted({pkg for pkg, _ in expected}), cwd=module, text=True,
                                env=env, stdout=subprocess.PIPE)
        events = [json.loads(line) for line in result.stdout.splitlines()]
        if result.returncode:
            for event in events:
                print(event.get("Output", ""), end="", file=sys.stderr)
            raise SystemExit(f"go test failed in {module}")
        totals.update(verify_events(events, expected))
    print(f"Go tests: {totals['pass']} passed, {totals['skip']} skipped")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="run selected Go tests, reject new skips")
    parser.add_argument("--upstream", type=Path, help="extracted Hyperf source next to hyperf.tar.gz")
    args = parser.parse_args()
    components, selected = inventory()
    if args.upstream:
        verify_upstream(args.upstream.resolve(), components)
    if args.check:
        run(selected)
