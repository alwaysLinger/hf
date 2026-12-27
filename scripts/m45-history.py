"""Re-rank M44 job latency after removing same-ID spans. No services required."""
import argparse
from collections import Counter, defaultdict
import csv
from hashlib import sha256
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
OUTPUT = ROOT / "plans/m45/history.md"
PINS = {
    "go1.27.0": "dba5b0049adc8d1518ad0054f8f2d122e993c74f425913029ea15ae6559cc11d",
    "go1.26.12": "2abcda1450c0fd182673f8eed586ff0d38502ebe0d2db5742c8ab41fc0b049e5",
}
PHASES = ("pre12", "post12")
SQL = ("until_begin_ns", "begin_ns", "body_ns", "commit_ns")


def check(ok, message):
    if not ok:
        raise ValueError("M45 history: " + message)


def load(version, cycle):
    folder = ROOT / "plans/m44/evidence" / version
    raw = (folder / "summary.json").read_bytes()
    check(sha256(raw).hexdigest() == PINS[version], "summary digest " + version)
    summary = json.loads(raw)

    def read(name):
        path = folder / name
        check(sha256(path.read_bytes()).hexdigest() == summary["sha256"][name], "digest " + str(path))
        with path.open(newline="") as f:
            yield from csv.DictReader(f, strict=True)

    batches, samples, detail = {}, defaultdict(list), {}
    for b in read("bursts.csv"):
        if int(b["cycle"]) == cycle and b["window"] in PHASES:
            trial = f"c{cycle}-{b['arm']}-{b['profile']}"
            batches[trial, b["window"], int(b["tick"])] = {
                k: int(v) for k, v in b.items() if k not in ("window", "arm")}
    for row in read("latency.csv"):
        trial, phase = row["trial"], row["window"]
        if not trial.startswith(f"c{cycle}-") or phase not in PHASES:
            continue
        r = {k: int(v) for k, v in row.items() if k not in ("trial", "window", "mode")}
        r["id"] = f"{trial}-{phase}-{r['tick']:06d}-{r['worker']:02d}"
        r["job"] = r["job_us"]*1000
        r["other"] = r["inbox_ns"] - sum(r[k] for k in SQL)
        check(r["job_code"] == 200 and r["other"] >= 0 and r["prepares"] == 4, "SQL spans")
        r["position"] = batches[trial, phase, r["tick"]]["position"]
        samples[trial, phase].append(r)
        if trial == "c3-detail-0":
            detail[r["id"]] = r
    if detail:
        for row in read("timeline.csv"):
            if row["id"] in detail:
                r = detail.pop(row["id"])
                r["finish"] = int(row["finish_end_ns"]) - int(row["finish_start_ns"])
                check(0 < r["finish"] < r["job"] - r["inbox_ns"], "finish span")
        check(not detail, "missing finish")
    alerts = [x for x in summary["cycles"] if x["cycle"] == cycle and x["exceeded"]]
    check(len(batches) == 1080 and len(samples) == 8 and
          all(len(group) == 1620 for group in samples.values()), "incomplete cycle")
    return alerts, samples, batches


