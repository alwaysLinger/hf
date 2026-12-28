"""Render the protocol decisions and per-call evidence from both replayed summaries."""
import argparse
from collections import Counter
from datetime import datetime
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]/"plans/m47"
VERSIONS = ("go1.26.12", "go1.27.0")
ARMS = ("detail", "stock")
GROUPS = {"control": "在线", "outage": "停机"}
PHASES = {"pre12": "前", "online": "中", "post4": "低", "post12": "末"}
SIDES = {"before": "执行前", "server": "执行", "after": "执行后", "unknown": "未定"}


def row(*values):
    return "| " + " | ".join(map(str, values)) + " |"


def header(columns):
    fields = columns.split()
    return ["", row(*fields), row(*(["---"]*len(fields)))]


def ms(n):
    return "—" if n is None else f"{n/1_000_000:.3f}"


def score(q, scale=1000):
    return " / ".join(f"{q[k]/scale:.3f}" for k in ("p50", "p95", "p99"))


def delta(c):
    return f"{c['delta']/1000:+.3f} ({c['delta']*100/c['before']:+.2f}%)"


def calibration(data):
    lines = ["### 连接采样开销", "",
             "仅用四轮常在线短测。每格为同一配置，按关、开、开、关顺序。每轮每进程 416 笔，合并 832 笔。"
             "CPU 取各窗首尾覆盖的服务进程用户和系统时钟滴答增量，除以时钟频率及任务数，包含同一进程的其他三条 HTTP 路径。"]
    lines += header("配置 轮次 采样 任务p50/95/99 完成p50/95/99 CPU毫秒/笔 最慢五笔所在窗/秒及笔数")
    for arm in ARMS:
        for t in data["calibrations"]:
            c = t["costs"][arm]
            bursts = "、".join(f"{k} × {v}" for k, v in c["tail"]["batches"].items())
            lines.append(row(arm, t["name"], "开" if t["enabled"] else "关", score(c["job_us"]),
                             score(c["finish_ns"], 10**6), ms(c["cpu_ns"]), bursts))
        for state, name in (("off", "关"), ("on", "开")):
            c = data["calibration"][arm][state]
            lines.append(row(arm, "合并", name, score(c["job_us"]), score(c["finish_ns"], 10**6), ms(c["cpu_ns"]), "—"))
    lines += header("配置 合并任务p99开减关 k1减k0 k2减k3 合并完成p99开减关 CPU毫秒/笔增量 干扰线")
    for arm in ARMS:
        c = data["calibration"][arm]
        lines.append(row(arm, delta(c["contrast"]), *(ms(s["job_p99_us"]*1000) for s in c["directions"]),
                         ms(c["on"]["finish_ns"]["p99"]-c["off"]["finish_ns"]["p99"]),
                         ms(c["on"]["cpu_ns"]-c["off"]["cpu_ns"]),
                         "越线" if c["contrast"]["exceeded"] else "未越线"))
    return lines


def comparisons(data):
    lines = ["### 同配置恢复比较", "",
             "前、末各 9,720 笔，比较停机与常在线组。三轮合并同时增加超过 10% 和 10 ms 才越线。"
             "单轮同时超过 20% 和 20 ms 单列，两轮及以上才记为重复。"]
    lines += header("组 配置 前p50/95/99 末p50/95/99 p99变化 合并越线 越线轮次 重复")
    for c in data["combined"]:
        lines.append(row(GROUPS[c["group"]], c["arm"], score(c["pre"]["job_us"]), score(c["post"]["job_us"]),
                         delta(c), "是" if c["exceeded"] else "否", "、".join(map(str, c["alerts"])) or "—",
                         "是" if c["repeated"] else "否"))
    lines += ["", "同窗同秒比较 stock 减 detail。两者的默认池设置一致。逐笔中位差与两组各自 p99 的差分开计算。"]
    lines += header("组 窗 detail-p99 stock-p99 p99变化 逐笔中位差 stock较慢笔数 stock先发较慢批数 stock后发较慢批数")
    for c in data["profiles"]:
        lines.append(row(GROUPS[c["group"]], PHASES[c["phase"]], f"{c['before']/1000:.3f}", f"{c['after']/1000:.3f}",
                         delta(c), ms(c["median"]*1000), f"{c['slower']}/{c['n']}",
                         *(f"{s['slower']}/{s['n']}" for s in c["burst_medians"].values())))
    lines += ["", "逐轮前窗、低并发和末窗。每轮前、末各 3,240 笔。堆对象增量从前窗末次 GC 到末窗末次 GC。"]
    lines += header("轮 组 配置 前p95/99 低p95/99 末p95/99 p99变化 堆对象增量 关闭空闲连接 最大迟发")
    for t in data["trials"]:
        for arm in ARMS:
            c, r = t["cases"][arm], t["resources"][arm]
            values = [" / ".join(score(c["windows"][phase]["job_us"]).split(" / ")[1:])
                      for phase in ("pre12", "post4", "post12")]
            lines.append(row(t["name"], GROUPS[t["group"]], arm, *values, delta(c), r["growth"], r["closed"],
                             t["lateness_ms"]["peak"]))
    return lines


