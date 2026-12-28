"""Render the two independently replayed M46 summaries and compare idle policies."""
import argparse
from collections import Counter
from datetime import datetime
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]/"plans/m46"
VERSIONS = ("go1.26.12", "go1.27.0")
GROUPS = {"outage": "停机", "control": "在线"}
PHASES = {"pre12": "前", "online": "中", "post4": "低", "post12": "末"}
ARMS = ("stock", "keep")
SEGMENTS = ("tcp", "greeting", "auth", "session", "driver")
SIDES = ("before", "server", "after", "unknown")
MS = 1_000_000


def row(*values):
    return "| " + " | ".join(map(str, values)) + " |"


def header(columns):
    fields = columns.split()
    return ["", row(*fields), row(*(["---"]*len(fields)))]


def ms(n):
    return "—" if n is None else f"{n/MS:.3f}"


def change(c):
    return (ms(c["before"]*1000), ms(c["after"]*1000), f'{c["delta"]/1000:+.3f}',
            f'{c["delta"]*100/c["before"]:+.2f}%', "**越线**" if c["exceeded"] else "线内")


def compare(data):
    out = ["", "### 合并三轮后，恢复末窗比前窗慢多少", "",
           "每侧 9,720 笔。按完整任务 p99 判断，增幅同时超过 10% 和 10 ms 为越线。扣除建连后按每条消息重新排序，最后一列列出超过单轮界限的轮号。"]
    out += header("组 池 前p95 末p95 前p99 末p99 增量 增幅 合并判定 扣建连后增量 单轮越线")
    for c in data["combined"]:
        diff = c["post"]["without_ns"]["p99"]-c["pre"]["without_ns"]["p99"]
        out.append(row(GROUPS[c["group"]], c["arm"], *(ms(c[k]["job_us"]["p95"]*1000) for k in ("pre", "post")),
                       *change(c), f"{diff/MS:+.3f}", "、".join(map(str, c["alerts"])) or "无"))
    out += ["", "### 同一个窗口改变空闲连接上限", "",
            "建连笔数只计带收件任务上下文的 Connector.Connect。差值为 keep 减 stock。负值表示 keep 较快。"]
    out += header("组 窗 stock建连 keep建连 stock任务p99 keep任务p99 增量 增幅")
    for group, label in GROUPS.items():
        for phase, window in (("pre", "前"), ("post", "末")):
            a, b = [next(c[phase] for c in data["combined"] if c["arm"] == arm and c["group"] == group) for arm in ARMS]
            x, y = a["job_us"]["p99"], b["job_us"]["p99"]
            out.append(row(label, window, a["connected"], b["connected"], ms(x*1000), ms(y*1000),
                           f"{(y-x)/1000:+.3f}", f"{100*(y-x)/x:+.2f}%"))
    out += ["", "### 每轮复查", "",
            "前后各 3,240 笔。增幅同时超过 20% 和 20 ms 需复查。恢复初期或对应的在线 4 并发窗口单列。"]
    out += header("轮 组 池 前p95 末p95 前p99 末p99 增量 增幅 单轮判定 低并发p99")
    for trial in data["trials"]:
        for arm, c in trial["cases"].items():
            windows = c["windows"]
            out.append(row(trial["number"], GROUPS[trial["group"]], arm,
                           *(ms(windows[k]["job_us"]["p95"]*1000) for k in ("pre12", "post12")),
                           *change(c), ms(windows["post4"]["job_us"]["p99"]*1000)))
    return out


