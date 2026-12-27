"""Regenerate comparisons from the two verified M44 summaries."""
import argparse
from collections import defaultdict
import csv
from datetime import datetime
from hashlib import sha256
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]/"plans/m44"
VERSIONS = ("go1.26.12", "go1.27.0")
LABELS = {"outage": "停机", "control": "在线", "pre12": "前 12", "post12": "末 12", "post4": "恢复 4"}


def sensitivity(path, summary):
    """Apply the M43 leave-one-pair-out check to all M44 single-cycle alerts."""
    source = path/"latency.csv"
    if sha256(source.read_bytes()).hexdigest() != summary["sha256"][source.name]:
        raise ValueError("changed latency records")
    groups = defaultdict(list)
    with source.open(newline="") as f:
        for row in csv.DictReader(f):
            if row["window"] in ("pre12", "post12"):
                groups[row["trial"], row["window"]].append((int(row["job_us"]), int(row["tick"])))
    for r in summary["cycles"]:
        trial = f"c{r['cycle']}-{r['arm']}-{r['cap']}"
        windows = [sorted(groups[trial, k], reverse=True) for k in ("pre12", "post12")]
        if any(len(w) != 1620 for w in windows) or [w[16][0] for w in windows] != [r["before"], r["after"]]:
            raise ValueError("single-cycle p99 mismatch "+trial)
        if not r["exceeded"]:
            continue
        changes = {}
        for tick in {t for _, t in windows[0]}:
            # The 99th percentile of 1,608 values is still 17th from the top.
            a, b = ([value for value, t in w if t != tick][16] for w in windows)
            changes[tick] = (b-a, b-a > 20_000 and (b-a)*5 > a)
        if len(changes) != 135:
            raise ValueError("incomplete paired batches "+trial)
        r["without_focus"] = changes[r["post"]["focus"]["tick"]][0]
        r["cleared"] = sum(not flag for _, flag in changes.values())


def inputs():
    results = {}
    previous = None
    config = None
    for v in VERSIONS:
        path = ROOT/"evidence"/v
        s = json.loads((path/"summary.json").read_bytes())
        run = json.loads((path/"run.json").read_bytes())
        if s["go"] != v or s["mode"] != "full" or run["mode"] != "full":
            raise ValueError("full records required for "+v)
        before, after = (datetime.fromisoformat(run[k]) for k in ("started", "finished"))
        if before >= after or (previous and before <= previous):
            raise ValueError("overlapping or out-of-order workloads")
        previous = after
        hardware = [run[k] for k in ("disk", "limits", "images", "mysql", "platform", "gomaxprocs")]
        if config and config != hardware:
            raise ValueError("different hosts or services")
        config = hardware
        sensitivity(path, s)
        results[v.removeprefix("go")] = s
    return results


def ms(n):
    return f"{n/1e6:.3f}"


def changes(r):
    return [ms(r["before"]*1000), ms(r["after"]*1000), f"{r['delta']/1000:+.3f}",
            f"{100*r['delta']/r['before']:+.1f}%", "越线" if r["exceeded"] else "线内"]


