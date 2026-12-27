"""Render reviewed M45 summaries. Recompute both summaries with m45-report.py first."""
import argparse
from collections import defaultdict
import csv
from hashlib import sha256
from datetime import datetime
import json
from pathlib import Path

PLAN = Path(__file__).resolve().parents[1]/"plans/m45"
VERSIONS = ("go1.27.0", "go1.26.12")
GROUP = {"control": "在线", "outage": "停机"}
PROBES = ("redis", "idle", "wake")
MS = 1_000_000


def checked():
    runs = []
    for version in VERSIONS:
        data = json.loads((PLAN/"evidence"/version/"summary.json").read_bytes())
        if (data["go"], data["mode"], len(data["trials"])) != (version, "full", 6):
            raise ValueError("M45: incomplete series")
        if runs:
            first = datetime.fromisoformat(data["trials"][0]["started"])
            last = datetime.fromisoformat(runs[-1]["trials"][-1]["finished"])
            if first <= last or any(runs[-1][k] != data[k] for k in ("hardware", "protocol", "candidate")):
                raise ValueError("M45: overlapping or incompatible series")
        runs.append(data)
    return runs


def row(*values):
    return "| " + " | ".join(map(str, values)) + " |"


def header(fields):
    names = fields.split()
    return ["", row(*names), row(*(["---"]*len(names)))]


def ms(ns):
    return "—" if ns is None else f"{ns/MS:.3f}"


def change(c):
    return (f'{c["before"]/1000:.3f}', f'{c["after"]/1000:.3f}', f'{c["delta"]/1000:+.3f}',
            f'{c["delta"]*100/c["before"]:+.2f}%', "**越线**" if c["exceeded"] else "线内")


def cases(data):
    for r in data["trials"]:
        for c in r["cases"]:
            yield (r["number"], GROUP[r["group"]], c["arm"], c["cap"]), c, c["windows"]["pre12"], c["windows"]["post12"]


def latency(data):
    rows = ["", "### 同配置三轮合并", "",
            "每侧合并 4,860 笔后重新排序。p99 同时增加超过 10 ms 和 10% 时标为越线。最后两列按单轮界限统计。"]
    rows += header("组 进程 池 前p95 末p95 前p99 末p99 增量 增幅 合并判定 单轮越线轮号 重复越线")
    for c in data["combined"]:
        rows.append(row(GROUP[c["group"]], c["arm"], c["cap"], f'{c["pre95"]/1000:.3f}',
                        f'{c["post95"]/1000:.3f}', *change(c), "、".join(map(str, c["alerts"])) or "无",
                        "是" if c["repeated"] else "否"))
    rows += ["", "### 每轮独立比较", "",
             "前后各 1,620 笔。p99 同时增加超过 20 ms 和 20% 时复查。末列为 135 对同秒批次中末窗最大任务耗时更高的批数。"]
    rows += header("轮 组 进程 池 前p95 末p95 前p99 末p99 增量 增幅 单轮判定 变慢批数")
    for keys, c, pre, post in cases(data):
        rows.append(row(*keys, *(f'{w["job_us"]["p95"]/1000:.3f}' for w in (pre, post)), *change(c), c["slower_bursts"]))
    return rows


