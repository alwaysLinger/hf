"""Derive the M49 tables from independently verified replay summaries."""
import argparse
from datetime import datetime
import json
from pathlib import Path
import runpy

prior = runpy.run_path(str(Path(__file__).with_name("m48-tables.py")))
row, table, ms, delta, arms = (prior[key] for key in ("row", "table", "ms", "delta", "ARM"))
ROOT = Path(__file__).resolve().parents[1]/"plans/m49"
VERSIONS = ("go1.26.12", "go1.27.0")


def check(condition, message):
    if not condition:
        raise ValueError("M49 tables: "+message)


def observe(d):
    lines = ["", "事后按任务耗时取最慢 1%（向上取整，同耗时按 ID 降序）。"
             "列出覆盖批次数、最集中三批包含的任务数、同批 binlog 或 redo 同步至少 10 ms 的任务数，"
             "以及逐笔提交或等待至少 10 ms、Redis 完成超过 20 ms 的任务数。各列可重叠。"]
    lines += table("配置 档位 尾部任务 涉及批次 前三批任务 同批同步 提交 等待 Redis完成")
    for arm in arms:
        for mode, counts in d["calibration"][arm]["tail"].items():
            lines.append(row(arm, mode, *(counts[k] for k in ("n", "batches", "top_three", "sync", "commit", "wait", "redis"))))
    lines += table("范围 超过20ms 有效 仅歧义 端口缺失 无全帧 跨钟不确定 采样错误及丢弃 达到80%")
    for name, c in [("校准C", d["calibration_coverage"]), *d["by_trial"].items(), ("正式合计", d["coverage"])]:
        if name == "正式合计" and not d["trials"]:
            continue
        lines.append(row(name, *(c[k] for k in ("n", "valid", "ambiguous", "missing", "no_frame", "clock", "errors")),
                         {None: "未知", True: "是", False: "否"}[c["target"]]))
    sampled = [t for t in d["calibrations"] if t["profile"] == "C"]+d["trials"]
    lines += table("轮次 CPU秒 完整扫描数 歧义帧 各窗最大扫描p99 最大迟发 最大间隔")
    for t in sampled:
        stats = [v["observer"] for v in t["probes"].values()]
        lines.append(row(t["name"], f"{sum(s['cpu_ns'] for s in stats)/1e9:.3f}",
                         sum(s["inside"] for s in stats), sum(s["ambiguous"] for s in stats),
                         *(ms(max(s[k] for s in stats)) for k in ("p99_span_ns", "max_late_ns", "max_gap_ns"))))
    if any(t["stalls"] for t in sampled):
        lines += table("轮次 消息ID Redis完成 服务端执行 帧分类 有效帧 发送峰值字节 接收峰值字节")
        for t in sampled:
            for s in t["stalls"]:
                obs = s.get("observer") or {}
                lines.append(row(t["name"], s["id"], ms(s["finish_ns"]), ms(s["execute_ns"]),
                                 s["quality"], obs.get("inside"), obs.get("tx"), obs.get("rx")))
    return lines


