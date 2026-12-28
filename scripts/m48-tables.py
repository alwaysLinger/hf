"""Render M48 from two independently replayed, fixed-version summaries."""
import argparse
from datetime import datetime
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]/"plans/m48"
GROUP = {"outage": "停机", "control": "在线"}
START = {"cold": "冷", "warm": "热"}
PHASE = {"pre12": "前", "post12": "末", "warm": "预热", "post4": "低", "online": "中"}
ARM = ("detail", "stock")
SIDE = {"before": "执行前", "after": "执行后", "server": "执行", "unknown": "未定"}


def row(*values):
    return "| " + " | ".join("—" if v is None else str(v) for v in values) + " |"


def table(names):
    titles = names.split()
    return ["", row(*titles), row(*(["---"]*len(titles)))]


def ms(ns):
    return None if ns is None else f"{ns/1e6:.3f}"


def delta(us):
    return f"{us/1000:+.3f}"


def label(item):
    return START[item["startup"]]+GROUP[item["group"]]


def calibration(d):
    lines = ["### 观测校准", "",
             "A 为原外围观测，B 增加应用连接采样，C 再开独立队列采样。每版按 ABC、BCA、CAB 三组轮换。"
             "应用 CPU 按时钟滴答增量除以任务数，包含同进程其他 HTTP 路径。独立进程 CPU 按在线窗首、末采样累积值相减。"]
    lines += table("配置 观测 笔数 p50 p95 p99 Redis完成p99 应用CPU毫秒/笔")
    for arm in ARM:
        for p, s in d["calibration"][arm]["costs"].items():
            lines.append(row(arm, p, s["n"], *(f"{s['job_us'][k]/1000:.3f}" for k in ("p50", "p95", "p99")),
                             ms(s["finish_ns"]["p99"]), ms(s["cpu_ns"])))
    lines += table("配置 对比 组1差值 组2差值 组3差值 合并差值 变化率 干扰越线")
    for arm in ARM:
        for pair, c in d["calibration"][arm]["changes"].items():
            lines.append(row(arm, pair[1]+"−"+pair[0], *(delta(x["delta_us"]) for x in c["directions"]),
                             delta(c["delta"]), f"{c['delta']*100/c['before']:+.2f}%", "是" if c["exceeded"] else "否"))
    lines += table("轮次 观测 detail任务p99 stock任务p99 独立采样CPU秒 HTTP 入账")
    for t in d["calibrations"]:
        cpu = sum(s["observer"]["cpu_ns"] for s in t["probes"].values()) if t["profile"] == "C" else None
        lines.append(row(t["name"], t["profile"], *(f"{t['cases'][a]['job_us']['p99']/1000:.3f}" for a in ARM),
                         f"{cpu/1e9:.3f}" if cpu is not None else None, t["total"]["http"], t["total"]["committed"]))
    return lines


def comparisons(d):
    lines = ["### 全窗尾延迟", "",
             "前窗和末窗各 270 秒。热轮的额外 180 秒单独计数。合并比较每窗 9,720 笔。"
             "复查列列出单轮同时超过 20% 和 20 ms 的配对编号。"]
    lines += table("组别 配置 前窗p99 末窗p99 差值 变化率 合并回退 复查")
    for c in d["combined"]:
        lines.append(row(label(c), c["arm"], f"{c['before']/1000:.3f}", f"{c['after']/1000:.3f}",
                         delta(c["delta"]), f"{100*c['delta']/c['before']:+.2f}%", "是" if c["exceeded"] else "否",
                         "、".join(map(str, c["alerts"])) or "无"))
    lines += ["", "各自先算末窗减前窗，再用停机组的差值减常在线组的差值。正数表示停机组相对变慢。"
              "最后一列为热轮结果减冷轮结果。该比较保留两组环境的共同变化及噪声限制。"]
    lines += table("配置 冷轮净差 热轮净差 热减冷")
    for arm in ARM:
        lines.append(row(arm, *(delta(d["effects_us"][arm][k]) for k in ("cold", "warm", "warm_minus_cold"))))
    lines += table("轮次 配对 组别 HTTP 入账 预期503 detail前/末p99 stock前/末p99 最大迟发")
    for t in d["trials"]:
        scores = [" / ".join(f"{t['cases'][a][k]/1000:.3f}" for k in ("before", "after")) for a in ARM]
        lines.append(row(t["name"], t["number"], label(t), *(t["total"][k] for k in ("http", "committed", "rejected")),
                         *scores, t["lateness_ms"]["peak"]))
    return lines