def tables(results):
    lines = ["# M44 逐消息实测表", "",
             "[阶段说明](README.md) · [判据](protocol.md) · [M43 原始异常复算](history.md) · "
             "[Go 1.26.12 明细](evidence/go1.26.12/summary.json) · "
             "[Go 1.27.0 明细](evidence/go1.27.0/summary.json)", "",
             "时间单位为 ms。池 0 为默认池，池 8 为最多 8 个打开和 8 个空闲连接。"
             "plain 只保留原计时，detail 额外采集逐消息时间线和 Go 执行跟踪。"
             "常在线对照和停机组各三轮，各轮使用该版本预定的先后顺序。整表保留越线结果。", ""]

    def table(title, intro, headers, rows):
        lines.extend(["## "+title, "", intro, "", "| "+" | ".join(headers)+" |",
                      "| "+" | ".join(["---"]*len(headers))+" |"])
        for row in rows:
            if len(row) != len(headers):
                raise ValueError(title+" column count")
            lines.append("| "+" | ".join(map(str, row))+" |")
        lines.append("")

    def each(name):
        for version, s in results.items():
            for r in s[name]:
                yield version, r

    base = ["Go", "组", "池"]
    change = ["差值", "涨幅", "判定"]
    for name, title, intro in (
        ("combined", "故障与常在线的合并结果", "每侧 4,860 笔。p99 增幅同时超过 10 ms 和 10% 时越线。"),
        ("cycles", "逐轮比较", "每侧 1,620 笔。p99 增幅同时超过 20 ms 和 20% 时越线。轮号从 0 起。")
    ):
        rows = []
        for v, r in each(name):
            pos = r["burst_medians"]
            rows.append([v, LABELS[r["group"]], r["cap"], *([r["cycle"]] if name == "cycles" else []),
                         r["arm"], *changes(r), ms(pos["0"]["p50"]*1000), ms(pos["1"]["p50"]*1000)])
        table(title, intro+" 先发、后发两列按末窗该进程在一对中的次序分组，"
              "给出同一轮同一秒的最慢任务差值中位数。", base + (["轮"] if name == "cycles" else []) +
              ["进程", "前窗 p99", "末窗 p99", *change, "先发", "后发"], rows)

    table("详细观测的影响", "仅比较同一窗口内两个进程，差值为 detail 减 plain。"
          "按预案同时超过 10 ms 和 10% 时标出。最后两列先按一对批次中的最慢任务取差，"
          "再按 detail 的发出次序取中位数。两进程还共享服务和主机，不能把差异完全归于计时开销。",
          base+["窗", "plain p99", "detail p99", *change, "先发", "后发"],
          ([v, LABELS[r["group"]], r["cap"], LABELS[r["phase"]], *changes(r),
            *(ms(r["burst_medians"][str(i)]["p50"]*1000) for i in (0, 1))] for v, r in each("probes")))

    detail = [(v, r) for v, r in each("cycles") if r["arm"] == "detail"]
    parts = ["publish", "read", "lease", "finish", "lookup", "cleanup", "ack_extra", "gaps", "http"]

    def identity(v, r):
        return [v, LABELS[r["group"]], r["cap"], r["cycle"]]

    def diff(r, key, field):
        return ms(r["post"][key][field]-r["pre"][key][field])

    table("单轮越线的慢请求", "两种进程均列出。任务至余项各列为末窗最慢 17 笔与前窗最慢 17 笔的均值差。"
          "提交已包含在收件内。选取末窗入选笔数最多的批次，并列取最早一秒。按上期复算方法，从前后窗各去掉"
          "该秒的 12 笔，重算 p99 差。另列逐一剔除所有 135 对批次后不再越线的次数。判定始终使用完整窗口。",
          base+["轮", "进程", "任务", "等分区", "收件", "其中提交", "原 ACK", "余项",
                "选中秒", "剔除后 p99 差", "不再越线次数", "末窗 p99 ID"],
          ([*identity(v, r), r["arm"], *(diff(r, "mean_ns", k) for k in ("job", "wait", "inbox", "commit", "ack", "rest")),
            r["post"]["focus"]["tick"], ms(r["without_focus"]*1000), r["cleared"],
            "`"+r["post"]["focus"]["p99_id"]+"`"] for v, r in each("cycles") if r["exceeded"]))

    table("同笔耗时分解", "只分析 detail。前、末窗分别按任务总时长选取最慢的 17 笔，"
          "各列为对应集合均值的末窗减前窗。任务均值差等于分区等待、收件、原 ACK 以及余项均值差之和。"
          "下表从发布到 HTTP 的九列是余项分解，显示值有舍入。命令级数据见各轮 pre、post 的 stage_ns。",
          base+["轮", "任务", "等分区", "收件", "原 ACK", "余项", "发布", "流读取", "租约", "完成",
                "查询", "清理", "ACK 外层", "间隔", "HTTP"],
          ([*identity(v, r), *(diff(r, "mean_ns", k) for k in ("job", "wait", "inbox", "ack", "rest")),
            *(diff(r, "parts_ns", k) for k in parts)] for v, r in detail))

    table("调度与网络等待", "仍取同一组最慢 17 笔。余项内可运行等待取请求协程扣除分区等待、收件及"
          "完整 ACK 调用后的时间交集，报告均值上下界。不能对齐的 ID 仍计入，界限放宽。其余四列为"
          "各协程标记期间的均值差，均与上表时间段重叠。网络指 Go 协程等待网络就绪，不能据此确定服务器执行时间。",
          base+["轮", "前窗余项内可运行", "末窗余项内可运行", "请求可运行差", "回调可运行差",
                "请求网络差", "回调网络差", "未对齐笔数（前 / 末）"],
          ([*identity(v, r), *("–".join(ms(r[w]["overlap_ns"]["runnable_"+k]) for k in ("min", "max"))
                              for w in ("pre", "post")),
            *(diff(r, "overlap_ns", k) for k in ("job_ready", "child_ready", "job_network", "child_network")),
            f"{r['pre']['uncertain']} / {r['post']['uncertain']}"] for v, r in detail))

    focus = []
    for v, r in detail:
        b = r["post"]["focus"]
        overlap = b["overlap_5ms"]
        ops = ", ".join(sorted(set(x["stage"] for x in overlap))) or "—"
        bound = min((x["network_min_ns"] for x in overlap), default=0)
        focus.append([*identity(v, r), b["tick"], b["selected"], b["aligned"],
                      f"{len({x['slot'] for x in overlap})} / {b['slots']}", ops, ms(b["common_ns"]),
                      ms(bound), "`"+b["p99_id"]+"`"])
    table("末窗慢批", "按最慢 17 笔中入选最多的一秒选批，并列取最早。列出整批 12 笔的可对齐数量。"
          "探索性检查该批多个不同分区的命令是否至少同时在途 5 ms，取所有可行对齐点的保守交集，"
          "排除收件事务与 ACK。选择分区最多、并列时交集最长的组合。网络下界为每笔命令时长减去请求标记期间"
          "全部非网络状态时长，下限为零，表内取这些下界的最小值。它适用于整个命令，可能落在共同区间外。"
          "5 ms 仅用于定位，不参与判定。p99 ID 属于该末窗，可能不在选中批。"
          "完整入选 ID 及相交记录见对应摘要的 ids 和 focus。",
          base+["轮", "秒", "入选", "可对齐", "相交分区 / 占用", "同时在途", "共同区间", "网络下界", "p99 ID"], focus)

    table("进程资源", "每个进程从第一轮前窗结束到最后一轮末窗结束比较 GC 后堆对象。"
          "单轮列仅列停机轮相同口径，任一增量达到 1,024 个对象需复查。RSS 和其他峰值来自定时采样。",
          ["Go", "进程", "采样数", "堆对象净增", "停机轮净增", "RSS 峰值 MiB", "协程峰值", "FD 峰值", "判定"],
          ([v, arm, u["samples"], u["net"], " / ".join(map(str, u["growth"])), f"{u['peak']['rss_kib']/1024:.1f}",
            u["peak"]["goroutines"], u["peak"]["fds"], "线内" if u["bounded"] else "复查"]
           for v, summary in results.items() for arm, u in summary["resources"].items()))
    table("计时完整性", "调度标记包含停机时被拒的请求，成功请求另有一次回调。"
          "原始标记指直接解码的事件。解析器为保持因果顺序调整时间戳，调整笔数按成功 ID 去重。"
          "分别对两组标记求四处边界的最小冲突量，未对齐及超 10 μs 列指解析后。保留全部样本。"
          "HELLO 和脚本加载是已计入外层调用的嵌套活动。迟到指实际派发相对计划时刻的最大差值。",
          ["Go", "标记区间", "成功时间线", "调整笔数", "原始最大偏差 μs", "未对齐", "偏差超 10 μs", "解析后最大偏差 μs", "HELLO", "脚本加载", "派发迟到"],
          ([v, s["roles"], q["messages"], q["shifted"], f"{q['max_raw_skew_ns']/1000:.3f}", q["unaligned"], q["over_10us"], f"{q['max_skew_ns']/1000:.3f}",
            q["hellos"], q["loads"], s["lateness_ms"]["peak"]] for v, s in results.items() for q in [s["quality"]]))
    return "\n".join(lines)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true")
    target = ROOT/"results.md"
    content = tables(inputs())
    if parser.parse_args().write:
        target.write_text(content)
    if target.read_text() != content:
        raise ValueError("M44 table mismatch")
    print("M44: two serial workloads, paired summaries and scheduler tables verified")
