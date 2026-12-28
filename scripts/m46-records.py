"""Check M46 scope and evidence identity offline. Replay measurements separately."""
import argparse
from collections import Counter
from hashlib import sha256
import json
from pathlib import Path
import re
import runpy

ROOT = Path(__file__).resolve().parents[1]
PLAN = ROOT / "plans/m46"
M45 = runpy.run_path(str(ROOT / "scripts/m45-records.py"))
M42, M43, M44 = (M45[key] for key in ("M42", "M43", "M44"))
BASE = "64343d42ab6d39fda28ddfbb2ad718ade1e48906"
TARGETS = dict(M45["TARGETS"])
TARGETS["database"] += " src/fixtures/m46/connect.go.tmpl src/fixtures/m46/connect.patch"
TARGETS["redis"] += " scripts/m46_queues.py"
LOAD = "scripts/m46-run.py scripts/m46-report.py plans/m46/evidence/"
STATIC = "docs/core/support.md plans/m46/support.md"
SUMMARIES = {v: f"evidence/{v}/summary.json" for v in M42["VERSIONS"]}


def check(ok, message):
    if not ok:
        raise SystemExit("M46: " + message)


def review():
    previous = ROOT / "plans/m45/Hyperf_Go_M45_108组件迁移进度.csv"
    check(sha256(previous.read_bytes()).hexdigest() ==
          "fa9fc80d3609041626b0c5ffaf4d93714fab7fe4e80aadf05520398f3a607f2e", "M45 matrix changed")
    # Reuse the P0 list, API snapshot, test definitions and PHP difference checks.
    p0 = M44["history"]()
    old, new = (M42["matrix"](n) for n in (45, 46))
    fields = ["M46 判定", "M46 复核范围", "M46 直接证据", "M46 后续动作"]
    check(len(old) == len(new) == 109 and new[0] == old[0] + fields, "matrix shape")
    check(TARGETS.keys() == M44["TARGETS"].keys() and len(TARGETS) == 8, "load targets")
    rows, paths = [], set()
    for previous, current in zip(old[1:], new[1:], strict=True):
        name = previous[0].removeprefix("hyperf/")
        check(current[:-4] == previous and current[-4] == previous[-4], f"history or classification for {name}")
        if name not in p0:
            check(current[-3:] == ["未作专项复核", "沿用 M45", "沿用原剩余边界"], f"unexpected review of {name}")
            continue
        scope, evidence, action = current[-3:]
        load = name in TARGETS
        expected = f"{TARGETS[name]} {LOAD}" if load else STATIC
        check(evidence == expected, f"incorrect evidence for {name}")
        rows.append([f"`{name}`", "负载" if load else "静态", scope, action])
        paths.update(evidence.split())
    check(Counter(r[-4] for r in new[1:]) == {"部分迁移": 94, "Go 原生替代": 10, "无需迁移": 2, "尚未实现": 2},
          "classification totals")
    text = (PLAN / "support.md").read_text()
    check(len(rows) == 15 and M42["table"](text, r"\| `", 4) == rows, "P0 support table")
    cases = re.findall(r"`([a-z/]+:Test\w+)`", text)
    check(len(cases) == 6 and set(cases) == M42["LIVE"], "isolated test list")
    markers = ["/commit/" + sha for sha in (BASE, M45["BASE"], M44["BASE"], M43["CANDIDATE"])]
    markers += ["/actions/runs/51943122014", "/actions/runs/51973000140/attempts/3",
                "/actions/runs/52045817591/attempts/1", "/actions/runs/52090761946/attempts/1",
                "../m41/api.txt", "../m43/support.md#按组件核对", "../m45/support.md#隔离回归",
                "/tree/" + M43["UPSTREAM"], M43["ARCHIVE"], *SUMMARIES.values()]
    check(all(marker in text for marker in markers), "baseline, historical runs, PHP, API or summary links")
    return paths


def references(paths):
    for item in sorted(paths):
        path = ROOT / item
        check(path.is_dir() if item.endswith("/") else path.is_file(), f"missing {item}")
    for version, item in SUMMARIES.items():
        path = PLAN / item
        check(path.is_file(), f"missing {item}")
        data = json.loads(path.read_bytes())
        check(isinstance(data, dict) and data.get("go") == version and data.get("candidate") == BASE and
              data.get("mode") == "full", f"unexpected deployment in {item}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--scope-only", action="store_true", help="check scope before measuring")
    args = parser.parse_args()
    paths = review()
    if not args.scope_only:
        references(paths)
    print("M46: 108 rows, 8 load targets, 7 static P0, 93 inherited, 25 offline + 6 isolated cases listed,",
          "scope only" if args.scope_only else "evidence references checked")