def split(d):
    lines = ["### 启动后第 90 至 149 秒", "",
             "每窗独立计时，按 30 秒分桶。最慢 1% 向上取整，平局按 ID 降序。"
             "集中的单轮门槛为该时段占最慢笔数至少 4/9。合并也达 4/9 且三轮至少两次达到门槛才算重复。"
             "批次列依次为批次总数、含任务超过 50 ms 的批次、同步等待峰值超过 20 ms 的批次、同时满足二者的批次。"]
    lines += table("组别 配置 窗 最慢笔数逐桶分布 时段占比 达线轮数 重复 时段内批次 时段外批次")
    for c in d["combined"]:
        for key in ("warm", "pre12", "post12"):
            if key not in c["windows"]:
                continue
            w = c["windows"][key]
            s = w["tail"]
            counts = [" / ".join(str(w[k][field]) for field in ("n", "slow", "sync", "both")) for k in ("middle", "other")]
            lines.append(row(label(c), c["arm"], PHASE[key], "、".join(map(str, s["buckets"])),
                             f"{s['inside']}/{s['n']}", len(w["cluster_rounds"]),
                             "是" if w["repeated_cluster"] else "否", *counts))
    lines += ["", "### 按消息 ID 重排", "",
              "保留原始 ID 集，分别从每笔任务中扣除一项再重排，得到新的末窗减前窗 p99。"
              "各项可能嵌套，不能相加或当作去掉某步骤的实际收益。"]
    fields = ("wait", "inbox", "connect", "begin", "body", "commit", "ack", "finish")
    lines += table("组别 配置 原差值 去等待 去收件 去建连 去事务开始 去事务体 去提交 去确认 去Redis完成")
    for c in d["combined"]:
        pre, post = (c["windows"][p]["without_ns"] for p in ("pre12", "post12"))
        lines.append(row(label(c), c["arm"], delta(c["delta"]), *(f"{(post[k]-pre[k])/1e6:+.3f}" for k in fields)))
    lines += ["", "下表在原始任务最慢 1% 中取分段均值。收件内的 MySQL 建连和复用分支互斥，未发生计零。"]
    lines += table("组别 配置 窗 总耗时 等待 收件 建连 复用 开始 事务体 提交 确认 Redis完成")
    for c in d["combined"]:
        for phase in ("pre12", "post12"):
            parts = c["windows"][phase]["mean_tail_ns"]
            lines.append(row(label(c), c["arm"], PHASE[phase],
                             *(ms(parts[k]) for k in ("job", "wait", "inbox", "connect", "reset", "begin",
                                                      "body", "commit", "ack", "finish"))))
    return lines


def queue_peaks(obs):
    return f"{obs['tx']} / {obs['rx']}" if obs.get("inside") else None


def slow_calls(trials):
    lines = table("轮次 消息ID 总耗时 执行 最长段 唤醒 应用空隙 独立完整数 独立迟发 独立最大空隙 发送/接收字节 空隙内样本 空隙内发送/接收字节")
    for t in trials:
        for s in sorted(t["stalls"], key=lambda r: (r["interval"][0], r["id"])):
            app_gap = None if t["profile"] == "A" else s["socket"]["max_gap_ns"]
            obs = s.get("observer") or {}
            gap = s.get("gap_observer") or {}
            lines.append(row(t["name"], s["id"], ms(s["finish_ns"]), ms(s["execute_ns"]),
                             SIDE.get(s["largest"], "未定"), ms(s["probes"]["wake"]), ms(app_gap),
                             obs.get("inside"), ms(obs.get("late_ns")), ms(obs.get("max_gap_ns")),
                             queue_peaks(obs), gap.get("inside"), queue_peaks(gap)))
    return lines


