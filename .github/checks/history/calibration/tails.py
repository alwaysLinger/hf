"""Post-collection M53 calibration diagnostics. Read only. No pairing/diagnostic data.

python3 -B m53-tail.py FORMAL_DIRECTORY [FORMAL_DIRECTORY ...] [--json]
Each directory must contain raw/ and summary.json. Optional JSON includes
the actual tail IDs and their batch counters. No service is started.
"""
import argparse
from collections import Counter, defaultdict
import json
from pathlib import Path

import m53_session as s
from m53_session import check, replay

Q = replay.old["quantiles"]
P99 = s.gate["p99"]
COMPARE = s.gate["compare"]
MS = 1_000_000
ARMS = replay.ARMS
LIMITS = [
    "只分析正式校准的 k0–k8，所有任务均保留。尾部严格取 job_us > 本组最近秩 p99，同值不计。每版、负载、进程和配置单独计数。",
    "commit 为任务内 MySQL 提交，finish 为 Redis 完成调用，wait 为任务等待。耗时和阈值统计可重叠。finish 只覆盖单个完成调用，不能外推全部 Redis 命令。",
    "批次按试验、进程、窗口和 tick 去重。调度慢样本、GC、CPU 限流、binlog/redo 同步等待只能关联同批，无法精确归属到单个 ID 或特定 goroutine。",
    "迟发为整批实际启动减计划时刻，可能含上一批延迟。A/B/C 均核对慢完成调用与独立 wake 脉冲的时间重叠，缺测或调用钟差超限留空。仅 C 有独立队列帧质量。没有单条 goroutine 的 Runnable 时长或进程内探针锁等待。",
    "观察进程 CPU 按整轮统计，由两个进程共用。binlog/redo 的批次同步与 sync 组额外写入不同。本表不将共现解释为因果，也不改变长测资格。",
]


def host(batches):
    rows = list(batches)
    return dict(n=len(rows), sched_slow_batches=sum(b["slow"] > 0 for b in rows),
                slow_samples=sum(b["slow"] for b in rows), scheduled=sum(b["scheduled"] for b in rows),
                gc_batches=sum(b["gc"] > 0 for b in rows),
                pause_ns=sum(b["pause_ns"] for b in rows),
                throttled_batches=sum(b["throttled_us"] > 0 for b in rows),
                mysql_sync_ge10_batches=sum(max(b["bin_max_ps"], b["redo_max_ps"]) >= 10**10 for b in rows),
                late_ge10_batches=sum(b["late_ms"] >= 10 for b in rows))


def task_stats(rows):
    return dict(n=len(rows),
                commit_ge10=sum(r["commit_ns"] >= 10*MS for r in rows),
                wait_ge10=sum(r["wait_ns"] >= 10*MS for r in rows),
                redis_gt20=sum(r["finish_ns"] > 20*MS for r in rows),
                both=sum(r["commit_ns"] >= 10*MS and r["finish_ns"] > 20*MS for r in rows),
                wake_matched=sum(r["overlapping_wake_ns"] is not None for r in rows),
                quantiles={k: Q(r[k] for r in rows) for k in
                           ("job_us", "commit_ns", "wait_ns", "finish_ns", "server_ns", "connect_ns")} if rows else {})


