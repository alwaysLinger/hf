"""Recheck M43 single-cycle p99 alerts, including cross-partition clustering."""
import argparse
from collections import Counter, defaultdict
import csv
from hashlib import sha256
import json
from pathlib import Path
from typing import NamedTuple

ROOT = Path(__file__).resolve().parents[1]
OUTPUT = ROOT / "plans/m44/history.md"
# Pinned M43 summaries include the original per-request CSV digests.
PINS = {
    "1.26.12": "de032d348064f9d4c512986094867b25247a6fdd81ee3688a753c0e2a4c41ec8",
    "1.27.0": "22650fb97d3a7a69692ab2599d7222880b226612f6a3b92e60ca0151fefac0e5",
}


class Sample(NamedTuple):
    job_us: int
    tick: int
    worker: int
    slot: int
    rest_ns: int


def check(ok, message):
    if not ok:
        raise ValueError("M44 history: " + message)


def load(version):
    folder = ROOT / "plans/m43/evidence" / ("go" + version)
    raw = (folder / "summary.json").read_bytes()
    check(sha256(raw).hexdigest() == PINS[version], "summary changed")
    summary = json.loads(raw)
    path = folder / "latency.csv"
    check(sha256(path.read_bytes()).hexdigest() == summary["sha256"][path.name], "requests changed")
    samples = defaultdict(list)
    outages = set()
    with path.open(newline="") as stream:
        for row in csv.DictReader(stream):
            cycle, arm, pool = row["trial"].split("-")
            cycle, pool = int(cycle[1:]), int(pool)
            phase = row["window"]
            if arm != "new":
                continue
            if phase == "offline":
                outages.add(cycle)
            if phase not in ("pre12", "post12"):
                continue
            job = int(row["job_us"])
            rest = job * 1000 - sum(int(row[k + "_ns"]) for k in ("wait", "inbox", "ack"))
            check(row["job_code"] == "200" and rest >= 0, "invalid job")
            samples[cycle, pool, phase].append(Sample(job, int(row["tick"]), int(row["worker"]),
                                                     int(row["slot"]), rest))
    check(len(outages) == 3 and len(samples) == 24, "incomplete schedule")
    return samples, outages, summary


def exceeds(before, after):
    return after - before > 20_000 and (after - before) * 5 > before