def attribution(data):
    lines = ["### 按消息 ID 拆分", "",
             "各组各窗按端到端时长选最慢 98 笔，以下为同一批任务的分段均值。建连、事务体、提交均包含在收件内。"
             "其他为扣除分区等待、收件、确认和完成以后的余量。"]
    lines += header("组 配置 窗 总计 分区等待 收件 建连 事务体 提交 确认 完成 其他")
    for c in data["combined"]:
        for key, phase in (("pre", "前"), ("post", "末")):
            s = c[key]["mean_ns"]
            lines.append(row(GROUPS[c["group"]], c["arm"], phase,
                             *(ms(s[k]) for k in ("job", "wait", "inbox", "connect", "body", "commit", "ack", "finish")),
                             ms(s["rest"]-s["finish"])))
    lines += ["", "每列都从原始端到端时间逐笔扣除一项后重新排序，列出重排后末窗 p99 减前窗 p99。"
              "同一请求的各段可能相互影响，列间结果不可相加。"
              "单轮前、末窗各自最慢的 33 笔 ID 和全窗扣段重排结果见摘要中的 `tail_ids` 和 `without_ns`。"]
    fields = ("wait", "inbox", "connect", "begin", "body", "commit", "ack", "finish", "other")
    lines += header("组 配置 原增量 去等待 去收件 去建连 去开始 去事务体 去提交 去确认 去完成 去其他")
    for c in data["combined"]:
        lines.append(row(GROUPS[c["group"]], c["arm"], ms(c["delta"]*1000),
                         *(ms(c["post"]["without_ns"][k]-c["pre"]["without_ns"][k]) for k in fields)))
    lines += ["", "含上述 98 笔的去重批次与全部批次并列，顺序均为尾部批次 / 全部批次。"
              "同步列取每批最大同步等待的 p95。CPU 为同一 cgroup 在批内消耗的时间。"]
    lines += header("组 配置 窗 批次 binlog同步 redo同步 CPU-p95 节流批次 GC批次")
    for c in data["combined"]:
        for key, phase in (("pre", "前"), ("post", "末")):
            batches = [c[key][k] for k in ("tail_batches", "batches")]
            def pair(k, scale=None):
                return " / ".join(str(b[k]) if scale is None else f"{b[k]['p95']/scale:.3f}" for b in batches)
            lines.append(row(GROUPS[c["group"]], c["arm"], phase, pair("n"), pair("bin_max_ps", 10**9),
                             pair("redo_max_ps", 10**9), pair("cpu_us", 1000), pair("throttled"), pair("gc")))
    return lines


def exploration(data):
    if data["interference"]:
        return []
    lines = ["### 事后检查前窗的时间分布", "",
             "按每窗起点分成九段，每段 30 秒。逐笔统计最慢 98 个任务的分布。"
             "观察数据后选择第 90 至 149 秒，在前末窗各去掉这 60 秒，单独重排剩余任务。"
             "批次列依次为总批数、含超过 50 ms 任务的批数、binlog 或 redo 最长同步等待超过 20 ms 的批数、两者兼有的批数。"
             "这些切片和阈值不进入验收判据，不能归因到单笔请求。"]
    lines += header("组 配置 窗 逐段最慢任务数 90至149秒批次 其余批次 剩余任务 剩余p99")
    for c in data["combined"]:
        for key, phase in (("pre", "前"), ("post", "末")):
            s = c[key]["exploratory"]
            counts = [" / ".join(str(s[side][name]) for name in ("n", "slow", "sync", "both"))
                      for side in ("inside", "outside")]
            lines.append(row(GROUPS[c["group"]], c["arm"], phase, "、".join(map(str, s["buckets"])),
                             *counts, s["remaining"], ms(s["p99_us"]*1000)))
    return lines