def setup(data):
    out = ["", "### 新建连接的耗时", "",
           "按任务建连笔数加权汇总六轮所有在线窗口的分段均值，各窗均值取整到 ns。池关闭数包含普通数据库请求。"]
    out += header("池 建连笔数 建连均值 TCP 首包 认证 初始化 其他 空闲超限关闭数")
    for arm in ARMS:
        windows = [w for t in data["trials"] for w in t["cases"][arm]["windows"].values() if w["connected"]]
        count = sum(w["connected"] for w in windows)
        means = [sum(w["dial_mean_ns"][k]*w["connected"] for w in windows)/count if count else None
                 for k in ("connect", *SEGMENTS)]
        out.append(row(arm, count, *map(ms, means), sum(t["resources"][arm]["closed"] for t in data["trials"])))
    out += ["", "前、末两窗只对发生建连的任务统计。列出总时长 p99 及各段算术均值，未建连的窗口留空。"]
    out += header("轮 组 池 窗 笔数 建连p99 建连均值 TCP 首包 认证 初始化 其他")
    for trial in data["trials"]:
        for arm, c in trial["cases"].items():
            for k in ("pre12", "post12"):
                w = c["windows"][k]
                means = w["dial_mean_ns"] or {}
                out.append(row(trial["number"], GROUPS[trial["group"]], arm, PHASES[k], w["connected"],
                               ms(w["dial_p99_ns"]), *(ms(means.get(part)) for part in ("connect", *SEGMENTS))))
    out += ["", "按每窗总耗时最慢 33 笔，计算同笔分段的均值变化。未建连的请求在建连各段记零。收件包含建连、事务体和提交。"]
    out += header("轮 组 池 任务 分区等待 收件 建连 TCP 首包 认证 事务体 提交 完成")
    keys = ("job", "wait", "inbox", "connect", "tcp", "greeting", "auth", "body", "commit", "finish")
    for t in data["trials"]:
        for arm, c in t["cases"].items():
            a, b = [c["windows"][k]["mean_ns"] for k in ("pre12", "post12")]
            out.append(row(t["number"], GROUPS[t["group"]], arm, *(f"{(b[k]-a[k])/MS:+.3f}" for k in keys)))
    return out


def redis(data):
    out = ["", "### 超过 20 ms 的完成调用", "",
           "按组和进程分别统计。斜杠后为出现过对应最长分段的独立轮次数。前、末两窗分别汇总。中间 8 秒在线窗和 4 并发窗计入后面的整轮表。"]
    out += header("组 池 窗 慢调用 执行前 执行 执行后 无法区分")
    for group, label in GROUPS.items():
        for arm in ARMS:
            for phase in ("pre12", "post12"):
                calls = [(t["number"], x["largest"]) for t in data["trials"] if t["group"] == group
                         for x in t["stalls"] if x["arm"] == arm and x["phase"] == phase]
                counts = Counter(k for _, k in calls)
                out.append(row(label, arm, PHASES[phase], len(calls),
                               *(f"{counts[k]}/{len({n for n, s in calls if s == k})}" for k in SIDES)))
    out += ["", "每轮统计两个进程在所有在线窗口的慢调用。跨分区批次要求至少两个分区共同在途 5 ms。PING 和唤醒列为超过 5 ms 的笔数 / 有相交观测的笔数。队列相交和完整覆盖分别要求至少一次双端观测与调用相交或完全落在调用内。"]
    out += header("轮 组 慢调用 跨分区批次 执行前 执行 执行后 无法区分 业务PING 空闲PING 唤醒 队列相交 完整覆盖")
    for t in data["trials"]:
        stalls = t["stalls"]
        counts = Counter(s["largest"] for s in stalls)
        def pulses(key):
            lengths = [s["probes"][key] for s in stalls if s["probes"][key] is not None]
            return f"{sum(x > 5*MS for x in lengths)}/{len(lengths)}"
        out.append(row(t["number"], GROUPS[t["group"]], len(stalls), len(t["common"]),
                       *(counts[k] for k in SIDES), *(pulses(k) for k in ("redis", "idle", "wake")),
                       *(sum(s["queues"][k] > 0 for s in stalls) for k in ("n", "inside"))))
    out += ["", "按每轮执行前或执行后占时最长的调用中客户端总耗时最大者列出。只取完整落在该段保守下界内的采样。队列为端口汇总字节数的最大值，破折号代表没有完整采样。"]
    out += header("轮 ID 客户端 执行 最长段 下界 上界 完整采样 主机发 主机收 容器发 容器收")
    for t in data["trials"]:
        samples = [s for s in t["stalls"] if s["contained"] is not None]
        if not samples:
            continue
        s = max(samples, key=lambda x: x["finish_ns"])
        k, q = s["largest"], s["contained"]
        out.append(row(t["number"], "`"+s["id"]+"`", ms(s["finish_ns"]), ms(s["execute_ns"]),
                       "执行前" if k == "before" else "执行后", *map(ms, s["bounds"][k]), q["inside"],
                       *(q[name] if q["inside"] else "—" for name in ("app_tx", "app_rx", "redis_tx", "redis_rx"))))
    out += ["", "按轮列出队列观测次数、完全位于采集窗口内的次数、各窗口 p99 的最大值与最大间隔。PING 和唤醒的间隔为各窗口最大相邻起点差。"]
    out += header("轮 队列次数 窗内次数 最慢窗p99 最大耗时 队列间隔 业务PING间隔 空闲PING间隔 唤醒间隔")
    for t in data["trials"]:
        series = list(t["probes"].values())
        out.append(row(t["number"], *(sum(w["queues"][k] for w in series) for k in ("n", "inside")),
                       *(ms(max(w["queues"][k] for w in series)) for k in ("p99_span_ns", "max_span_ns", "max_gap_ns")),
                       *(ms(max(w["pulses"][k]["max_gap_ns"] for w in series)) for k in ("redis", "idle", "wake"))))
    return out