def sensitivity(data):
    """Re-rank each alert after leaving out each trial in turn. Keep the full decision."""
    rows = ["", "### 合并越线是否集中在一轮", "",
            "按轮号升序列出两侧最慢 49 笔的来源。末列依次从两侧去掉同一轮，重排余下 3,240 笔，取降序第 33 笔的差。此项事后复核只说明结果对轮次的敏感度，不改变全量判定。"]
    rows += header("组 进程 池 轮号 前窗笔数 末窗笔数 末窗p99消息 逐轮去掉后增量")
    groups = defaultdict(list)
    for r in data["trials"]:
        n = r["number"]
        key = f"r{n}/latency.csv"
        path = PLAN/"evidence"/data["go"]/key
        if sha256(path.read_bytes()).hexdigest() != data["sha256"][key]:
            raise ValueError("M45: changed latency file")
        with path.open(newline="") as f:
            for record in csv.DictReader(f, strict=True):
                phase = record["window"]
                if phase in ("pre12", "post12"):
                    _, arm, cap = record["trial"].split("-")
                    groups[r["group"], arm, int(cap), phase].append(
                        (int(record["job_us"]), n, int(record["tick"]), int(record["worker"])))
    for c in data["combined"]:
        group, arm, cap = c["group"], c["arm"], c["cap"]
        pair = [sorted(groups[group, arm, cap, phase], reverse=True) for phase in ("pre12", "post12")]
        if any(len(values) != 4860 or values[48][0] != c[k] for values, k in zip(pair, ("before", "after"))):
            raise ValueError("M45: pooled p99")
        if not c["exceeded"]:
            continue
        trials = sorted({x[1] for x in pair[0]})
        shares = [" / ".join(str(sum(x[1] == n for x in values[:49])) for n in trials) for values in pair]
        changes = []
        for excluded in trials:
            pre, post = [[x[0] for x in values if x[1] != excluded][32] for values in pair]
            changes.append(f"{(post-pre)/1000:+.3f}")
        _, n, tick, worker = pair[1][48]
        mid = f"c{n}-{arm}-{cap}-post12-{tick:06d}-{worker:02d}"
        rows.append(row(GROUP[group], arm, cap, " / ".join(map(str, trials)), *shares, "`"+mid+"`", " / ".join(changes)))
    return rows


def tails(data):
    rows = ["", "### 慢请求的同笔分段", "",
            "各窗独立取任务耗时最慢的 17 笔，按列列出均值的末窗减前窗。分段可嵌套。收件包含 Begin 前、Begin、事务体与提交。其余为任务扣去分区等待、收件和 ACK。完成调用包含在其余中。"]
    rows += header("轮 组 进程 池 任务 分区等待 收件 Begin前 Begin 事务体 提交 ACK 其余 完成")
    for keys, _, pre, post in cases(data):
        def delta(*names):
            return f'{sum(post["mean_ns"][k]-pre["mean_ns"][k] for k in names)/MS:+.3f}'
        rows.append(row(*keys, delta("job"), delta("wait"), delta("inbox"), delta("connect", "reset", "other_before"),
                        *(delta(k) for k in ("begin", "body", "commit", "ack", "rest", "finish"))))
    rows += ["", "以下拆开 Begin 前和事务体。预处理是四个操作内的子集。等连接两列覆盖慢请求所在的整批，按批去重，列出次数及累计时间的差。"]
    rows += header("轮 组 进程 池 建连 重置 其余Begin前 首次准备前 插入收件 锁读 业务写 标完成 预处理 等连接次数 等连接累计")
    for keys, _, pre, post in cases(data):
        a, b = pre["mean_ns"], post["mean_ns"]
        spans = ["connect", "reset", "other_before", "body_entry", "receipt", "lock", "write", "mark"]
        prepares = sum(b[k]-a[k] for k in b if k.endswith("_prepare"))
        waits, total = (post["tail_host"][k]-pre["tail_host"][k] for k in ("pool_waits", "pool_ns"))
        rows.append(row(*keys, *(f"{(b[k]-a[k])/MS:+.3f}" for k in spans), f"{prepares/MS:+.3f}", waits, f"{total/MS:+.3f}"))
    return rows


