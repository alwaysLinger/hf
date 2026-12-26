"""Check M42 scope and evidence references offline. Never count a named test as a pass."""
import argparse
from collections import Counter
import csv
from datetime import datetime
from hashlib import sha256
import json
from pathlib import Path
import re

ROOT = Path(__file__).resolve().parents[1]
PLAN = ROOT / "plans/m42"
BASELINE = "9408c9c7b08280c264d7ae1868792359a32c4dd1"
CANDIDATE = "df357ce818b7b8d5dd9e5b176302b0c1b2c936b8"
VERSIONS = ("go1.26.12", "go1.27.0")
TARGETS = {
    "context": "entry.go.tmpl run.json",
    "di": "entry.go.tmpl run.json",
    "http-server": "m42-run.py latency.csv",
    "framework": "build.json run.json m42-package.py package/",
    "database": "measure.go.tmpl run.json latency.csv",
    "cache": "m42-run.py latency.csv dial_retention_test.go dials/",
    "redis": "measure.go.tmpl run.json latency.csv m42-dials.sh dials/",
    "async-queue": "entry.go.tmpl m42-report.py summary.json history/results.json",
}
LIVE = {
    "validation:TestM19HyperfValidation", "database:TestLiveReplica", "orm:TestM22SaveMySQL",
    "cache:TestLiveCacheLeaseAndFill", "queue/redisstream:TestLiveExclusiveAck", "queue/reliable:TestLiveJobCrash",
}
EXTRA = {
    "web:TestCancellationAtEntryAndAfterReceived", "web:TestBindAuthorizationAndCancellation",
    "di:TestM15ScopeCancellation", "kernel:TestM15ScopeHTTP", "queue/redisstream:TestM41LostXACK",
}


def check(ok, message):
    if not ok:
        raise SystemExit("M42: " + message)


def matrix(n):
    path = ROOT / f"plans/m{n}/Hyperf_Go_M{n}_108组件迁移进度.csv"
    with path.open(encoding="utf-8-sig", newline="") as f:
        return list(csv.reader(f, strict=True))


def review():
    old, new = matrix(41), matrix(42)
    fields = ["M42 判定", "M42 复核范围", "M42 直接证据", "M42 后续动作"]
    check(len(old) == len(new) == 109 and old[0] + fields == new[0], "matrix shape")
    check(Counter(r[-4] for r in new[1:]) == {"部分迁移": 94, "Go 原生替代": 10, "无需迁移": 2, "尚未实现": 2},
          "classification totals changed")
    p0 = {}
    witness = old[0].index("M36 直接证据")
    for prior, row in zip(old[1:], new[1:]):
        name = prior[0].removeprefix("hyperf/")
        check(row[:-4] == prior and row[-4] == prior[-4] and all(s.strip() for s in row[-3:]),
              f"history, order or classification drift for {name}")
        if prior[4] == "P0":
            p0[name] = prior[witness].split()
        if name in TARGETS:
            check(row[-2] == TARGETS[name] and prior[-2] != "沿用 M40", f"wrong evidence for {name}")
        else:
            scope = "支持范围静态核对" if name in p0 else "未作专项复核"
            check(row[-3:] == [scope, "沿用 M41", "沿用原剩余边界"], f"unexpected scope for {name}")
    check(len(p0) == 15 and TARGETS.keys() <= p0.keys(), "P0 selection")
    return p0


def table(text, pattern, width):
    rows = [[v.strip() for v in line.strip("|").split("|")] for line in text.splitlines() if re.match(pattern, line)]
    check(all(len(r) == width and all(r) for r in rows), "incomplete support table")
    return rows