def resources(data):
    out = ["", "### 资源成本", "",
           "池 0 的关闭数为 MaxIdleClosed 差值，含数据库请求及任务。堆对象增量为末窗终点减前窗终点。其余资源列为采样峰值，CPU 为首末样本之差，迟发按整轮两进程一起统计。"]
    out += header("轮 池 空闲峰值 末空闲 关闭数 RSS(KiB) 堆(KiB) 对象增量 FD 协程 线程 CPU秒 最大迟发 迟发≥500ms批数")
    for t in data["trials"]:
        for arm, stats in t["resources"].items():
            p = stats["peak"]
            cpu = sum(stats["ticks"].values())/data["hardware"]["clock_ticks"]
            out.append(row(t["number"], arm, stats["idle_peak"], stats["idle_final"], stats["closed"], p["rss_kib"],
                           p["heap_bytes"]//1024, stats["growth"], p["fds"], p["goroutines"], p["threads"],
                           f"{cpu:.2f}", t["lateness_ms"]["peak"], t["lateness_ms"]["over_slot"]))
    return out


def render():
    lines = ["# M46 连接池与传输观测结果", "",
             "[说明](README.md) · [预案](protocol.md) · [复算脚本](../../scripts/m46-report.py)", "",
             "stock 使用默认池。keep 仅将最大空闲数调为 12。时间单位均为 ms，另有标明的除外。按未舍入的整数判定。"]
    previous = None
    for version in VERSIONS:
        data = json.loads((ROOT/"evidence"/version/"summary.json").read_bytes())
        if data["go"] != version or data["mode"] != "full" or len(data["trials"]) != 6:
            raise ValueError("M46: wrong series")
        if previous:
            a, b = previous["trials"][-1]["finished"], data["trials"][0]["started"]
            if datetime.fromisoformat(a) >= datetime.fromisoformat(b) or any(
                    data[k] != previous[k] for k in ("hardware", "candidate", "protocol")):
                raise ValueError("M46: overlapping or incompatible series")
        previous = data
        total = data["total"]
        lines += ["", f"## [Go {version[2:]}](evidence/{version}/summary.json)", "",
                  f'{total["seconds"]:,} 秒，{total["http"]:,} 次 HTTP，{total["committed"]:,} 笔入账，'
                  f'{total["rejected"]:,} 次预期拒绝。任务连接新建 {total["connected"]:,} 次，复用 {total["reset"]:,} 次。']
        for func in (compare, setup, redis, resources):
            lines.extend(func(data))
    return "\n".join(lines)+"\n"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true")
    target = ROOT/"results.md"
    text = render()
    if parser.parse_args().write:
        target.write_text(text)
    if target.read_text() != text:
        raise SystemExit("M46: stale tables")
    print("M46: two serial toolchains, twelve trials and eight pooled comparisons verified")
