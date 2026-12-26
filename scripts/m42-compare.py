"""Compare both M42 full runs to the original measurements, without rerunning the load."""
import argparse
from datetime import datetime, timezone
from hashlib import sha256
import json
from pathlib import Path

PLAN = Path(__file__).resolve().parents[1] / "plans/m42"
# Pin the pre-upgrade run.json files, including the schedule and all ledger checkpoints.
BASELINE = {
    "go1.26.12": "503f51f972123c2499ed5e9e7a0a2a0e07b2745931ff43f3f75fa76385a3a7e0",
    "go1.27.0": "806320b818772e7b817085881ca776123f0857dac69d0002040c97ab77f02934",
}
STAGES = {"baseline": "基线", "evidence": "复测"}
POOLS = ("0", "4", "8", "12")
TOTAL = dict(http=190464, rejected=576, committed=47328, seconds=4448)


def check(condition, detail):
    if not condition:
        raise ValueError(f"M42 comparison: {detail}")


def load(stage, version):
    path = PLAN / stage / version
    build = json.loads((path / "build.json").read_bytes())
    run = json.loads((path / "run.json").read_bytes())
    summary = json.loads((path / "summary.json").read_bytes())
    hashes = {name: sha256((path / name).read_bytes()).hexdigest()
              for name in ("run.json", "build.json", "latency.csv")}
    check(hashes == summary["sha256"] and summary["go"] == build["go"] == version and
          summary["mode"] == run["mode"] == "full" and summary["total"] == TOTAL,
          f"{path} is not a complete, matching run")
    if stage == "baseline":
        check(hashes["run.json"] == BASELINE[version], f"{version} baseline changed")
    else:
        check(build["redis"] == "v9.17.3", f"{version} unexpected go-redis version")
    return build, run, summary


def environment(build, run):
    return ([build[k] for k in ("module", "sources", "config_sha256")],
            [run[k] for k in ("limits", "platform", "gomaxprocs", "clock_ticks", "images", "mysql")])


def verify(data):
    common = environment(*data["baseline", "go1.26.12"][:2])
    intervals = []
    for (stage, version), (build, run, summary) in data.items():
        label = f"{stage}/{version}"
        _, original, _ = data["baseline", version]
        check(environment(build, run) == common, f"{label} deployment or host limits changed")
        start, end = [datetime.fromisoformat(run[k]) for k in ("started", "finished")]
        check(start.tzinfo and end.tzinfo and (end-start).total_seconds() >= TOTAL["seconds"],
              f"{label} invalid timestamps")
        intervals.append((start, end, label))
        check(run["ledger"] == original["ledger"] and run["drain"] == original["drain"],
              f"{label} different IDs, ledger or shutdown")
        check(len(run["windows"]) == len(summary["windows"]) == len(original["windows"]),
              f"{label} incomplete schedule")
        for ref, w, stats in zip(original["windows"], run["windows"], summary["windows"]):
            check(all(w[k] == ref[k] for k in ("cycle", "window", "workers", "seconds")) and
                  (stats["cycle"], stats["phase"]) == (w["cycle"], w["window"]),
                  f"{label} different load schedule")
            for side in ("before", "after"):
                a, b = ref[side], w[side]
                check((a is b is None) or (a and b and all(a[k] == b[k] for k in
                      ("redis_version", "appendonly", "appendfsync", "auto-aof-rewrite-percentage",
                       "latency-monitor-threshold"))), f"{label} different Redis settings")
            check([s["tick"] for s in w["samples"]] == [s["tick"] for s in ref["samples"]],
                  f"{label} different sample schedule")
            for i in (0, -1):
                s = w["samples"][i]
                check(s["jobs"] == s["writes"] == s["receipts"] == ref["samples"][i]["jobs"] and
                      all(p["OpenConnections"] == p["Idle"] and p["InUse"] == 0 for p in s["pools"].values()),
                      f"{label} unexpected ledger or active pool connection")
    intervals.sort()
    check(all(a[1] <= b[0] for a, b in zip(intervals, intervals[1:])), "overlapping runs")
    check(all(label.startswith("baseline/") for _, _, label in intervals[:2]), "retest predates baseline")
    return intervals


def change(windows, cycle, middle, metric):
    if cycle == 4:
        samples = windows[-1]["samples"]
        start, end = samples[0], samples[-1]
    else:
        pre, short, _, post = windows[cycle*4:cycle*4+4]
        if middle:
            start, end = short["samples"][0], short["samples"][-1]
        else:
            start, end = pre["samples"][-1], post["samples"][-1]
    a, b = start[metric], end[metric]
    return f"{a} → {b}（{b-a:+d}）"