def connections(data):
    lines = ["### 超过 20 ms 的 Redis 完成调用", "",
             "仅计正式六轮。连接覆盖目标为至少 90% 的慢调用有一次采样起止完整落在调用内。"
             "回放要求写后同步首样有效。追采另计首样后仍有样本的调用，满 5 ms 后按采样起点判断，含延迟的首样。"
             "最大空隙包含调用两端，未采到的区间保留未知。"]
    lines += header("时长 调用 双端相交/完整 时钟失配 连接完整 有追采 满5ms后有样 最大空隙 连接覆盖目标")
    for k, label in (("to30", "(20,30]"), ("over30", ">30"), ("all", "合计")):
        q = data["coverage"][k]
        lines.append(row(label, q["n"], f"{q['port_overlap']} / {q['port_inside']}", q["unaligned"],
                         q["socket_inside"], q["repeated_sample"], q["after5"], ms(q["max_gap_ns"]),
                         {None: "无样本", True: "达到", False: "未达到"}[q["target"]]))
    calls = [s for t in data["trials"] for s in t["stalls"]]
    if not calls:
        return lines
    lines += ["", "写前包括连接选择和命令编码。读取为第一次 Read，返回后包括解析和探针清理。"
              "发送 / 接收为字节峰值，区分首样与后续样本。"]
    lines += header("消息ID 总计 写前 写入 读前 读取 返回后 样本 最大空隙 首样发送/接收 后续发送/接收 错误/截断")
    for call in calls:
        s = call["socket"]
        later = f"{s['later_tx']} / {s['later_rx']}" if s["later"] else "—"
        lines.append(row(call["id"], ms(call["finish_ns"]), *map(ms, s["intervals_ns"].values()), s["n"],
                         ms(s["max_gap_ns"]), f"{s['first'][2]} / {s['first'][3]}", later, f"{s['errors']} / {s['dropped']}"))
    lines += ["", "下表逐笔统计采样次数。两路 PING 和唤醒列给出相交峰值，括号内为相交次数 / 完整次数。"
              "时钟失配时不作跨钟比较。"]
    lines += header("消息ID 执行前下界 执行 执行后下界 最长段 双端相交/完整 业务PING 空闲PING 唤醒迟发")
    for c in calls:
        bounds = c["bounds"]
        q = c["queues"]
        def pulse(key):
            if c["pulse_counts"] is None:
                return "—"
            p = c["pulse_counts"][key]
            return f"{ms(c['probes'][key])} ({p['n']} / {p['inside']})"
        lines.append(row(c["id"], ms(bounds["before"][0] if bounds else None), ms(c["execute_ns"]),
                         ms(bounds["after"][0] if bounds else None), SIDES[c["largest"]],
                         f"{q['n']} / {q['inside']}" if q is not None else "—",
                         *(pulse(k) for k in ("redis", "idle", "wake"))))
    occurrences = Counter()
    for t in data["trials"]:
        occurrences.update({(t["group"], s["arm"], s["phase"], s["largest"]) for s in t["stalls"]})
    repeated = [f"{GROUPS[g]} {a} {PHASES[p]}窗 {SIDES[s]} {n} 轮" for (g, a, p, s), n in sorted(occurrences.items())
                if n >= 2 and s != "unknown"]
    common = sum(len(t["common"]) for t in data["trials"])
    lines += ["", f"有 {common} 批慢调用涉及至少两个分区共同在途 5 ms 以上。"
              "同配置同窗至少两轮重复的最长段为" + ("、".join(repeated) or "零项") + "。"]
    return lines


def render():
    lines = ["# M47 同规格复测结果", "",
             "[预案](protocol.md) · [阶段结论](README.md) · [复算程序](../../scripts/m47-report.py)", "",
             "除特别说明外，时间均为毫秒，按原始整数计算后显示到小数点后三位。横线表示无样本或无法判断。"]
    previous = None
    for version in VERSIONS:
        path = f"evidence/{version}/summary.json"
        data = json.loads((ROOT/path).read_bytes())
        if data["go"] != version or data["mode"] != "full":
            raise ValueError("unexpected measurement")
        if previous and (data["hardware"] != previous["hardware"] or
                         datetime.fromisoformat(previous["trials"][-1]["finished"]) >=
                         datetime.fromisoformat(data["calibrations"][0]["started"])):
            raise ValueError("not sequential or mismatched hardware")
        previous = data
        lines += ["", f"## [{version}]({path})", ""]
        if data["interference"]:
            lines += ["**校准越线，暂停归因。** 本版保留全部数据，仅描述观测现象。", ""]
        for section in (calibration, comparisons, attribution, exploration, connections):
            if content := section(data):
                lines.extend(content)
                lines.append("")
    return "\n".join(lines)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true")
    args = parser.parse_args()
    target = ROOT/"results.md"
    content = render()
    if args.write:
        target.write_text(content)
    if content != target.read_text():
        raise ValueError("M47 table mismatch")
    print("M47: paired storage, calibration, recovery, sensitivity and queue coverage verified")