def extract(trial, run, arm, batches):
    name = trial["name"]
    windows = {w["window"]: w for w in run["windows"]}
    stalls = {r["id"]: r for r in trial["stalls"] if r["arm"] == arm}
    jobs, host_rows = [], {}
    for b in batches:
        key = b["rows"][0]["id"].rsplit("-", 1)[0]
        cycle, process, cap, phase, tick = key.split("-")
        check((cycle, process, cap, tick) == (f"c{windows[phase]['cycle']}", arm, "0", f"{b['tick']:06d}"),
              "wrong burst identity")
        late = b["start_ms"]-windows[phase]["start_ms"]-1000*b["tick"]-500*b["position"]
        check(late >= 0 and key not in host_rows, "invalid burst timing or duplicate")
        host_rows[key] = {k: b[k] for k in ("scheduled", "slow", "gc", "pause_ns", "throttled_us",
                                             "cpu_us", "bin_max_ps", "redo_max_ps", "position")}
        host_rows[key].update(trial=name, late_ms=late)
        for row in b["rows"]:
            parts, mid = row["parts"], row["id"]
            check(mid.rsplit("-", 1)[0] == key, "mixed burst")
            stall = stalls.pop(mid, None)
            check((parts["finish"] > 20*MS) == (stall is not None), "slow ID not reconciled")
            wake = quality = None
            if stall is not None:
                check((stall["phase"], stall["tick"], stall["finish_ns"]) == (phase, b["tick"], parts["finish"]),
                      "wrong slow-call interval")
                if stall["pulse_counts"] is not None:
                    wake = stall["probes"]["wake"]
                if trial["profile"] == "C":
                    quality = stall["quality"]
            jobs.append(dict(id=mid, batch=key, trial=name, job_us=row["job_us"], commit_ns=row["commit_ns"],
                             wait_ns=row["wait_ns"], ack_ns=row["ack_ns"], slot=row["slot"],
                             connect_ns=parts["connect"], inbox_ns=row["inbox_ns"], finish_ns=parts["finish"],
                             server_ns=parts["server"], overlapping_wake_ns=wake, c_frame_quality=quality))
    check(not stalls and len(jobs) == 1408 and len(host_rows) == 128, "trial size or missing slow ID")
    value = P99(r["job_us"] for r in jobs)
    check(value == trial["cases"][arm]["job_us"]["p99"], "trial p99 mismatch")
    obs = trial.get("observer")
    item = dict(name=name, p99_us=value, above_own_p99=sum(r["job_us"] > value for r in jobs),
                observer_cpu_core_percent=100*obs["cpu_ns"]/obs["span_ns"] if obs else None,
                clock_spread_ns=obs["max_clock_ns"] if obs else None)
    return item, jobs, host_rows


def describe(parts, expected):
    jobs = [r for _, rows, _ in parts for r in rows]
    bursts = {k: b for _, _, batch in parts for k, b in batch.items()}
    check(len(parts) == 3 and len({r["id"] for r in jobs}) == 4224 and len(bursts) == 384, "incomplete pool")
    value = P99(r["job_us"] for r in jobs)
    check(value == expected, "pooled p99 mismatch")
    tail = sorted((r for r in jobs if r["job_us"] > value), key=lambda r: (-r["job_us"], r["id"]))
    others = [r for r in jobs if r["job_us"] <= value]
    hits = Counter(r["batch"] for r in tail)
    windows = Counter(r["trial"] for r in tail)
    runs = [dict(item, above_pooled_p99=windows[item["name"]]) for item, _, _ in parts]
    vals = [r["p99_us"] for r in runs]
    inspected = {key: dict(bursts[key], tail_ids=n) for key, n in hits.most_common()}
    return dict(p99_us=value, runs=runs, range_us=max(vals)-min(vals), equal=sum(r["job_us"] == value for r in jobs),
                tail=task_stats(tail), other_tasks=task_stats(others), top3_ids=sum(n for _, n in hits.most_common(3)),
                tail_batches=host(inspected.values()), other_batches=host(v for k, v in bursts.items() if k not in hits),
                tail_records=tail, burst_records=inspected)


