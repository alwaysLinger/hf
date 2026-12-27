"""Verify M44 scope offline. Results of the load, regression and CI jobs are checked separately."""
import argparse
from hashlib import sha256
from pathlib import Path
import re
import runpy

ROOT = Path(__file__).resolve().parents[1]
PLAN = ROOT / "plans/m44"
M43 = runpy.run_path(str(ROOT / "scripts/m43-records.py"))
M42 = M43["PRIOR"]
BASE = "fb22606a9d00a9f6f50f6f23e05e1d0c37bd5803"
ENTRY = "src/fixtures/m42/entry.go.tmpl"
TARGETS = {
    "context": ENTRY,
    "di": ENTRY,
    "http-server": "scripts/m44-run.py",
    "framework": "scripts/m44-build.sh scripts/m44-run.py",
    "database": "src/queue/outbox/inbox.go",
    "cache": "src/cache/cache.go scripts/m44-run.py",
    "redis": "src/queue/redisstream/redis.go",
    "async-queue": "src/queue/partitions.go src/queue/reliable/queue.go src/queue/reliable/worker.go",
}
STATIC = "docs/core/support.md plans/m44/support.md"


def check(ok, reason):
    if not ok:
        raise SystemExit("M44: " + reason)


def history():
    previous = ROOT / "plans/m43/Hyperf_Go_M43_108组件迁移进度.csv"
    check(sha256(previous.read_bytes()).hexdigest() ==
          "aa2c2012a37e588897d15655c349271bb9539d46fbbbb54d9faf9f2975cf678c", "M43 matrix changed")
    # Reuse the support-table, API snapshot and test-definition checks, including
    # the 25 offline and six isolated witnesses and five PHP differences.
    p0 = M42["review"]()
    M42["support"](p0)
    M43["support"](p0, M43["matrix"](p0, scope_only=True))
    check(TARGETS.keys() == M43["REFERENCES"].keys() and len(TARGETS) == 8, "load selection")
    return p0


def matrix(p0, before, after):
    fields = ["M44 判定", "M44 复核范围", "M44 直接证据", "M44 后续动作"]
    check(len(before) == len(after) == 109 and after[0] == before[0] + fields, "matrix shape")
    rows, paths = [], set()
    for prior, current in zip(before[1:], after[1:]):
        name = prior[0].removeprefix("hyperf/")
        check(current[:-4] == prior and current[-4] == prior[-4], f"history, order or classification for {name}")
        if name not in p0:
            check(current[-3:] == ["未作专项复核", "沿用 M43", "沿用原剩余边界"], f"unexpected review of {name}")
            continue
        scope, evidence, action = current[-3:]
        load = name in TARGETS
        expected = TARGETS[name] + " scripts/m44-report.py plans/m44/evidence/" if load else STATIC
        check(evidence == expected, f"invalid evidence for {name}")
        paths.update(evidence.split())
        rows.append([f"`{name}`", "负载" if load else "静态", scope, action])
    return rows, paths


def support(text, rows):
    actual = M42["table"](text, r"\| `", 4)
    check(actual == rows and len(rows) == 15, "P0 names, scope or remaining boundaries")
    live = re.findall(r"`([a-z/]+:Test\w+)`", text)
    check(len(live) == 6 and set(live) == M42["LIVE"], "isolated test list")
    required = ["/commit/" + BASE, "/commit/" + M43["CANDIDATE"], "../m41/api.txt",
                "../m43/support.md#按组件核对", "/tree/" + M43["UPSTREAM"], M43["ARCHIVE"]]
    required.extend(f"/actions/runs/51973000140/attempts/{n}" for n in (1, 2, 3))
    check(all(marker in text for marker in required), "baseline, Actions, API or PHP references")


def references(paths):
    for item in sorted(paths):
        path = ROOT / item
        check(path.is_dir() if item.endswith("/") else path.is_file(), f"missing {item}")
    for version in M42["VERSIONS"]:
        for name in ("run.json", "latency.csv", "summary.json", "bursts.csv", "timeline.csv",
                     "schedule.csv", "markers.csv", "calibration.json", "plain.json", "detail.json"):
            path = PLAN / "evidence" / version / name
            check(path.is_file() and path.stat().st_size > 0, f"missing {version}/{name}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--scope-only", action="store_true", help="check scope before recording measurements")
    args = parser.parse_args()
    rows, paths = matrix(history(), M42["matrix"](43), M42["matrix"](44))
    support((PLAN / "support.md").read_text(), rows)
    if not args.scope_only:
        references(paths)
    print("M44: 108 rows, 8 load targets, 7 static P0, 93 inherited, 25 offline + 6 isolated cases listed,",
          "scope only" if args.scope_only else "evidence references checked")
