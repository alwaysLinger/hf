"""Replay the M45 connection measurements by message ID without changing the original verdict."""
import argparse
from collections import Counter, defaultdict
import csv
from hashlib import sha256
import json
from pathlib import Path

PLANS = Path(__file__).resolve().parents[1] / "plans"
PIN = {
    "go1.26.12": "94adc77589d18a87f272ed34b3c6d8016233d2feb0bf3fc497ac1a6429c5a227",
    "go1.27.0": "8d9547a6565bc1ab65808d1d51369b8e5e5e1cc2fb8e30bda21493a7a6748b50",
}
PHASES = ("pre12", "post12")
GROUPS = {"outage": "停机", "control": "在线"}


def check(ok, reason):
    if not ok:
        raise ValueError("M46 history: " + reason)


def checked(path, digest):
    data = path.read_bytes()
    check(sha256(data).hexdigest() == digest, f"changed input {path}")
    return data


def trial(folder, number):
    events, seen = {}, set()
    with (folder / "events.csv").open(newline="") as stream:
        for row in csv.DictReader(stream, strict=True):
            mid = row["id"]
            check(mid not in events and row["count"] == "1", "duplicate completion " + mid)
            events[mid] = int(row["connect_ns"]), int(row["reset_ns"])
    groups = defaultdict(list)
    counts = Counter()
    with (folder / "latency.csv").open(newline="") as stream:
        for row in csv.DictReader(stream, strict=True):
            cycle, arm, pool = row["trial"].split("-")
            phase, cap = row["window"], int(pool)
            tick, worker = int(row["tick"]), int(row["worker"])
            mid = f"{row['trial']}-{phase}-{tick:06d}-{worker:02d}"
            check(cycle == f"c{number}" and mid not in seen, "duplicate or misplaced ID " + mid)
            seen.add(mid)
            if phase == "offline":
                check(row["job_code"] == "503" and mid not in events, "unexpected completion " + mid)
                continue
            check(row["job_code"] == "200" and mid in events, "missing completion " + mid)
            connect, reset = events.pop(mid)
            elapsed = int(row["job_us"]) * 1000
            check(min(connect, reset) == 0 and 0 < connect + reset <= int(row["until_begin_ns"]) < elapsed,
                  "invalid connection measurement " + mid)
            counts[cap, connect > 0] += 1
            if phase in PHASES:
                groups[arm, cap, phase].append((elapsed, connect, mid))
    check(not events and len(seen) == 13632, "unmatched ID or wrong trial size")
    return groups, counts


def window(rows, n, expected):
    check(n in (1620, 4860) and len(rows) == n, "wrong comparison size")
    # Descending order. Fixed-width IDs break ties by cycle, tick and worker.
    rank = n // 100
    raw = sorted(rows, key=lambda r: (r[0], r[2]), reverse=True)
    adjusted = sorted((t - c for t, c, _ in rows), reverse=True)
    check(raw[rank][0] == expected * 1000, "M45 p99 mismatch")
    return (sum(c > 0 for _, c, _ in rows), sum(c > 0 for _, c, _ in raw[:rank+1]), adjusted[rank])


def comparison(version, group, case, groups):
    a, b = [window(groups[case["arm"], case["cap"], phase], case["n"], case[key])
            for phase, key in zip(PHASES, ("before", "after"), strict=True)]
    delta = b[2] - a[2]
    return (f'| {version[2:]} | {group} | {case["arm"]} | {a[0]} / {b[0]} | {a[1]} / {b[1]} | '
            f'{(case["after"]-case["before"])/1000:+.3f} | {a[2]/1e6:.3f} | {b[2]/1e6:.3f} | '
            f'{delta/1e6:+.3f} | {100*delta/a[2]:+.2f}% |')