def analyze(folder):
    raw = folder/"raw"
    summary = folder/"summary.json"
    check(raw.is_dir() and summary.is_file(), f"missing raw/ or summary.json in {folder}")
    saved = replay.load(summary)
    check(saved["smoke"] is False and saved["go"] in s.STABLE and saved["base"] == s.BASE
          and saved["protocol"] == s.PROTOCOL, "summary metadata mismatch")
    frozen = s.sources()
    build = hardware = None
    groups = defaultdict(list)
    controls = {mode: defaultdict(list) for mode in s.LOADS}
    parts = defaultdict(list)
    for mode, name in s.order(False):
        path = raw/mode/name
        current = s.deployment([path/(a+".json") for a in ARMS], False)
        check(build is None or current == build, "changed application")
        build = current
        run = replay.load(path/"run.json")
        config = {k: run[k] for k in replay.old["CONFIG"]}
        config["redis_version"] = run["windows"][0]["before"]["redis_version"]
        check(hardware is None or config == hardware, "environment drift")
        hardware = config
        local = defaultdict(list)
        trial, hashes = replay.measurement(path, False, build["go"], local, run, frozen, study=s, reader=s.observer)
        check(all(saved["sha256"][k] == h for k, h in hashes.items()), "summary hash mismatch")
        check(set(local) == {(trial["profile"], a) for a in ARMS}, "unexpected control group")
        groups[mode].append(trial)
        for (p, arm), batches in local.items():
            parts[mode, arm, p].append(extract(trial, run, arm, batches))
            controls[mode][p, arm].extend(batches)
    check(saved["go"] == build["go"] and saved["build"] == build and saved["hardware"] == hardware,
          "summary environment mismatch")
    check(saved["groups"] == json.loads(json.dumps(groups, allow_nan=False)), "saved trial mismatch")
    items = {}
    for mode in s.LOADS:
        for arm in ARMS:
            gate = s.gate["evaluate"](groups[mode], controls[mode], arm)
            out = {p: describe(parts[mode, arm, p], gate["p99_us"][p]) for p in "ABC"}
            old = saved["calibration"][mode][arm]
            check(all(old["costs"][p]["job_us"]["p99"] == out[p]["p99_us"] for p in "ABC")
                  and old["blocked"] == gate["blocked"] and old["coverage"] == gate["coverage"],
                  "saved pooled p99 or decision mismatch")
            contrasts = {}
            for k, pooled in gate["changes"].items():
                before, after = (out[p]["runs"] for p in k)
                paired = [COMPARE(a["p99_us"], b["p99_us"]) for a, b in zip(before, after, strict=True)]
                contrasts[k] = dict(pooled=pooled, rounds=paired)
                check(all(old["changes"][k][v] == pooled[v] for v in ("delta", "exceeded")) and
                      [d["delta_us"] for d in old["changes"][k]["directions"]] == [d["delta"] for d in paired],
                      "saved delta mismatch")
            items[mode+"/"+arm] = dict(profiles=out, contrasts_us=contrasts)
    return dict(go=build["go"], base=s.BASE, binary=build["app_sha256"], summary_checked=True,
                groups=items)


def show(result):
    print(result["go"], "summary_checked", result["summary_checked"], "binary", result["binary"])
    print("组 配置 合并p99微秒 单轮p99微秒(轮次/值/超合并线笔数) 波幅微秒 严格超线笔数 commit≥10ms Redis>20ms wait≥10ms 尾部批次 前三批笔数 调度慢样本批次 GC批次 限流批次 MySQL同步≥10ms批次 迟发≥10ms批次")
    for label, data in result["groups"].items():
        for p, g in data["profiles"].items():
            runs = ",".join(f"{x['name']}/{x['p99_us']}/{x['above_pooled_p99']}" for x in g["runs"])
            t, h = g["tail"], g["tail_batches"]
            print(label, p, g["p99_us"], runs, g["range_us"], t["n"], t["commit_ge10"], t["redis_gt20"],
                  t["wait_ge10"], h["n"], g["top3_ids"], h["sched_slow_batches"], h["gc_batches"],
                  h["throttled_batches"], h["mysql_sync_ge10_batches"], h["late_ge10_batches"])
        for k, change in data["contrasts_us"].items():
            d = change["pooled"]
            print(label, k, "合并差微秒", d["delta"], "合并超线", d["exceeded"], "各轮差微秒",
                  [x["delta"] for x in change["rounds"]])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("formal", nargs="+", type=Path, metavar="FORMAL_DIRECTORY")
    parser.add_argument("--json", action="store_true")
    args = parser.parse_args()
    result = [analyze(f) for f in args.formal]
    check(len(set(r["go"] for r in result)) == len(result), "duplicate Go version")
    if args.json:
        print(json.dumps(dict(notes=LIMITS, results=result), ensure_ascii=False, sort_keys=True, indent=2))
    else:
        print(*LIMITS, sep="\n")
        for item in result:
            show(item)