def observation(d):
    lines = ["### 超过 20 ms 的 Redis 完成调用", "",
             "完整落入要求样本起止都在区间内。进程内首样为同步观测。独立进程按源端口及时间匹配，"
             "另计应用采样最长空隙内扣除时钟误差后仍有完整独立样本的调用数。无自然样本的项保留未知。"]
    lines += table("范围 区间 笔数 应用完整 有追采 应用最大空隙 独立完整 独立保守盲区上界 空隙内有样本")
    for key, name in (("measured", "正式"), ("warmup", "预热")):
        for region, text in (("to30", "(20,30]"), ("over30", ">30"), ("all", "合计")):
            s = d["coverage"][key][region]
            lines.append(row(name, text, s["n"], s["socket_inside"], s["repeated_sample"], ms(s["max_gap_ns"]),
                             s["independent"], ms(s["blind_ns"]), s["gap_matches"]))
    lines += ["", "逐笔列出业务 Redis 执行耗时、最长段、主机唤醒迟发和采样情况。"
              "独立最大空隙按完整扫描之间及两端的未采样时间计算。发送和接收字节各取完整样本的峰值。"
              "最后两列只统计应用最长空隙内的独立样本。",
              "", "#### 校准轮", "", "校准不计入上表覆盖率。A 未启用应用连接采样，仅 C 启用独立采样。",
              *slow_calls(d["calibrations"]), "", "#### 正式轮及预热窗", *slow_calls(d["trials"])]
    lines += ["", "### 资源与观测质量", "",
              "应用内存、协程、文件描述符为前窗至末窗两进程各采样点的最大值。堆对象净增为各进程末窗末减前窗末。"
              "独立进程各在线窗口单独启停，CPU 包含预热，扫描耗时和调度迟发取各窗 p99 的最大值。"]
    lines += table("轮次 RSS峰值KiB 协程 文件描述符 堆净增detail/stock 独立采样CPU秒 重复端口缺测 扫描p99 迟发p99 跨钟超限")
    for t in d["trials"]:
        u = t["resources"]
        peaks = [max(u[arm]["peak"][k] for arm in ARM) for k in ("rss_kib", "goroutines", "fds")]
        obs = [p["observer"] for p in t["probes"].values()]
        lines.append(row(t["name"], *peaks, " / ".join(str(u[a]["growth"]) for a in ARM),
                         f"{sum(o['cpu_ns'] for o in obs)/1e9:.3f}",
                         sum(o["ambiguous"] for o in obs), ms(max(o["p99_span_ns"] for o in obs)), ms(max(o["p99_late_ns"] for o in obs)),
                         sum(len(p["drift"]) for p in t["probes"].values())))
    return lines


def render():
    lines = ["# M48 · 冷启动、预热与恢复复算", "",
             "[试验预案](protocol.md) · [复测步骤](README.md) · [范围](support.md)", "",
             "时间默认为毫秒。计算使用未舍入的单笔记录，分位数取最近秩。破折号表示缺测或不适用。"]
    previous = None
    for v in ("go1.26.12", "go1.27.0"):
        source = "evidence/"+v+"/summary.json"
        d = json.loads((ROOT/source).read_bytes())
        if d["go"] != v or d["mode"] != "full":
            raise ValueError("expected a full M48 deployment")
        if previous is not None:
            if previous["hardware"] != d["hardware"]:
                raise ValueError("M48 hardware or service drift between versions")
            end = datetime.fromisoformat(previous["trials"][-1]["finished"])
            if end >= datetime.fromisoformat(d["calibrations"][0]["started"]):
                raise ValueError("M48 versions overlap or ran out of order")
        previous = d
        lines += ["", "## "+v, "", f"[逐轮摘要]({source})。复查结果为 `{d['review']}`。"]
        for section in (calibration, comparisons, split, observation):
            lines += ["", *section(d)]
    return "\n".join(lines)+"\n"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true")
    args = parser.parse_args()
    target = ROOT/"results.md"
    expected = render()
    if args.write:
        target.write_text(expected)
    if target.read_text() != expected:
        raise SystemExit("M48 result tables changed")
    print("M48: calibration, startup, timing, observer and resource tables match")