def rank(rows, *deduct):
    # Use nanoseconds throughout, including when removing driver timings.
    values = sorted(((r["job"] - sum(r[k] for k in deduct), r["id"]) for r in rows), reverse=True)
    check(values[-1][0] > 0, "nonpositive residual")
    return values[:len(values)//100+1]


def p99(rows, *deduct):
    return rank(rows, *deduct)[-1][0]


def line(*values):
    return "| " + " | ".join(map(str, values)) + " |"


def replay(version, cycle, sql, order, peers):
    alerts, samples, batches = load(version, cycle)
    for alert in alerts:
        arm, cap = alert["arm"], alert["cap"]
        trial = f"c{cycle}-{arm}-{cap}"
        pre, post = (samples[trial, phase] for phase in PHASES)
        top = []
        for rows, side, expected in ((pre, "pre", "before"), (post, "post", "after")):
            slow = sorted(rows, key=lambda r: (r["job"], r["tick"], r["worker"]), reverse=True)[:17]
            check(p99(rows) == alert[expected]*1000 and
                  [r["id"] for r in slow] == alert[side]["ids"], "p99 or tail selection " + trial)
            top.append(slow)
        check(alert["group"] == "outage" and alert["delta"] > 20_000 and
              alert["delta"]*5 > alert["before"], "unexpected alert")
        ticks = Counter(r["tick"] for r in top[1])
        focus = min(ticks, key=lambda t: (-ticks[t], t))
        check(focus == alert["post"]["focus"]["tick"], "different focus")
        if cycle == 5:
            def mean_delta(key):
                change = sum(r[key] for r in top[1]) - sum(r[key] for r in top[0])
                delta = change / (len(top[0]) * 1e6)
                return f"{delta:+.3f}" if round(delta, 3) else "≈0"

            def rerank(*keys):
                return f"{(p99(post, *keys) - p99(pre, *keys))/1e6:+.3f}"

            sql.append(line(arm, cap, *(mean_delta(k) for k in (*SQL, "other")), rerank("body_ns"),
                            rerank("commit_ns"), rerank("inbox_ns", "wait_ns")))
        else:
            check(trial == "c3-detail-0" and focus == 151, "different Redis case")
            for rows in (pre, post):
                high = [r for r in rows if r["finish"] > 100_000_000]
                check(all(r["tick"] == 151 for r in high) and len(high) == (0 if rows is pre else 10),
                      "long finish calls")
        splits = [[r for r in rows if r["position"] == pos] for pos in (0, 1) for rows in (pre, post)]
        check(sorted(map(len, splits)) == [804, 804, 816, 816], "unbalanced dispatch")
        order.append(line(trial, *(f"{p99(group)/1e6:.3f}" for group in splits),
                          sum(r["position"] == 0 for r in top[1])))
        chosen = [("post12", focus)]
        if trial == "c5-plain-0":
            check(alert["pre"]["focus"]["tick"] == 91, "different pre-window focus")
            chosen.insert(0, ("pre12", 91))
        for phase, tick in chosen:
            pair = []
            for name in ("plain", "detail"):
                other = f"c{cycle}-{name}-{cap}"
                group = [r for r in samples[other, phase] if r["tick"] == tick]
                b = batches[other, phase, tick]
                check(len(group) == 12 and not b["throttled_us"], "host counters")
                pair.append((b["position"], b["start_ms"], b["end_ms"], line(
                    cycle, "前" if phase == "pre12" else "末", tick, cap, name,
                    "先" if b["position"] == 0 else "后", f"{max(r['job'] for r in group)/1e6:.3f}",
                    b["pool_waits"], f"{b['pool_ns']/1e6:.3f}", f"{b['bin_max_ps']/1e9:.3f}",
                    f"{b['redo_max_ps']/1e9:.3f}", b["busy_ms"], f"{b['cpu_us']/1000:.3f}")))
            first, last = sorted(pair)
            check((first[0], last[0]) == (0, 1) and first[2] <= last[1], "batch order")
            peers.extend([first[3], last[3]])
    return samples


def render():
    sql, order, peers = [], [], []
    c5 = replay("go1.27.0", 5, sql, order, peers)
    c3 = replay("go1.26.12", 3, sql, order, peers)
    check((len(sql), len(order), len(peers)) == (4, 5, 12), "alert counts")
    redis = []
    for phase in PHASES:
        rows = c3["c3-detail-0", phase]
        slow = {mid for _, mid in rank(rows)}
        residual = rank(rows, "finish")
        redis.append(line("前" if phase == "pre12" else "末", f"{p99(rows)/1e6:.3f}",
                          f"{residual[-1][0]/1e6:.3f}", sum(mid in slow for _, mid in residual),
                          f"`{residual[-1][1]}`"))
    examples = []
    for r in c5["c5-plain-8", "post12"]:
        if r["tick"] == 224:
            examples.append(line(f"`{r['id']}`", r["slot"], *(f"{r[k]/1e6:.3f}" for k in
                                 ("job", "wait_ns", *SQL))))
    return """# M44 的慢请求落在哪些阶段

[固定提交 339ebe8](https://github.com/hyperf/hyperf-go/commit/339ebe819019cee9c9be518d11b87c1e6236a6e0) · [Go 1.27.0 原始记录](../m44/evidence/go1.27.0/) · [Go 1.26.12 原始记录](../m44/evidence/go1.26.12/) · [复算脚本](../../scripts/m45-history.py)

**两个历史异常需要不同的验证。** Go 1.27.0 第 5 轮即使逐笔扣去整个收件事务和分区等待，四组剩余耗时的 p99 仍上升 27.273 至 41.301 ms。Go 1.26.12 第 3 轮默认池 detail 逐笔扣去完成命令后，p99 增量从 62.771 降到 14.407 ms。扣除只是对既有时间线做算术检查，无法预测改动实现后的排队或吞吐量。

## Go 1.27.0 第 5 轮的收件事务

耗时均为 ms。差值按原始精度计算后舍入。池 0 使用默认配置，池 8 最多打开和保留 8 个连接。plain 保留原有计时，detail 还采集命令和协程轨迹。每组前、末窗各 1,620 笔。前五个计时列按各窗最慢的 17 条任务取均值，给出末窗减前窗。同耗时按秒数、线程号降序。最后三列各自对每一笔任务扣除指定区间，在每窗全体样本中重新取 p99 后求差，三个结果不能相加。

| 进程 | 池 | Begin 前 | Begin | 事务体 | 提交 | 收件其余 | 扣事务体 | 扣提交 | 扣收件和分区等待 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
""" + "\n".join(sql) + """

按[驱动计时点](../../src/fixtures/m43/instrument.patch)和[收件逻辑](../../src/queue/outbox/inbox.go)，Begin 前从收件回调计时起点到进入驱动 BeginTx，包含编码、取连接等。事务体从驱动开启事务返回到驱动提交前，含收件行读写、业务写入与参数预处理。收件其余由同笔收件总时长减去上述四段得到。

### 同一慢批的 12 条消息

plain 池 8 末窗第 224 秒的全部 12 笔都进入最慢 17 笔。ID 末尾 01、09 的 Begin 前各超过 180 ms，06、10 在分区等待中各花了 220 ms 以上，00 的提交超过 170 ms。另有 7 笔事务体超过 180 ms。即使在同一批内，长耗时也出现在不同阶段。

| ID | 分区 | 任务 | 分区等待 | Begin 前 | Begin | 事务体 | 提交 |
| --- | --- | --- | --- | --- | --- | --- | --- |
""" + "\n".join(examples) + """

## Go 1.26.12 第 3 轮的完成调用

默认池 detail 每窗有 1,620 笔任务。前窗没有超过 100 ms 的 `finish`，末窗有 10 笔，全部来自第 151 秒。按 ID 连接 `timeline.csv` 与 `latency.csv`，仅扣除各自完成调用的实测时长。末窗重排后原慢请求中只有 7 笔仍排入最慢 17 笔。100 ms 仅用于描述这批样本。

| 窗 | 任务 p99 | 扣完成调用后 p99 | 两次最慢 17 笔的交集 | 重排后的 p99 ID |
| --- | --- | --- | --- | --- |
""" + "\n".join(redis) + """

## 批次的先后顺序

按每秒两个进程的实际先后顺序拆开。每个子组有 804 或 816 笔，最近秩 p99 均为降序第 9 笔。末列按原始完整窗口最慢的 17 笔计数。第 5 轮默认池 plain 前窗第 91 秒有 7 笔提交超过 250 ms，该批 12 笔任务都超过 280 ms。先发组的第 9 笔落在这批中，合并两种顺序后的第 17 笔落在别的批次。这解释了慢请求提交均值大幅下降与整体 p99 上升可以同时出现。

| 轮次、进程、池 | 先发前窗 | 先发末窗 | 后发前窗 | 后发末窗 | 末窗慢请求中先发笔数 |
| --- | --- | --- | --- | --- | --- |
""" + "\n".join(order) + """

### 两个进程逐批配对

每组取末窗最慢 17 笔入选最多的一秒，并列取最早。另列第 5 轮默认池 plain 前窗入选最多的第 91 秒。各秒按先发、后发顺序列出两批，每批 12 笔。连接等待为进程相应池的累计值，可能并发重叠。binlog 和 redo 为 MySQL 单次最长同步时间。磁盘忙来自虚拟磁盘计数，CPU 来自整个 cgroup 的累计用时。这 12 批均未记录 cgroup 限流。各项按[采样边界](../../scripts/m43-run.py)独立取差，共享计数不能分摊给单条消息。

| 轮 | 窗 | 秒 | 池 | 进程 | 顺序 | 最慢任务 | 等连接次数 | 累计等连接 | binlog | redo | 磁盘忙 | CPU |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
""" + "\n".join(peers) + """

第 5 轮第 224 秒，先发批与后发批都等了 4 次连接，但等待累计值相差超过 350 ms。第 262 秒两批各有任务超过 210 ms。第 3 轮第 151 秒后发的 plain 批最慢任务只有 42.347 ms。两批按计划相隔半秒，实际执行互不重叠。配对只表明相邻时段的差异，不能用后一批的状态还原前一批，也不能据此断定 Redis 重启、网络或主机导致回退。

在仓库根目录执行 `python3 -B scripts/m45-history.py`，先验证两份 M44 摘要的固定 SHA-256 与所用 CSV 的摘要，再逐字节比对本页。传入 `--write` 可重建本页。本页只复算历史样本，不计为 M45 实测。
"""


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true")
    args = parser.parse_args()
    data = render().encode()
    if args.write:
        OUTPUT.write_bytes(data)
    check(OUTPUT.read_bytes() == data, "history.md differs from recomputation")
    print("M45 history: four Go 1.27.0 SQL comparisons, Go 1.26.12 finish and six batch pairs verified")
