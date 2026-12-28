"""Check M47 coverage and evidence identity offline. Replay timings with m47-report.py."""
import argparse
from collections import Counter
from hashlib import sha256
import json
from pathlib import Path
import re
import runpy

ROOT = Path(__file__).resolve().parents[1]
PLAN = ROOT / "plans/m47"
M46 = runpy.run_path(str(ROOT / "scripts/m46-records.py"))
M42, M43, M44, M45 = (M46[key] for key in ("M42", "M43", "M44", "M45"))
BASE = "4e35ff074d1929ea9fba39fc8b03687b619650a2"
PROTOCOL = "5c44f65cd1eb7a5a0b658066503e20d7a47fae06e46e1219dae1ceb04f3004a8"
RUNS = {
    M44["BASE"]: ("51973000140/attempts/4", 25, 19),
    M45["BASE"]: ("52045817591/attempts/2", 19, 22),
    M46["BASE"]: ("52090761946/attempts/2", 22, 22),
    "75702d19e6702297c1639ebc668c7d43e2d29cd5": ("52217067931/attempts/2", 25, 22),
    BASE: ("52220699540/attempts/1", 11, 28),
}
TARGETS = dict(M46["TARGETS"])
TARGETS["framework"] += " scripts/m42-build.sh scripts/m44-build.sh"
TARGETS["database"] += " src/fixtures/m47/profile.patch"
TARGETS["redis"] += " src/fixtures/m47/socket.go.tmpl src/fixtures/m47/socket.patch"
LOAD = "scripts/m47-run.py scripts/m47-report.py plans/m47/evidence/"
STATIC = "docs/core/support.md plans/m47/support.md"
SUMMARIES = {v: f"evidence/{v}/summary.json" for v in M42["VERSIONS"]}


def check(ok, message):
    if not ok:
        raise SystemExit("M47: " + message)


def api():
    # Reconstruct the baseline without pinning future additions to the rolling snapshot.
    old = (ROOT / "plans/m41/api.txt").read_text().splitlines()
    additions = ["type DropStats struct", "func (*Client).DropStats() DropStats",
                 "func (*Client).SetSendConcurrency(n int) error"]
    additions += [f"field DropStats.{field} uint64" for field in
                  ("Canceled", "Closed", "Encoding", "Invalid", "QueueFull", "RateLimited", "Rejected", "Transport")]
    pinned = sorted(old + ["src/sentry\t" + item for item in additions])
    digest = sha256(("\n".join(pinned) + "\n").encode()).hexdigest()
    check(len(pinned) == 1392 and digest == "f6098e90a90b7128a0b97bd2151e15335461b1f3a2a16f977e8568aa7db416ba",
          "M41 API or Sentry additions changed")
    # Only the module path in the exported Framework constant changes.
    pinned[0] = 'src\tconst Framework untyped string = "github.com/hyperf/hf"'
    current = (ROOT / "plans/api.txt").read_text().splitlines()
    check(Counter(pinned) <= Counter(current), "M47 API missing from current snapshot")


def review():
    previous = ROOT / "plans/m46/Hyperf_Go_M46_108组件迁移进度.csv"
    check(sha256(previous.read_bytes()).hexdigest() ==
          "f5bcb682f0a90dfa9b592023439eadcd2b62de74867c5695acde09dc9b7249b2", "M46 matrix changed")
    # Also check inherited test definitions, support order, PHP differences and M41 API.
    M46["review"]()
    api()
    check(sha256((PLAN / "protocol.md").read_bytes()).hexdigest() == PROTOCOL, "protocol changed")
    old, new = (M42["matrix"](n) for n in (46, 47))
    fields = ["M47 判定", "M47 复核范围", "M47 直接证据", "M47 后续动作"]
    check(len(old) == len(new) == 109 and new[0] == old[0] + fields, "matrix shape")
    check(TARGETS.keys() == M46["TARGETS"].keys() and len(TARGETS) == 8, "load targets")
    rows, paths = [], set()
    for previous, current in zip(old[1:], new[1:], strict=True):
        name = previous[0].removeprefix("hyperf/")
        check(current[:-4] == previous and current[-4] == previous[-4], f"history or classification for {name}")
        if previous[4] != "P0":
            check(current[-3:] == ["未作专项复核", "沿用 M46", "沿用原剩余边界"], f"unexpected review of {name}")
            continue
        scope, evidence, action = current[-3:]
        load = name in TARGETS
        check(evidence == (f"{TARGETS[name]} {LOAD}" if load else STATIC), f"incorrect evidence for {name}")
        rows.append([f"`{name}`", "负载" if load else "静态", scope, action])
        paths.update(evidence.split())
    text = (PLAN / "support.md").read_text()
    check(len(rows) == 15 and M42["table"](text, r"\| `", 4) == rows, "P0 support table")
    cases = re.findall(r"`([a-z/]+:Test\w+)`", text)
    check(len(cases) == 6 and set(cases) == M42["LIVE"], "isolated test list")
    runs = M42["table"](text, r"\| \[", 4)
    check(len(runs) == len(RUNS), "historical Actions runs")
    for (sha, (attempt, passed, skipped)), row in zip(RUNS.items(), runs, strict=True):
        check("/commit/" + sha in row[0] and "/actions/runs/" + attempt in row[1] and
              row[2:] == [str(passed), str(skipped)], f"wrong Actions reference or totals for {sha}")
    markers = ["protocol.md", "../m41/api.txt", "../api.txt", "../m43/support.md#按组件核对", "../m46/support.md#隔离回归",
               "/tree/" + M43["UPSTREAM"], M43["ARCHIVE"], *SUMMARIES.values()]
    check(all(marker in text for marker in markers), "PHP, API or historical test links")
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
              data.get("mode") == "full" and data.get("protocol") == PROTOCOL, f"unexpected deployment in {item}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--scope-only", action="store_true", help="check scope before measuring")
    args = parser.parse_args()
    paths = review()
    if not args.scope_only:
        references(paths)
    print("M47: 108 rows, 8 load targets, 7 static P0, 93 inherited, 1392 API entries,",
          "25 offline + 6 isolated cases listed,", "scope only" if args.scope_only else "evidence references checked")