def support(p0):
    text = (PLAN / "support.md").read_text()
    manual = table((ROOT / "docs/core/support.md").read_text(), r"\| `", 4)
    reviews = table(text, r"\| `", 6)
    expected = [f"`{name}`" for name in p0]
    check([r[0] for r in manual] == [r[0] for r in reviews] == expected, "P0 support order")
    cases = set()
    for name, row in zip(p0, reviews):
        check(row[1] == ("长测" if name in TARGETS else "静态"), f"scope mismatch for {name}")
        check(row[-1] == " ".join(f"`{test}`" for test in p0[name]), f"M36 case mismatch for {name}")
        cases.update(p0[name])
    check(LIVE <= cases and len(cases - LIVE) == 25, "expected 25 offline and 6 isolated cases")
    named = set(re.findall(r"`([a-z/]+:Test\w+)`", text))
    check(named == cases | EXTRA, "missing or unexpected cancellation, cleanup or XACK cases")
    definitions = {f"{package}:{test}" for package in {item.split(":")[0] for item in named}
                   for p in (ROOT / "src" / package).glob("*_test.go")
                   for test in re.findall(r"^func (Test\w+)\(", p.read_text(), re.M)}
    check(named <= definitions, f"missing test definitions: {sorted(named - definitions)}")
    differences = table(text, r"\| \d+ \|", 5)
    check([(r[0], r[2], r[3]) for r in differences] ==
          [(str(n), "接受", "拒绝") if n == 40 else (str(n), "拒绝", "接受") for n in range(38, 43)],
          "PHP validation differences")
    api = ROOT / "plans/m41/api.txt"
    check(sha256(api.read_bytes()).hexdigest() == "7c71db7cd653e57554bc5bcbeb3815b3a2d4819bb6263b2044304467214c16e1"
          and "../m41/api.txt" in text and f"/commit/{BASELINE}" in text and f"/commit/{CANDIDATE}" in text and "/actions/runs/51902359548" in text,
          "M41 baseline or API snapshot drift")


def dials(version):
    lines = (PLAN / "dials" / (version + ".txt")).read_text().splitlines()
    check(len(lines) == 8 and lines[0] == f"go version {version} linux/amd64" and
          lines[-1] == "M42: retained dial queue reproduced on v9.17.2 and bounded on v9.17.3",
          "incomplete dial refusal comparison")
    for start, identity in ((1, BASELINE + " v9.17.2"), (4, CANDIDATE + " v9.17.3")):
        check(lines[start] == identity, "dial comparison source mismatch")
        for index, count in enumerate((512, 1024), start+1):
            match = re.fullmatch(rf"misses={count} allocated=(\d+) live=(\d+) bytes=(\d+)", lines[index])
            check(match, "invalid dial sample")
            allocated, live, size = map(int, match.groups())
            check(allocated >= max(count, live) and size >= live and (live > 64) == (start == 1),
                  "refusal regression or invalid sample")


def references():
    # Detailed replay belongs to the package, history and load verifiers.
    runs, builds = [], []
    for version in VERSIONS:
        dials(version)
        folder = PLAN / "evidence" / version
        for name in ("build.json", "run.json", "latency.csv", "summary.json"):
            path = folder / name
            check(path.is_file() and path.stat().st_size, f"missing {version}/{name}")
        build = json.loads((folder / "build.json").read_text())
        check(build["go"] == version and build["candidate"] == CANDIDATE, f"unexpected deployment for {version}")
        runs.append(json.loads((folder / "run.json").read_text()))
        builds.append(build)
        package = json.loads((PLAN / "package" / f"{version}.json").read_text())
        check(package["toolchain"] == version and package["stages"]["upgrade"]["commit"] == CANDIDATE,
              f"package source mismatch for {version}")
    early, late = runs
    check(datetime.fromisoformat(early["finished"]) <= datetime.fromisoformat(late["started"]),
          "overlapping toolchain runs")
    check(all(early[key] == late[key] for key in ("limits", "images", "clock_ticks", "mysql", "platform"))
          and early["limits"]["cpu.max"] == "400000 100000" and early["limits"]["memory.max"] == "34359738368"
          and builds[0]["sources"] == builds[1]["sources"], "different measurement conditions")
    history = json.loads((PLAN / "history/results.json").read_text())
    check(set(history) == set(VERSIONS) and all(set(trials) == {"outage", "control"} for trials in history.values()),
          "historical analysis requires both trials and both toolchains")
    for path in ("src/fixtures/m42/entry.go.tmpl", "src/fixtures/m41/measure.go.tmpl", "scripts/m42-history.py",
                 "scripts/m42-run.py", "scripts/m42-report.py", "scripts/m42-package.py",
                 "scripts/m42-dials.sh", "src/cache/dial_retention_test.go"):
        check((ROOT / path).is_file(), f"missing {path}")