def comparisons(data):
    lines = ["", "### 正式试验", "",
             "各行使用相同配置的前窗、末窗任务 p99。净差为停机组前后差减常在线组前后差。"
             "首周期与后五周期属于同一进程。复现要求独立进程对满足同一配置、组别及越线条件。"]
    lines += table("常在线 停机 配置 首周期净差 后五净差 全部净差 复查触发项")
    for pair in data["checks"]["pairs"]:
        for arm in arms:
            changes = pair["net_us"][arm]
            lines.append(row(pair["control"], pair["outage"], arm,
                             *(delta(changes[k]) for k in ("first", "later", "all")),
                             "、".join(v for v in pair["alerts"] if v.startswith(arm+"/")) or "无"))
    lines += ["", "三对中至少两对命中同一条件的项为"+("、".join(data["checks"]["repeated"]) or "无")+"。"]
    lines += table("组 配置 周期 前窗 末窗 差值 相对变化 越线")
    for t in data["trials"]:
        for a in arms:
            case = t["cases"][a]
            for name, item in [*enumerate(case["cycles"], 1), ("后五", case["later"]), ("全部", case["all"])]:
                c = item["change"]
                lines.append(row(t["name"], a, name, f"{c['before']/1000:.3f}", f"{c['after']/1000:.3f}",
                                 delta(c["delta"]), f"{c['delta']*100/c['before']:+.2f}%", "是" if c["exceeded"] else "否"))
    lines += ["", "### 全周期窗口", "",
              "HTTP 和任务延迟依次给出 p50、p95、p99。吞吐按计划秒数计算，包含预期拒绝。"
              "仅前窗和末窗统计每个窗口第 90 至 149 秒内的最慢 1% 任务数。各周期的分项见对应 summary.json。"]
    lines += table("组 配置 窗 HTTP 预期503 HTTP每秒 HTTP延迟 任务延迟 集中数/慢任务数")
    for t in data["trials"]:
        for a in arms:
            w = t["cases"][a]["all"]["windows"]
            for key in ("pre12", "offline" if t["group"] == "outage" else "online", "post4", "post12"):
                x = w[key]
                s = x.get("timing", {}).get("tail")
                values = [" / ".join(f"{x['http_us'][k][p]/1000:.3f}" for p in ("p50", "p95", "p99"))
                          for k in ("all", "job")]
                lines.append(row(t["name"], a, key, x["n"], x["rejected"], f"{x['http_per_s']:.2f}", *values,
                                 f"{s['inside']}/{s['n']}" if s else None))
    lines += ["", "### 资源", "",
              "CPU 秒来自进程时钟滴答。资源列分别为首次采样、末次采样、采样峰值。"
              "堆对象净增按首周期前窗结束至末周期末窗结束计算。连接数仅指应用默认数据库池。"]
    lines += table("组 配置 CPU秒 RSS（KiB） 堆字节 协程 描述符 连接峰值 堆对象净增")
    for t in data["trials"]:
        for a in arms:
            s = t["resources"][a]
            lines.append(row(t["name"], a, f"{sum(s['ticks'].values())/data['hardware']['clock_ticks']:.2f}",
                             *(" / ".join(str(s[p][k]) for p in ("first", "last", "peak"))
                               for k in ("rss_kib", "heap_bytes", "goroutines", "fds")),
                             s["peak_open"], s["growth"]))
    return lines


def render():
    lines = ["# M49 · 双版本复算", "",
             "按[原始预案](protocol.md)和[观测复核预案](recheck.md)分开统计。时间默认以毫秒计。"
             "校准阶段只比较观测方式。独立采样覆盖以 Redis 完成超过 20 ms 的调用为分母，"
             "不含 A 和 B。零样本记未知，缺测保留空值。单个有效样本不表明覆盖率稳定。"]
    dates = []
    for v in VERSIONS:
        base = ROOT/"evidence"/v
        first, current = [json.loads(p.read_text()) for p in (base/"initial/summary.json", base/"summary.json")]
        check(first["mode"] == "initial" and first["interference"] and
              current["mode"] == ("calibration" if current["interference"] else "full"), "trial mode")
        check(first["go"] == current["go"] == v and first["build"] == current["build"]
              and first["hardware"] == current["hardware"], "configuration drift")
        for label, d in (("首轮", first), ("复测", current)):
            dates.extend((datetime.fromisoformat(t["started"]), datetime.fromisoformat(t["finished"]))
                         for t in d["calibrations"]+d["trials"])
            lines += ["", f"## {v} · {label}", "", "观测开销越线，暂停该设置的正式采集。"
                      if d["interference"] else "观测开销未越线。", "", *prior["calibration"](d),
                      "", "### 独立采样", *observe(d)]
            if d["trials"]:
                lines += comparisons(d)
    dates.sort()
    check(all(a[1] < b[0] for a, b in zip(dates, dates[1:])), "concurrent trials")
    return "\n".join(lines)+"\n"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true")
    target = ROOT/"results.md"
    expected = render()
    if parser.parse_args().write:
        target.write_text(expected)
    check(target.read_text() == expected, "changed table")
    print("M49 calibration, coverage, comparison and resource tables verified")
