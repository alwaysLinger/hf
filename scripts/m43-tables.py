"""Rebuild the M43 comparison tables from verified per-toolchain summaries."""
import argparse
from datetime import datetime
from hashlib import sha256
import json
from pathlib import Path
import runpy

ROOT = Path(__file__).resolve().parents[1]
PLAN = ROOT / "plans/m43"
REPORT = runpy.run_path(str(ROOT / "scripts/m43-report.py"))
VERSIONS, check = REPORT["STABLE"], REPORT["check"]
GROUPS = {"outage": "停机", "control": "常在线"}


def load():
    env, last, results = None, None, {}
    for version in VERSIONS:
        folder = PLAN/"evidence"/version
        run = json.loads((folder/"run.json").read_bytes())
        data = json.loads((folder/"summary.json").read_bytes())
        check(data["go"] == version and data["mode"] == run["mode"] == "full"
              and data["protocol"] == REPORT["PROTOCOL"], "comparison source")
        check(data["sha256"] == {p: sha256((folder/p).read_bytes()).hexdigest() for p in
                                  ("run.json", "latency.csv", "bursts.csv", "old.json", "new.json")}, "source drift")
        check(last is None or last <= datetime.fromisoformat(run["started"]), "overlapping trials")
        last = datetime.fromisoformat(run["finished"])
        state = [run[k] for k in ("limits", "disk", "platform", "gomaxprocs", "mysql", "images", "clock_ticks")]
        state.extend(json.loads((folder/"new.json").read_bytes())[k] for k in ("sources", "config_sha256"))
        check(env is None or env == state, "different measurement conditions")
        env = state
        results[version] = (run, data)
    for version in VERSIONS:
        folder = PLAN/"transport"/version
        r = json.loads((folder/"run.json").read_bytes())
        data = json.loads((folder/"summary.json").read_bytes())
        check(data["go"] == version and data["mode"] == r["mode"] == "full"
              and data["protocol"] == REPORT["LOCAL_PLAN"], "transport source")
        check(last <= datetime.fromisoformat(r["started"]), "overlapping transport runs")
        last = datetime.fromisoformat(r["finished"])
        check([r[k] for k in ("limits", "disk", "platform", "gomaxprocs", "mysql", "images", "clock_ticks")] == env[:7],
              "transport environment changed")
        check(data["sha256"] == {p: sha256((folder/p).read_bytes()).hexdigest() for p in
                                  ("run.json", "latency.csv", "bursts.csv", "tcp.json", "unix.json")}, "transport drift")
        results[version][1]["transport"] = data
    return results