def tables(write):
    """Keep the published tables tied to the individual, recomputed summaries."""
    lines = ["# M42 实测表", "", "[方法、结论和复测步骤](README.md) · [生成与校验](../../scripts/m42-records.py)",
             "", "时间单位为 ms。池为 0 时沿用 database/sql 默认值，其他数值同时限制最大打开与空闲连接数。"
             "区分单次循环与合并样本，合并时对原始请求排序。每版的四轮顺序见下表。"]

    def start(title, note, columns):
        lines.extend(["", "## " + title, "", note, "", "| " + " | ".join(columns) + " |",
                      "| " + " | ".join("---" for _ in columns) + " |"])

    def row(*values):
        lines.append("| " + " | ".join(map(str, values)) + " |")

    def ms(data, name="job_us", percentile="p99"):
        return f"{data[name][percentile]/(1000 if name.endswith('_us') else 1000000):.3f}"

    summaries = {v: json.loads((PLAN/"evidence"/v/"summary.json").read_text()) for v in VERSIONS}
    conditions = {"outage": "故障", "control": "常在线"}
    pools = ("0", "4", "8", "12")
    start("各轮前后任务 p99", "固定 16 分区。每格为 12 并发前窗 → 末窗，每窗每档 1,080 笔。",
          ["Go", "轮号", "组别", *pools])
    for v, summary in summaries.items():
        for i in range(4):
            pre, _, _, post = summary["windows"][i*4:i*4+4]
            row(v, i, conditions[pre["condition"]],
                *(ms(pre["arms"][p])+" → "+ms(post["arms"][p]) for p in pools))

    start("按组别合并", "每行来自两轮。4 并发窗每档 360 笔，12 并发窗每档 2,160 笔。除单列 p95 外均为 p99。"
          "等待只计分区准入，Inbox 包含 Commit。DB 为独立查询路径。末列统计末窗同路由的 180 组中，"
          "该池一轮最慢任务比默认池更快的组数，平局不计。",
          ["Go", "组别", "池", "前 12", "后 4", "末 12", "末 p95", "末等待", "末 Inbox", "末 Commit", "末 ACK",
           "末 DB", "更快组数"])
    for v, summary in summaries.items():
        for condition, label in conditions.items():
            pre, low, post = (summary["combined"][condition+"/"+phase] for phase in ("pre12", "post4", "post12"))
            windows = [w["resources"] for w in summary["windows"]
                       if w["condition"] == condition and w["phase"] == "post12"]
            for p in pools:
                wins = sum(w["burst_maxima"]["lower_than_default"][p] for w in windows) if p != "0" else "—"
                a = post[p]
                row(v, label, p, ms(pre[p]), ms(low[p]), ms(a), ms(a, "job_us", "p95"),
                    *(ms(a, k) for k in ("wait_ns", "inbox_ns", "commit_ns", "ack_ns", "db_us")), wins)

    start("分区和热点", "每格 480 笔。每轮 12 个业务 ID 各不相同，热点组 9 个请求共享一个路由键。"
          "本组只比较 4 和 8 两档。分区等待与任务全程分别取分位数。",
          ["Go", "分区", "池", "分散 p95", "分散 p99", "分散等待 p99", "热点 p95", "热点 p99", "热点等待 p99"])
    for v, summary in summaries.items():
        grid = summary["combined"]["grid/grid"]
        for n in (1, 4, 8, 16, 32):
            for p in (4, 8):
                cells = []
                for kind in ("spread", "hot"):
                    a = grid[f"{n}/{p}/{kind}"]
                    cells.extend([ms(a, "job_us", "p95"), ms(a), ms(a, "wait_ns")])
                row(v, n, p, *cells)

    start("连接池计数", "按四轮主负载的全部 12 个长窗合计，剔除中间 12 秒和分区扫描，四池工作量相同。"
          "等待时长是 database/sql 汇总值，包含并发请求，不能当作墙钟时间。采样查询也使用默认池。",
          ["Go", "池", "超出空闲上限关闭数", "等待次数", "累计等待 ms"])
    for v, summary in summaries.items():
        windows = [w["resources"] for w in summary["windows"] if w["phase"] in ("pre12", "post4", "post12")]
        for p in pools:
            closed, waits, ns = [sum(w["pools"][p][k] for w in windows)
                                 for k in ("MaxIdleClosed", "WaitCount", "WaitDuration")]
            row(v, p, closed, waits, f"{ns/1e6:.3f}")
    output = PLAN/"results.md"
    expected = "\n".join(lines)+"\n"
    if write:
        output.write_text(expected)
    check(output.read_text() == expected, "measurement tables drift")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--write-tables", action="store_true", help="regenerate results.md from verified summaries")
    mode.add_argument("--scope-only", action="store_true", help="check the review before measurement files are archived")
    args = parser.parse_args()
    support(review())
    if not args.scope_only:
        references()
        tables(args.write_tables)
    mode = "scope only" if args.scope_only else "evidence references checked"
    print(f"M42: 108 rows, 8 load targets, 7 other P0, 93 inherited, 25 offline + 6 isolated cases listed, {mode}")