def replay(version):
    folder = PLANS / "m45/evidence" / version
    data = json.loads(checked(folder / "summary.json", PIN[version]))
    check(data["go"] == version and data["mode"] == "full" and len(data["sha256"]) == 69, "input scope")
    for name, digest in data["sha256"].items():
        checked(folder / name, digest)
    totals = Counter()
    pooled = {key: defaultdict(list) for key in GROUPS}
    merged, alerts = [], []
    for item in data["trials"]:
        n, group = item["number"], item["group"]
        groups, counts = trial(folder / f"r{n}", n)
        totals.update(counts)
        for key, rows in groups.items():
            pooled[group][key].extend(rows)
        for case in item["cases"]:
            line = comparison(version, f"{GROUPS[group]} {n}", case, groups)
            if case["cap"] == 0 and case["exceeded"]:
                alerts.append(line)
    for case in data["combined"]:
        group = case["group"]
        line = comparison(version, GROUPS[group], case, pooled[group])
        if case["cap"] == 0:
            merged.append(line)
    check(totals[8, False] == 40608 and totals[8, True] == 0 and totals.total() == 81216 and
          totals[0, True] == data["total"]["connected"], "unexpected callback counts")
    return merged, alerts


def render():
    merged, alerts = [], []
    for version in PIN:
        a, b = replay(version)
        merged.extend(a)
        alerts.extend(b)
    header = ("| Go | 组 | 进程 | 建连笔数 | 慢请求中建连笔数 | 原增量 | 扣后前窗 | 扣后末窗 | 扣后增量 | 扣后增幅 |\n"
              "| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
    pool_table = header + "\n".join(merged)
    trial_table = header + "\n".join(alerts)
    return f"""# M45 的默认池建连对任务 p99 的影响

[原判定](../m45/README.md) · [Go 1.26.12](../m45/evidence/go1.26.12/) · [Go 1.27.0](../m45/evidence/go1.27.0/) · [复算脚本](../../scripts/m46-history.py)

**建连只能解释部分差异。** Go 1.26.12 停机组默认池 detail 的 p99 从 193.536 升至 220.516 ms。每条任务扣去自身建连耗时再重排，增量从 26.980 降至 11.519 ms，增幅为 6.08%。第 0 轮单独复算仍增加 86.088 ms，常在线的三轮合并也仍增加 25.610 ms。

## 三轮合并

每个配置在前窗和末窗各有 4,860 笔。按客户端任务总时长降序取第 49 笔为 p99。慢请求为同一排序的前 49 笔。两列笔数均按前窗 / 末窗列出。耗时单位为 ms，增量为末窗减前窗，按原始精度计算后舍入。

{pool_table}

## 原始单轮越线的默认池

每侧 1,620 笔，降序取第 17 笔，慢请求取前 17 笔。组名后的数字为原始轮号。Go 1.27.0 停机第 1 轮 detail 扣除后增幅降到 16.90%。有些轮次扣除后增幅上升，前后两窗的排名都会变化。

{trial_table}

## 复算范围

- 以[固定的 M45 提交](https://github.com/hyperf/hyperf-go/commit/64343d42ab6d39fda28ddfbb2ad718ade1e48906)为来源。在仓库根目录执行 `python3 -B scripts/m46-history.py`，逐字节核对本页。加 `--write` 重建。脚本固定两个摘要的 SHA-256，逐一验证每版 69 个输入文件的散列，再按 ID 核对 12 轮的成功、拒绝和完成记录。
- 取 `latency.csv` 的 `job_us × 1000`，减去同一 ID 在 `events.csv` 的 `connect_ns`。只比较 `pre12` 与 `post12`。同耗时按轮号、秒数和线程号降序排列。所有池的原始分位数均与 M45 摘要核对。
- 建连笔数指[驱动建连回调](../../src/fixtures/m45/observe.patch)在当前请求记录正耗时的笔数。两版各有 40,608 笔成功任务经过 8/8 池，均仅记录会话重置，扣减对其排名无影响。观测不涵盖应用启动及其他请求的建连。批次等池内连接的时间不能按笔分摊。
- 扣减只用于检查历史排名的敏感性。调整池配置后，排队、并发及吞吐都可能改变。M45 没有建连内部分段，须另做实测。上表保留 M45 原判定，不计入 M46 的新负载。
"""


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true")
    args = parser.parse_args()
    result = render().encode("utf-8")
    output = PLANS / "m46/history.md"
    if args.write:
        output.write_bytes(result)
    check(output.read_bytes() == result, "stale history table")
    print("M46 history: 12 M45 trials, connection callbacks and pooled p99 verified")