def probes(data):
    rows = ["", "### 完成调用与独立探针", "",
            "按整轮统计客户端调用超过 20 ms 的笔数。跨分区批次要求至少两个分区的慢调用共同在途至少 5 ms。只有一个分段的下界大于另两段的上界时，才计入该段。无法区分的另列。三种探针各列出重叠样本超过 5 ms 的调用数与有重叠样本的调用数。"]
    rows += header("轮 组 慢调用 跨分区批次 最多分区 执行前 执行 执行后 不确定 业务PING 空闲PING 唤醒")
    for r in data["trials"]:
        stalls = r["stalls"]
        segments = ("before", "server", "after", "unknown")
        side = [x["largest"] for x in stalls]
        def counts(key):
            spans = [x["probes"][key] for x in stalls if x["probes"][key] is not None]
            return f"{sum(n > 5*MS for n in spans)}/{len(spans)}"
        rows.append(row(r["number"], GROUP[r["group"]], len(stalls), len(r["common"]),
                        max((x["slots"] for x in r["common"]), default=0),
                        *(side.count(k) for k in segments), *(counts(k) for k in PROBES)))
    rows += ["", "每轮优先选共同在途分区最多、其次重叠最长的一批，列出其中最慢的一笔。若没有跨分区慢批，列出单笔最长的慢调用。无慢调用则省略该轮。处理前与执行后均给出下界至上界。探针取与该笔在途区间相交的最大观测值，破折号表示没有覆盖。"]
    rows += header("轮 ID 分区数 共同在途 客户端 执行前 执行 执行后 业务PING 空闲PING 唤醒")
    for r in data["trials"]:
        if not r["stalls"]:
            continue
        common = max(r["common"], key=lambda x: (x["slots"], x["ns"]), default=None)
        sample = max((x for x in r["stalls"] if not common or x["id"] in common["ids"]), key=lambda x: x["finish_ns"])
        def span(key):
            return "–".join(map(ms, sample["bounds"][key])) if sample["bounds"] else "—"
        rows.append(row(r["number"], "`"+sample["id"]+"`", common["slots"] if common else 1,
                        ms(common["ns"] if common else None),
                        ms(sample["finish_ns"]), span("before"), ms(sample["execute_ns"]), span("after"),
                        *(ms(sample["probes"][k]) for k in PROBES)))
    rows += ["", "每个在线窗口分别计算探针 p99，表中取各窗 p99 的最大值。最大间隔只比较同一窗口内相邻的采样起点。"]
    rows += header("轮 探针 总次数 超过5ms 最大窗p99 最大耗时 最大间隔")
    for r in data["trials"]:
        for key in PROBES:
            samples = [phase["samplers"][key] for phase in r["probes"].values()]
            rows.append(row(r["number"], key, *(sum(s[k] for s in samples) for k in ("n", "over5")),
                            *(ms(max(s[k] for s in samples)) for k in ("p99", "peak_ns", "max_gap_ns"))))
    return rows


def resources(data):
    rows = ["", "### 进程资源和发批延迟", "",
            "分别取各采样点峰值。堆对象增量取末窗终点减前窗终点。CPU 秒按首末样本的用户及系统时钟差换算。末两列为整轮两个进程共有的批次统计。"]
    rows += header("轮 进程 样本 RSS(MiB) 堆(MiB) 堆对象 增量 协程 FD 线程 CPU秒 最大迟发(ms) 迟发≥500ms批数")
    for r in data["trials"]:
        for name, res in r["resources"].items():
            p = res["peak"]
            cpu = sum(res["ticks"].values())/data["hardware"]["clock_ticks"]
            rows.append(row(r["number"], name, res["n"], f'{p["rss_kib"]/1024:.2f}', f'{p["heap_bytes"]/2**20:.2f}',
                            p["heap_objects"], res["growth"], p["goroutines"], p["fds"], p["threads"], f"{cpu:.2f}",
                            r["lateness_ms"]["peak"], r["lateness_ms"]["over_slot"]))
    return rows


def render():
    lines = ["# M45 独立试验记录", "", "[阶段结论](README.md) · [预案](protocol.md) · [复算](../../scripts/m45-report.py)",
             "", "时间单位均为 ms，另有标明的除外。池 0 为默认值，池 8 为最多 8 个打开及空闲连接。两进程均记录完成命令与事务分段，detail 另记命令时间线。按未舍入的整数判断，常在线与停机组分别统计。"]
    for data in checked():
        v, total = data["go"], data["total"]
        lines += ["", f"## [Go {v[2:]}](evidence/{v}/summary.json)", "",
                  f'共 {total["seconds"]:,} 秒，{total["http"]:,} 次 HTTP，{total["committed"]:,} 笔入账，'
                  f'{total["rejected"]:,} 次预期拒绝。{total["finish"]:,} 条完成记录中有 {total["uncertain"]:,} 条按 MONITOR 时点直接扣除整个执行耗时会出现负余量。']
        for fn in latency, sensitivity, tails, probes, resources:
            lines.extend(fn(data))
    return "\n".join(lines)+"\n"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true")
    path = PLAN/"results.md"
    result = render()
    if parser.parse_args().write:
        path.write_text(result)
    if path.read_text() != result:
        raise SystemExit("M45: stale results")
    print("M45: 12 independent trials and 16 pooled contrasts verified")