def render(data):
    intervals = verify(data)
    lines = ["# M42 · go-redis 升级前后的资源与任务延迟", "",
             "基线使用 v9.17.2，复测使用 v9.17.3。四次运行依次完成，应用夹具、配置、容器镜像、"
             "数据库持久化设置、CPU 和内存限额相同。同一 Go 版本使用相同的故障顺序和业务键。"
             "主机调度与存储负载可能随时间变化。"]

    def table(title, note, columns):
        lines.extend(["", "## " + title, "", note, "", "| " + " | ".join(columns) + " |",
                      "| " + " | ".join("---" for _ in columns) + " |"])

    def row(*cells):
        lines.append("| " + " | ".join(map(str, cells)) + " |")

    table("运行与账目", "每次 4,448 秒负载，共 190,464 次 HTTP，含 576 次预期的 503。"
          "同一 Go 版本的两次运行中，14 次核账的业务键摘要、写入数、回执数和队列状态逐一对应。退出前累计 47,328 笔，"
          "退出后再次核对，作用域全部关闭。各次运行分别计数。",
          ["原始记录", "开始 UTC", "结束 UTC"])
    for start, end, label in intervals:
        stage, version = label.split("/")
        row(f"[{version} {STAGES[stage]}]({label}/run.json)",
            *(d.astimezone(timezone.utc).strftime("%Y-%m-%d %H:%M:%S") for d in (start, end)))

    for middle in (True, False):
        if middle:
            title = "12 秒中窗"
            note = "离线组在 Redis 停止后、发出首批请求前取起点，在重启前取终点。常在线组取等长窗口。"
        else:
            title = "12 并发前后窗与最终采样"
            note = ("每轮比较 pre12 结束和 post12 结束时的采样。中窗结束后依次运行 180 秒的 4 并发和 "
                    "360 秒的 12 并发负载。grid 取 800 秒分区扫描的起点和终点。")
        table(title, note + "两端均主动执行 GC。各格为起点 → 终点（增量），分别列出 HeapObjects 和 HeapAlloc。",
              ["Go", "轮次", "基线对象数", "复测对象数", "基线字节", "复测字节"])
        for version in BASELINE:
            runs = [data[stage, version][1]["windows"] for stage in STAGES]
            for cycle in range(4 if middle else 5):
                if cycle == 4:
                    name = "grid"
                else:
                    offline = runs[0][cycle*4+1]["window"] == "offline"
                    name = f"{cycle} " + ("离线" if offline else "常在线")
                row(version, name, *(change(w, cycle, middle, k) for k in ("heap_objects", "heap_bytes") for w in runs))

    lines.extend(["", "全进程堆包含 HTTP 缓冲区、对象池和运行时分配。仅凭两次 GC 后的计数无法识别对象来源，"
                  "也无法证明长期没有泄漏。拨号对象归属见[独立回归测试](../../src/cache/dial_retention_test.go)。"])
    table("每轮末窗与扫描结束", "下表箭头表示基线 → 复测。采样发生在应用退出前。四池按默认、4、8、12 排列，"
          "列出打开连接数，采样时均为空闲。账目列为两次相同的累计值。任务 p99 取该轮 post12 默认池的 "
          "1,080 笔请求，单位 ms。grid 未测默认池。",
          ["Go", "终点", "协程", "FD", "四池打开数", "累计入账", "默认池任务 p99"])
    for version in BASELINE:
        for i in (3, 7, 11, 15, 16):
            samples = [data[stage, version][1]["windows"][i]["samples"][-1] for stage in STAGES]
            pools = [" / ".join(str(s["pools"][p]["OpenConnections"]) for p in POOLS) for s in samples]
            latencies = []
            if i != 16:
                for stage in STAGES:
                    arm = data[stage, version][2]["windows"][i]["arms"]["0"]
                    check(arm["n"] == 1080, "unexpected default pool sample size")
                    latencies.append(f"{arm['job_us']['p99']/1000:.3f}")
            row(version, "grid" if i == 16 else f"{i//4} post12",
                *(" → ".join(str(s[k]) for s in samples) for k in ("goroutines", "fds")),
                " → ".join(pools), samples[0]["jobs"], " → ".join(latencies) or "—")
    lines.extend(["", "仓库根目录运行 `python3 scripts/m42-compare.py` 离线核对本表。"
                  "用 `--write` 重新生成。逐笔时序、状态码、账目和延迟分位数由"
                  "[原始记录复核脚本](../../scripts/m42-report.py)独立校验。"])
    return ("\n".join(lines) + "\n").encode("utf-8")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true", help="regenerate comparison.md")
    args = parser.parse_args()
    expected = render({(s, v): load(s, v) for s in STAGES for v in BASELINE})
    target = PLAN / "comparison.md"
    if args.write:
        target.write_bytes(expected)
    check(target.read_bytes() == expected, "comparison.md differs from computed results")
    print("M42: matched four full measurements, schedules, environments and ledger checkpoints")