def review(version, table, examples):
    samples, outages, summary = load(version)
    alerts = []
    for cycle in range(6):
        for pool in (0, 8):
            windows = [samples[cycle, pool, phase] for phase in ("pre12", "post12")]
            ticks = range((cycle + pool // 8) % 2, 270, 2)
            for rows in windows:
                check([(r.tick, r.worker) for r in rows] == [(t, w) for t in ticks for w in range(12)],
                      "unmatched batches")
                # M43 breaks ties in descending tick and worker order.
                rows.sort(reverse=True)
            pre, post = windows
            a, b = (rows[len(rows) // 100].job_us for rows in windows)
            saved = summary["cycles"][str(cycle)]["latency"][f"new/{pool}"]
            check((a, b) == (saved["before"], saved["after"]), "p99 mismatch")
            if not exceeds(a, b):
                continue

            means = [sum(r.rest_ns for r in rows[:17]) // 17 for rows in windows]
            tail = post[:17]
            counts = Counter(r.tick for r in tail)
            tick = min(counts, key=lambda t: (-counts[t], t))
            # Include all 12 requests in the burst, even those below job p99.
            batch = [r for r in post if r.tick == tick]
            limit = sorted((r.rest_ns for r in pre), reverse=True)[16]
            high = {r.slot for r in batch if r.rest_ns > limit}
            slots = {r.slot for r in batch}
            # Both 1,620 and 1,608 samples have descending p99 rank 17.
            sensitivity = {}
            for t in ticks:
                left, right = ([r.job_us for r in rows if r.tick != t][16] for rows in windows)
                sensitivity[t] = right - left, exceeds(left, right)
            clear = sum(not flag for _, flag in sensitivity.values())

            group = "故障" if cycle in outages else "常在线"
            table.append(f"| {version} | {group} | {cycle} | {pool} | {(b-a)/1000:+.3f} | "
                         f"{means[0]/1e6:.3f} → {means[1]/1e6:.3f} | {tick} | {counts[tick]} | "
                         f"{len(high)} / {len(slots)} | {sensitivity[tick][0]/1000:+.3f} | {clear} |")
            if cycle in outages:
                alerts.append([cycle, pool])
                check(means == [saved[k + "_detail"]["mean_ns"]["rest"] for k in ("before", "after")],
                      "tail mean mismatch")
                peak = max((r for r in tail if r.tick == tick), key=lambda r: r.rest_ns)
                mid = f"c{cycle}-new-{pool}-post12-{tick:06d}-{peak.worker:02d}"
                examples.append(f"| {version} | `{mid}` | {peak.slot} | {peak.job_us/1000:.3f} | "
                                f"{peak.rest_ns/1e6:.3f} | {limit/1e6:.3f} |")
    check(alerts == summary["alerts"], "different outage alerts")


def render():
    table, examples = [], []
    for version in PINS:
        review(version, table, examples)
    check(len(table) == 8 and len(examples) == 4, "unexpected number of alerts")
    return """# M43 单轮异常的批次与分区

[原判据](../m43/protocol.md) · [Go 1.26.12 逐笔记录](../m43/evidence/go1.26.12/latency.csv) · [Go 1.27.0 逐笔记录](../m43/evidence/go1.27.0/latency.csv) · [复算脚本](../../scripts/m44-history.py)

**四个故障异常中，两个对单批样本敏感。** Go 1.27.0 第 1 轮默认池末窗第 195 秒的 12 笔任务全部进入最慢 17 笔，涉及 10 个分区。从前窗和末窗各去掉该秒后，p99 增量从 32.706 ms 缩到 7.963 ms。Go 1.26.12 第 0 轮去掉第 132 秒后差值转负。第 4 轮两个池即使逐一去掉任意一对批次，仍然越线。

## 单轮越线与同批分区

仅复算 [M43 交付提交](https://github.com/hyperf/hyperf-go/commit/fb22606a9d00a9f6f50f6f23e05e1d0c37bd5803) 的新驱动。每版 6 轮，每轮分默认池（0）和 8 连接池（8）。比较 12 并发的前窗和末窗，每窗每池 135 批、1,620 笔，p99 按耗时降序取第 17 笔。下表列出 24 项比较中增量同时超过 20% 和 20 ms 的 8 项。常在线组沿用相同条件作对照。耗时单位为 ms。

- 每窗独立选择总耗时最长的 17 笔，同耗时按秒数、线程号降序。逐笔余项等于客户端任务耗时减分区等待、Inbox 全程及 ACK 往返。余项均值按这 17 笔计算，与 p99 的名次差分开看。
- 找出末窗中入选笔数最多的一批，若并列则取最早的一批，秒数从 0 开始。检查该批全部 12 笔，按 CSV 的 `slot` 去重。分子为至少有一笔余项严格超过前窗全部 1,620 笔余项 p99 的分区数，分母为该批实际占用的分区数。
- 依次从前窗和末窗各去掉同一秒的整批，各剩 1,608 笔，重排后仍取第 17 笔。倒数第二列只去掉选中批，末列统计 135 种删法中不再越线的次数。此检验说明结果对样本的敏感性，验收仍使用全部批次。

| Go | 组别 | 轮 | 池 | p99 差 | 前窗 → 末窗余项均值 | 选中秒 | 入选笔数 | 超线分区 / 占用分区 | 去掉该秒的 p99 差 | 不再越线次数 |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
""" + "\n".join(table) + """

## 按消息复查

每个故障异常取选中批入选任务里余项最大的一笔。ID 由[请求脚本](../../scripts/m41-run.py)按 `trial-window-六位秒数-两位线程号` 生成。分区列保留 [M42 夹具](../../src/fixtures/m42/entry.go.tmpl)使用的 16 至 31 号通道。

| Go | 消息 ID | 分区 | 任务耗时 | 余项 | 前窗余项 p99 |
| --- | --- | ---: | ---: | ---: | ---: |
""" + "\n".join(examples) + """

四个故障异常各自选中批都出现了跨分区的高余项，常在线组也有同类现象。只看某个分区锁的等待无法解释这些数值。同批仅表示一起发起这轮混合负载，各线程先依次访问 echo、db 和 cache，进入 job 的时刻可能不同。旧记录没有各条消息的发布、租约、读取、清理、HTTP 和调度时间线，无法追溯具体慢调用，也不能据此认定 Redis 重启造成回退。

在仓库根目录执行 `python3 -B scripts/m44-history.py`，按摘要校验和核对两份逐笔文件，复算后与本页逐字节比较。加 `--write` 可重建本页。历史记录不计入新实测。
"""


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true", help="regenerate history.md")
    args = parser.parse_args()
    data = render().encode()
    if args.write:
        OUTPUT.write_bytes(data)
    check(OUTPUT.read_bytes() == data, "history.md differs from recomputation")
    print("M44 history: 24 paired windows, 4 outage alerts and 4 control comparisons above threshold")