def render(results):
    lines = ["# M43 交错复验结果", "", "[方法和结论](README.md) · [事先判据](protocol.md) · [表格生成](../../scripts/m43-tables.py)",
             "", "时间单位为 ms，另有标注的除外。0 为默认连接池，8 为最大打开和空闲均为 8。旧、新分别为 go-redis v9.17.2、v9.17.3。"]

    def row(*cells):
        lines.append("| " + " | ".join(map(str, cells)) + " |")

    def section(title, desc, cols):
        lines.extend(["", "## "+title, "", desc, ""])
        row(*cols)
        row(*(["---"]*len(cols)))

    def triple(item):
        return " / ".join(f"{item[q]/1000:.3f}" for q in ("p50", "p95", "p99"))

    def p99(item, key):
        return f"{item[key]['p99']/(1000 if key.endswith('_us') else 1e6):.3f}"

    section("负载与核账", "只计算真实负载，起止还包含采样、撤销与恢复、核账及排空。迟到取每批计划时间到实际派发的差。每版末尾含 240 秒热点比较。",
            ["Go", "开始 UTC", "完成 UTC", "负载秒", "HTTP", "预期 503", "入账", "核账次数", "迟到 p99", "迟到 ≥500 ms 的批次"])
    for v, (r, d) in results.items():
        t, late = d["total"], d["lateness_ms"]
        row(v, r["started"][:19], r["finished"][:19], t["seconds"], t["http"], t["rejected"], t["committed"],
            len(r["ledger"]), late["p99"], late["over_slot"])

    section("主要判据", "每侧合并三轮 12 并发同档 4,860 笔。升级比较旧版末窗与新版末窗，恢复比较新版前窗与新版末窗。差为右减左。配对中位差按轮号、相对秒和线程逐笔相减。常在线组比较相同时段，只作对照。",
            ["Go", "组别", "池", "比较", "左 p99", "右 p99", "差", "配对中位差", "右侧更慢笔数", "超过界限"])
    for v, (_, d) in results.items():
        for t in d["thresholds"]:
            check(t["n"] == 4860, "wrong primary denominator")
            row(v, GROUPS[t["group"]], t["pool"], "升级" if t["kind"] == "upgrade" else "恢复",
                *(f"{t[k]/1000:.3f}" for k in ("before", "after", "delta", "median")), t["slower"],
                "是" if t["exceeded"] else "否")

    section("同秒配对", "每对分别取两批最慢任务，以右侧减左侧，再按右侧先发或后发分组。故障与常在线都比较旧版末窗 → 新版末窗，每组 405 对。热点只比较新驱动在同账户上的默认参数方式 → 插值，每组 240 对。正值表示右侧较慢。",
            ["Go", "组别", "池", "右侧更慢批次 / 全部", "中位差", "右侧先发中位差", "右侧后发中位差"])
    for v, (_, d) in results.items():
        pairs = [(GROUPS[t["group"]], t["pool"], t) for t in d["thresholds"] if t["kind"] == "upgrade"]
        for label, cap, t in pairs + [("热点", 8, d["hot"]["paired"])]:
            row(v, label, cap, f"{t['slower_bursts']} / {t['bursts']}", f"{t['median_burst']/1000:.3f}",
                *(f"{t['burst_medians'][pos]['p50']/1000:.3f}" for pos in ("0", "1")))

    section("逐轮 p99", "每格前窗 → 末窗，各 1,620 笔。星号标记新版故障组超过单轮复核线的结果。常在线组不加星号。",
            ["Go", "轮", "组别", "旧 0", "新 0", "旧 8", "新 8"])
    for v, (_, d) in results.items():
        for i, cycle in d["cycles"].items():
            values = []
            for cap in (0, 8):
                for arm in ("old", "new"):
                    t = cycle["latency"][f"{arm}/{cap}"]
                    flag = " ★" if arm == "new" and [int(i), cap] in d["alerts"] else ""
                    values.append(f"{t['before']/1000:.3f} → {t['after']/1000:.3f}"+flag)
            row(v, i, GROUPS[cycle["group"]], *values)

    section("分段与先后顺序", "只列故障组，4 并发每档 360 笔，12 并发每档 4,860 笔。任务列依次为 p50 / p95 / p99，其他为各段单独的 p99。进入 Begin 前包含收件编码、取连接和可能的建连。事务体从驱动 Begin 返回计至调用 Commit。先发和后发只比较末窗，按同秒两批的实际先后分组。",
            ["Go", "驱动", "池", "窗", "任务", "分区等待", "进入 Begin 前", "Begin", "事务体", "Commit", "ACK", "独立查询", "先发 / 后发"])
    for v, (_, d) in results.items():
        for arm in ("old", "new"):
            for cap in (0, 8):
                for phase in ("pre12", "post4", "post12"):
                    s = d["combined"][f"outage/{phase}/{arm}/{cap}"]
                    order = " / ".join(f"{s['order'][k]['p99']/1000:.3f}" for k in ("0", "1")) if phase == "post12" else "—"
                    row(v, "旧" if arm == "old" else "新", cap, phase, triple(s["job_us"]),
                        *(p99(s, k) for k in ("wait_ns", "until_begin_ns", "begin_ns", "body_ns", "commit_ns", "ack_ns", "db_us")), order)

    section("同批观测", "取每组默认池或 8 连接池 12 并发窗中最慢的 ⌈n×1%⌉ 笔任务，合并样本取 49 笔，单轮取 17 笔。慢批为包含这些请求的批次，每批只计一次。其他批包含同组其余批次。每格为慢批 / 其他批。binlog 和 redo 列为批内最长 sync 的中位数，块设备写入与取连接累计等待是每批中位数。GC、调度和限流分别列出发生过 GC、存在长调度样本、发生过限流的批次占比。设备、数据库与 cgroup 计数包含其他活动，不能按笔分摊。",
            ["Go", "组", "池", "批次", "binlog", "redo", "设备写入 ms", "取连接累计 ms", "GC %", "长调度 %", "限流 %"])
    for v, (_, d) in results.items():
        def show(name, cap, detail):
            a, b = detail["tail"], detail["other"]
            def cell(fn):
                return " / ".join(fn(g) for g in (a, b))
            def median(k, scale):
                return cell(lambda g: f"{g[k]['p50']/scale:.3f}")
            def share(k):
                return cell(lambda g: f"{100*g[k]['positive']/g['n']:.1f}")
            row(v, name, cap, cell(lambda g: str(g["n"])), median("bin_max_ps", 1e9), median("redo_max_ps", 1e9),
                median("write_ms", 1), median("pool_ns", 1e6), share("gc"), share("slow"), share("throttles"))
        for cap in (0, 8):
            for arm, label in (("old", "旧"), ("new", "新")):
                show(label+"故障末窗", cap, d["combined"][f"outage/post12/{arm}/{cap}"]["worst"])
        for i, cap in d["alerts"]:
            change = d["cycles"][str(i)]["latency"]["new/"+str(cap)]
            show(f"新 c{i} 前窗", cap, change["before_detail"])
            show(f"新 c{i} 末窗", cap, change["after_detail"])

    section("资源与回收", "峰值仅指采样中的最大值。三次堆对象增量分别比较每个故障轮的前、末窗终点，净增从第一个前窗终点算到最后一个末窗终点。所有端点均主动 GC。每个进程单独统计。",
            ["Go", "驱动", "采样数", "RSS KiB", "堆字节", "协程", "FD", "三次增量", "净增", "退出在途"])
    for v, (r, d) in results.items():
        for arm, item in d["resources"].items():
            row(v, "旧" if arm == "old" else "新", item["n"],
                *(item["peak"][k] for k in ("rss_kib", "heap_bytes", "goroutines", "fds")),
                " / ".join(map(str, item["gc_growth"])), item["net"], r["drains"][arm]["active"])

    section("同账户热点", "每行同账户 2,160 笔，另有 720 笔使用分散键。仅新版。预处理列只数同账户 Inbox 的 PrepareContext 调用。两种模式都保留消息确认和消费者清理。",
            ["Go", "参数", "同账户 p50 / p95 / p99", "等待 p99", "事务体 p99", "提交 p99", "预处理次数", "全批任务 p99"])
    for v, (_, d) in results.items():
        for cap, label in (("8", "默认"), ("9", "插值")):
            s = d["hot"][cap]["hot"]
            check(s["n"] == 2160 and d["hot"][cap]["all"]["n"] == 2880, "hot sample count")
            row(v, label, triple(s["job_us"]), p99(s, "wait_ns"), p99(s, "body_ns"), p99(s, "commit_ns"),
                s["prepares_total"], p99(d["hot"][cap]["all"], "job_us"))
    section("同机 Redis 补充试验", "单独比较同一份二进制、同机 Docker 回环映射与 Unix 套接字。连接池均为 8/8，默认 SQL 参数处理。同账户每侧 2,160 笔。最后三列按各批最慢的同账户任务配对，差为 Unix 减 TCP。",
            ["Go", "路径", "任务 p50 / p95 / p99", "等待 p99", "ACK p99", "提交 p99", "胜出对数", "Unix 先发中位差", "Unix 后发中位差"])
    for v, (_, d) in results.items():
        t = d["transport"]
        paired = t["paired"]
        check(paired["bursts"] == 240 and paired["faster"]+paired["slower_bursts"] <= 240, "batch denominator")
        for arm in ("tcp", "unix"):
            hot = t[arm]["hot"]
            check(hot["n"] == 2160 and t[arm]["all"]["n"] == 2880, "transport denominator")
            row(v, arm, triple(hot["job_us"]), p99(hot, "wait_ns"), p99(hot, "ack_ns"), p99(hot, "commit_ns"),
                paired["faster" if arm == "unix" else "slower_bursts"],
                *(f"{paired['burst_medians'][pos]['p50']/1000:.3f}" if arm == "unix" else "—" for pos in ("0", "1")))
    return "\n".join(lines)+"\n"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true")
    args = parser.parse_args()
    text = render(load())
    target = PLAN/"results.md"
    if args.write:
        target.write_text(text)
    check(target.read_text() == text, "comparison tables out of date")
    print("M43: two serial crossover measurements and tables verified")
