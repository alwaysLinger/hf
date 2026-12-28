"""Check M48 scope, references and summary identities offline. Replay timings separately."""
import argparse
from collections import Counter
from hashlib import sha256
import json
from pathlib import Path
import re
import runpy

ROOT = Path(__file__).resolve().parents[1]
PLAN = ROOT / "plans/m48"
M47 = runpy.run_path(str(ROOT / "scripts/m47-records.py"))
M42, M43 = M47["M42"], M47["M43"]
BASE = "9145c0dbd9424ee285bd251b8c8c71e1839eff68"
PROTOCOL = "e8d9d4499abcf0203f4edf4017e9dc6f672d60d4e602a96ccff887b42f598c9e"
RUNS = (
    # Commit, Actions run, successful, cancelled, skipped, M47 jobs cited.
    ("69c8d8330e2557240b07c57ff57355ef7cbd1bcf", 52260053097, 27, 1, 22, (161611433179,)),
    (BASE, 52265052621, 28, 0, 22, (161627926765, 161627926862, 161627926889)),
)
TARGETS = dict(M47["TARGETS"])
TARGETS["framework"] += " plans/go.mod scripts/m48-module.py"
TARGETS["redis"] += " scripts/m48_watch.py scripts/m48-watch-test.py"
LOAD = "scripts/m48-run.py scripts/m48-report.py plans/m48/evidence/"
STATIC = "docs/core/support.md plans/m48/support.md"
SUMMARIES = {v: f"evidence/{v}/summary.json" for v in M42["VERSIONS"]}


def check(ok, message):
    if not ok:
        raise SystemExit("M48: " + message)


def review():
    previous = ROOT / "plans/m47/Hyperf_Go_M47_108组件迁移进度.csv"
    check(sha256(previous.read_bytes()).hexdigest() ==
          "5fe54049e6672bb8b57ca392b9d4921a5878d911404c826c6fc2cb61e0931be3", "M47 matrix changed")
    # Includes the prior API, upstream comparison and named test definitions.
    M47["review"]()
    addition = ("src/database\tfunc (*Database).MigrationCommand(ctx context.Context, dialect Dialect, "
                "history string, plan []Migration, command string, args []string) (string, error)")
    check(addition in (ROOT / "plans/api.txt").read_text().splitlines(), "migration API missing")
    check(sha256((PLAN / "protocol.md").read_bytes()).hexdigest() == PROTOCOL, "protocol changed")
    old, new = (M42["matrix"](n) for n in (47, 48))
    columns = ["M48 判定", "M48 复核范围", "M48 直接证据", "M48 后续动作"]
    check(len(old) == len(new) == 109 and new[0] == old[0] + columns, "matrix shape")
    rows, paths = [], set()
    for prior, row in zip(old[1:], new[1:], strict=True):
        name = prior[0].removeprefix("hyperf/")
        check(row[:-4] == prior and row[-4] == prior[-4], f"history, order or classification for {name}")
        if prior[4] != "P0":
            check(row[-3:] == ["未作专项复核", "沿用 M47", "沿用原剩余边界"], f"unexpected review of {name}")
            continue
        scope, evidence, action = row[-3:]
        load = name in TARGETS
        check(evidence == (f"{TARGETS[name]} {LOAD}" if load else STATIC), f"incorrect evidence for {name}")
        rows.append([f"`{name}`", "负载" if load else "静态", scope, action])
        paths.update(evidence.split())
    check(Counter(row[-4] for row in new[1:]) == {"部分迁移": 94, "Go 原生替代": 10, "无需迁移": 2, "尚未实现": 2},
          "classification totals")
    text = (PLAN / "support.md").read_text()
    check(Counter(r[1] for r in rows) == {"负载": 8, "静态": 7} and M42["table"](text, r"\| `", 4) == rows,
          "P0 table, scope or actions")
    cases = re.findall(r"`([a-z/]+:Test\w+)`", text)
    check(len(cases) == 6 and set(cases) == M42["LIVE"], "isolated test list")
    runs = M42["table"](text, r"\| \[", 5)
    check(len(runs) == len(RUNS), "M47 Actions runs")
    for (sha, run, passed, cancelled, skipped, jobs), row in zip(RUNS, runs, strict=True):
        url = f"https://github.com/hyperf/hf/actions/runs/{run}"
        check(row[0] == f"[{sha[:7]}](https://github.com/hyperf/hf/commit/{sha})" and row[1].endswith(f"]({url})")
              and row[2:] == [str(passed), str(cancelled), str(skipped)]
              and all(f"]({url}/job/{job})" in text for job in jobs), f"Actions references or totals for {sha}")
    links = ["README.md", "protocol.md", "results.md", "../api.txt", "../go.mod", "../../scripts/m48-module.py",
             f"https://github.com/hyperf/hf/blob/{BASE}/plans/api.txt", "../m43/support.md#按组件核对",
             f"https://github.com/hyperf/hyperf/tree/{M43['UPSTREAM']}", *SUMMARIES.values()]
    check(f"`{BASE}`" in text and M43["ARCHIVE"] in text and all(f"]({link})" in text for link in links),
          "baseline, module, API, PHP or summary links")
    return paths


def references(paths):
    for item in sorted(paths):
        path = ROOT / item
        check(path.is_dir() if item.endswith("/") else path.is_file(), f"missing {item}")
    for version, item in SUMMARIES.items():
        path = PLAN / item
        check(path.is_file(), f"missing {item}")
        data = json.loads(path.read_bytes())
        check(isinstance(data, dict) and data.get("go") == version and data.get("candidate") == BASE
              and data.get("mode") == "full" and data.get("protocol") == PROTOCOL, f"unexpected deployment in {item}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--scope-only", action="store_true", help="check scope before measuring")
    args = parser.parse_args()
    evidence = review()
    if not args.scope_only:
        references(evidence)
    print("M48: 108 rows, 8 load targets, 7 static P0, 93 inherited, 1392 baseline API entries + MigrationCommand,",
          "25 offline + 6 isolated cases listed,", "scope only" if args.scope_only else "evidence references checked")
