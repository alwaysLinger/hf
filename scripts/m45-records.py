"""Check M45 coverage offline. Use m45-report.py for the measurements themselves."""
import argparse
from collections import Counter
from hashlib import sha256
import json
from pathlib import Path
import re
import runpy

ROOT = Path(__file__).resolve().parents[1]
PLAN = ROOT / "plans/m45"
M44 = runpy.run_path(str(ROOT / "scripts/m44-records.py"))
M43, M42 = M44["M43"], M44["M42"]
BASE = "339ebe819019cee9c9be518d11b87c1e6236a6e0"
TARGETS = {
    "context": M44["ENTRY"],
    "di": M44["ENTRY"],
    "http-server": M44["ENTRY"],
    "framework": M44["ENTRY"],
    "database": "src/queue/outbox/inbox.go",
    "cache": "src/cache/cache.go",
    "redis": "src/queue/reliable/queue.go src/queue/redisstream/redis.go",
    "async-queue": "src/queue/partitions.go src/queue/reliable/worker.go",
}
SUMMARIES = [f"evidence/{version}/summary.json" for version in M42["VERSIONS"]]
LOAD = "scripts/m45-run.py scripts/m45-report.py plans/m45/evidence/"
STATIC = "docs/core/support.md plans/m45/support.md"


def check(ok, message):
    if not ok:
        raise SystemExit("M45: " + message)


def review():
    previous = ROOT / "plans/m44/Hyperf_Go_M44_108组件迁移进度.csv"
    check(sha256(previous.read_bytes()).hexdigest() ==
          "3b56990632b9c191a04806eadd3af6e74e764e455d8ab8f8c81551677ec9e0af", "M44 matrix changed")
    # Check the inherited M36 test definitions, API snapshot and fixed PHP comparison.
    p0 = M44["history"]()
    old, new = (M42["matrix"](n) for n in (44, 45))
    check(TARGETS.keys() == M44["TARGETS"].keys() and len(TARGETS) == 8, "load selection")
    columns = ["M45 判定", "M45 复核范围", "M45 直接证据", "M45 后续动作"]
    check(len(old) == len(new) == 109 and new[0] == old[0] + columns, "matrix shape")
    counts = Counter(row[-4] for row in new[1:])
    check(counts == {"部分迁移": 94, "Go 原生替代": 10, "无需迁移": 2, "尚未实现": 2}, "classification totals")
    rows, paths = [], set()
    for prior, current in zip(old[1:], new[1:]):
        name = prior[0].removeprefix("hyperf/")
        check(current[:-4] == prior and current[-4] == prior[-4], f"history, order or classification for {name}")
        if name not in p0:
            check(current[-3:] == ["未作专项复核", "沿用 M44", "沿用原剩余边界"], f"unexpected scope for {name}")
            continue
        scope, evidence, action = current[-3:]
        load = name in TARGETS
        expected = f"{TARGETS[name]} {LOAD}" if load else STATIC
        check(evidence == expected, f"evidence for {name}")
        paths.update(evidence.split())
        rows.append([f"`{name}`", "负载" if load else "静态", scope, action])
    text = (PLAN / "support.md").read_text()
    check(len(rows) == 15 and M42["table"](text, r"\| `", 4) == rows, "P0 names, scope or actions")
    live = re.findall(r"`([a-z/]+:Test\w+)`", text)
    check(len(live) == 6 and set(live) == M42["LIVE"], "historical isolated tests")
    links = ["/commit/" + sha for sha in (BASE, M44["BASE"], M43["CANDIDATE"])]
    links += ["/actions/runs/51943122014", "/actions/runs/51973000140/attempts/3",
              "/actions/runs/52045817591/attempts/1", "../m41/api.txt", "../m43/support.md#按组件核对",
              "/tree/" + M43["UPSTREAM"], M43["ARCHIVE"], *SUMMARIES]
    check(all(link in text for link in links), "baseline, historical runs, PHP, API or summary links")
    return paths


def references(paths):
    for item in sorted(paths):
        path = ROOT / item
        check(path.is_dir() if item.endswith("/") else path.is_file(), f"missing {item}")
    for item in SUMMARIES:
        path = PLAN / item
        check(path.is_file(), f"missing {item}")
        data = json.loads(path.read_bytes())
        check(isinstance(data, dict) and data, f"empty or invalid {item}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--scope-only", action="store_true", help="check scope before archiving observations")
    args = parser.parse_args()
    paths = review()
    if not args.scope_only:
        references(paths)
    print("M45: 108 rows, 8 load targets, 7 static P0, 93 inherited, 25 offline + 6 isolated cases listed,",
          "scope only" if args.scope_only else "evidence references checked")
