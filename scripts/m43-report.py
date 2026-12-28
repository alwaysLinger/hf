"""Recompute each arm, ledger and performance decision from the captured inputs."""
import argparse
from collections import defaultdict
import csv
from datetime import datetime
from hashlib import sha256
import json
from pathlib import Path
import re
import runpy

from m41_persistence import validate

ROOT = Path(__file__).resolve().parents[1]
prior = runpy.run_path(str(ROOT/"scripts/m42-report.py"))
quantiles, slot, account = (prior[k] for k in ("quantiles", "slot", "account"))
REQUEST = prior["COLUMNS"] + ["until_begin_ns", "begin_ns", "body_ns", "prepares"]
BURST = ("cycle window tick position arm profile start_ms end_ms events bin_count bin_ps bin_max_ps "
         "redo_count redo_ps redo_max_ps gc pause_ns scheduled slow pool_waits pool_ns idle_closed "
         "cpu_us throttles throttled_us writes sectors write_ms busy_ms flushes flush_ms").split()
ARMS = ("old", "new")
LOCAL = ("tcp", "unix")
LOCAL_PLAN = "90d4f9025316493f6bd8a3d9cf8a1c14baa9f6386afd4d3be9304a4757a2de46"
PINS = {"old": ("9408c9c7b08280c264d7ae1868792359a32c4dd1", "v0.1.0-m41.0", "v9.17.2"),
        "new": ("2b3e2cd19e3fcaab91660e4b943ebb491d72ea48", "v0.1.0-m43.0", "v9.17.3")}
STABLE = ("go1.26.12", "go1.27.0")
PROTOCOL = "d82d995871a7946251c82bbb179454493a2784e34392a34bcfb1b93ad5e13803"


def digest(path):
    return sha256(path.read_bytes()).hexdigest()


def check(ok, detail):
    if not ok:
        raise ValueError("M43: " + detail)


def deployment(folder, smoke, names):
    check(digest(ROOT/"plans/m43/protocol.md") == PROTOCOL, "changed decision criteria")
    # Check both the fixture inputs and the patched files actually compiled.
    check(digest(ROOT/"src/fixtures/m42/entry.go.tmpl") == "5c5c99c61b66e7c98b8357cf5ccc40ba2a61f3c841c33ee9f2142729ba48c111"
          and digest(ROOT/"src/fixtures/m41/measure.go.tmpl") == "238ecf7db7fa9ee2ffad7e304b898a40e278ed05376061a137e37443be8a6b87",
          "original workload changed")
    src = {"entry.go.tmpl": "10fc5f814abb82aff6761e97febbb391cceb7480717bb68ac772495ed1cd2db5",
           "measure.go.tmpl": "ffc51d74f102b65ff3933c312aaeb043beedccf3dca0aaba9aa832a41ecb20e9",
           "partitions.go": digest(ROOT/"src/queue/partitions.go")}
    for name in ("instrument.patch", "probe.go.tmpl"):
        src[name] = digest(ROOT/"src/fixtures/m43"/name)
    if names == LOCAL:
        check(digest(ROOT/"plans/m43/transport/protocol.md") == LOCAL_PLAN, "transport plan changed")
        src.update({"entry.go.tmpl": "fae90d6b5d7a064f6a48a18073824661a9911b24ebac3fbdd8bdad92981a5371",
                    "measure.go.tmpl": "b338154d17260ff890138c99e8021e3fca1a090c27ae8f356a29f38f6101d449",
                    "transport.patch": digest(ROOT/"src/fixtures/m43/transport.patch")})
    builds = {arm: json.loads((folder/(arm+".json")).read_bytes()) for arm in names}
    version = builds[names[-1]]["go"]
    check(version in ((*STABLE, "go1.28rc1") if smoke else STABLE), "unsupported Go")
    for arm, b in builds.items():
        check(b["go"] == version and b["module"] == "github.com/hyperf/hyperf-go" and
              (b["candidate"], b["version"], b["redis"]) == PINS["new" if names == LOCAL else arm] and b["sources"] == src, "wrong build")
        check(set(b["config_sha256"]) == {"config/"+k+".json" for k in ("app", "local", "prod", "production", "test")}
              and all(re.fullmatch("[0-9a-f]{64}", x) for x in [b["app_sha256"], *b["config_sha256"].values()]),
              "configuration inventory")
    a, b = builds.values()
    if names == LOCAL:
        check(a == b, "different transport binaries")
    else:
        check(a["app_sha256"] != b["app_sha256"] and a["config_sha256"] == b["config_sha256"], "deployment mismatch")
    return version


def plan(version, smoke):
    outages = (1, 2, 5) if version == "go1.27.0" else (0, 3, 4)
    for cycle in range(6):
        for stage, duration in (("pre12", 270), ("offline" if cycle in outages else "online", 8),
                                ("post4", 60), ("post12", 270)):
            yield cycle, stage, 4 if smoke else duration, 4 if stage == "post4" else 12
    yield 6, "hot", 4 if smoke else 240, 12


def layout(version, cycle, tick):
    if cycle == 6:
        profiles = [("new", 8), ("new", 9)]
        flip = tick % 2
    else:
        cap = (0, 8)[(tick+cycle) % 2]
        profiles = [(arm, cap) for arm in ARMS]
        flip = (0, 1, 1, 0)[tick % 4] ^ (cycle % 2)
    if flip ^ (version == "go1.27.0"):
        profiles.reverse()
    return profiles


def burst(reader, key, earliest, end):
    row = next(reader, [])
    check(len(row) == len(BURST) and row[:6] == list(map(str, key)), f"burst order {key}")
    b = dict(zip(BURST[6:], map(int, row[6:])))
    check(earliest <= b["start_ms"] <= b["end_ms"] <= end and min(b.values()) >= 0, f"counter or timing {key}")
    check(b["slow"] <= b["scheduled"] and (key[-1] == 0 or b["idle_closed"] == 0) and
          (key[-1] != 0 or b["pool_waits"] == b["pool_ns"] == 0), "scheduler or SQL pool")
    check(b["bin_count"] + b["redo_count"] <= b["events"] < 4096, "MySQL trace overflow")
    for kind in ("bin", "redo"):
        n, total, high = (b[kind+"_"+k] for k in ("count", "ps", "max_ps"))
        check(high <= total <= n*high and (n == 0 or high > 0), "invalid sync wait")
        if key[1] != "offline":
            check(n > 0, f"no {kind} sync {key}")
    return b


def requests(reader, key, b, workers, ids, slots):
    cycle, phase, tick, _, arm, cap = key
    trial = f"c{cycle}-{arm}-{cap}"
    batch = []
    offline = phase == "offline"
    for i in range(workers):
        mid = f"{trial}-{phase}-{tick:06d}-{i:02d}"
        route = "shop-hot" if phase == "hot" and i < 9 else f"shop-{tick//2:06d}-{i:02d}"
        row = next(reader, [])
        check(len(row) == len(REQUEST) and row[:5] == [trial, phase, str(tick), str(i), f"16/{cap}/{route}"],
              f"request {mid}")
        r = dict(zip(REQUEST[5:], map(int, row[5:])))
        times = [r[k+"_us"] for k in prior["HTTP"]]
        check(min(times) > 0 and b["start_ms"] <= r["start_ms"] <= b["end_ms"]-sum(times)//1000,
              f"request timing {mid}")
        check([r[k+"_code"] for k in prior["HTTP"]] == [200, 200]+[503 if offline else 200]*2, f"status {mid}")
        spans = [r[k+"_ns"] for k in ("wait", "inbox", "commit", "ack", "until_begin", "begin", "body")]
        wait, inbox, commit, ack, *sql = spans
        if offline:
            check(r["slot"] == -1 and not any(spans) and r["prepares"] == 0, "unexpected work offline")
        else:
            check(mid not in ids and r["slot"] == slot(route, 16), "duplicate ID or wrong partition")
            check(min(spans) > 0 and sum(sql)+commit <= inbox and wait+inbox+ack < (r["job_us"]+1)*1000,
                  f"invalid spans {mid}")
            check(r["prepares"] == (0 if cap == 9 else 4), "parameter mode")
            ids.add(mid)
            slots.add(r["slot"])
        batch.append(r)
    return batch


def resources(w, previous, calls, committed, idle_limits=None):
    phase, workers, seconds = w["window"], w["workers"], w["seconds"]
    samples = w["samples"]
    check([(s["tick"], s["arm"]) for s in samples] ==
          [(i, a) for i in [*range(0, seconds, 20), seconds] for a in calls], "resource sample schedule")
    for s in samples:
        arm = s["arm"]
        prev = previous.get(arm)
        check(w["start_ms"] + s["tick"]*1000 <= s["at_ms"] <= w["end_ms"] and
              all(isinstance(s[k], int) and s[k] > 0 for k in prior["RESOURCES"]), "resource observation")
        if prev:
            check(all(s[k] >= prev[k] for k in ("at_ms", "user_ticks", "sys_ticks")), "counter drift")
        n = s["tick"]*workers
        factor = 1 if phase != "hot" or arm in LOCAL else (2 if arm == "new" else 0)
        count = calls[arm] + 4*n*factor
        check(s["opened"] == s["closed"] == count and s["active"] == 0 and
              s["jobs"] == s["receipts"] == s["writes"] == committed + (0 if phase == "offline" else 2*n),
              "live scope or ledger")
        check(set(s["pools"]) == {"0", "8", "9"}, "pool inventory")
        for k, p in s["pools"].items():
            cap = min(int(k), 8)
            check(p["MaxOpenConnections"] == cap and p["InUse"] == 0 and
                  0 <= p["OpenConnections"] == p["Idle"] <= (cap or (idle_limits or {}).get(arm, 2)) and
                  (not cap or p["MaxIdleClosed"] == 0), "SQL resource limit")
            if prev:
                check(all(p[field] >= prev["pools"][k][field] for field in prior["COUNTERS"]), "pool counter drift")
        previous[arm] = s


def check_pools(w, arms, names):
    for arm in names:
        series = [s["pools"] for s in w["samples"] if s["arm"] == arm]
        for cap in (0, 8, 9):
            batches = arms.get((w["cycle"], w["window"], arm, cap), ())
            a, b = series[0][str(cap)], series[-1][str(cap)]
            for key, field in (("pool_waits", "WaitCount"), ("pool_ns", "WaitDuration"), ("idle_closed", "MaxIdleClosed")):
                check(sum(bs[key] for bs in batches) == b[field]-a[field], f"unaccounted pool counter {field}")


def batch_stats(batches):
    # Sync waits are server-wide and may overlap. Keep one observation per
    # burst, including background activity. Never assign a wait to an ID.
    out = {"n": len(batches)}
    for k in BURST[9:]:
        values = [b[k] for b in batches]
        out[k] = dict(total=sum(values), positive=sum(v > 0 for v in values), **quantiles(values))
    return out


def stats(batches, phase):
    rows = [r for b in batches for r in b["rows"]]
    out = {"n": len(rows), "batches": len(batches)}
    for kind in prior["HTTP"]:
        out[kind+"_us"] = quantiles(r[kind+"_us"] for r in rows)
    if phase == "offline":
        return out
    for name in REQUEST[15:]:
        out[name] = quantiles(r[name] for r in rows)
    out["prepares_total"] = sum(r["prepares"] for r in rows)
    if phase in ("hot", "post12", "pre12"):
        out["order"] = {i: quantiles(r["job_us"] for b in batches if b["position"] == i for r in b["rows"])
                        for i in (0, 1)}
    return out


def attribution(batches):
    # Tail selected by individual job latency. Compare each corresponding
    # burst once against the remaining bursts to avoid double counting.
    ranked = sorted(((r["job_us"], i, j) for i, b in enumerate(batches) for j, r in enumerate(b["rows"])),
                    reverse=True)
    top = ranked[:(len(ranked)+99)//100]
    indices = {i for _, i, _ in top}
    tail = [batches[i]["rows"][j] for _, i, j in top]
    parts = {k: sum(r[k+"_ns"] for r in tail) for k in ("wait", "until_begin", "begin", "body", "commit", "ack")}
    parts["inbox_rest"] = sum(r["inbox_ns"] for r in tail) - sum(parts[k] for k in ("until_begin", "begin", "body", "commit"))
    parts["rest"] = sum(r["job_us"]*1000 for r in tail) - sum(parts.values())
    out = {"n": len(tail), "mean_ns": {k: v//len(tail) for k, v in parts.items()},
           "tail": batch_stats([b for i, b in enumerate(batches) if i in indices])}
    if len(indices) < len(batches):
        out["other"] = batch_stats([b for i, b in enumerate(batches) if i not in indices])
    return out


def contrast(a, b):
    x = [r["job_us"] for burst in a for r in burst["rows"]]
    y = [r["job_us"] for burst in b for r in burst["rows"]]
    check(len(x) == len(y) > 0, "unmatched comparison")
    before, after = quantiles(x)["p99"], quantiles(y)["p99"]
    diffs = [v-u for u, v in zip(x, y)]
    maxima = [max(r["job_us"] for r in right["rows"])-max(r["job_us"] for r in left["rows"])
              for left, right in zip(a, b, strict=True)]
    paired = {}
    for pos in (0, 1):
        by_position = [d for d, batch in zip(maxima, b) if batch["position"] == pos]
        paired[pos] = dict(n=len(by_position), slower=sum(d > 0 for d in by_position), **quantiles(by_position))
    return dict(n=len(x), before=before, after=after, delta=after-before,
                burst_medians=paired, bursts=len(maxima), slower_bursts=sum(d > 0 for d in maxima),
                median_burst=quantiles(maxima)["p50"],
                slower=sum(d > 0 for d in diffs), median=quantiles(diffs)["p50"])


def exceeds(change, factor):
    # Compare in integer microseconds, without rounding the relative bound.
    return change["delta"] > factor*1000 and 100*change["delta"] > change["before"]*factor


def analyze(windows, arms, smoke):
    samples = {arm: [s for w in windows for s in w["samples"] if s["arm"] == arm] for arm in ARMS}
    out = {"resources": {}, "combined": {}, "cycles": {}, "thresholds": [], "alerts": []}
    for arm in ARMS:
        series = samples[arm]
        out["resources"][arm] = dict(n=len(series), peak={k: max(s[k] for s in series) for k in prior["RESOURCES"]},
                                     gc_growth=[])
    grouped = defaultdict(list)
    def endpoint(w, arm):
        return next(s for s in reversed(w["samples"]) if s["arm"] == arm)

    for cycle in range(6):
        ws = windows[cycle*4:cycle*4+4]
        group = "outage" if ws[1]["window"] == "offline" else "control"
        record = out["cycles"][cycle] = {"group": group, "latency": {}, "resources": {}}
        for arm in ARMS:
            a, b = endpoint(ws[0], arm), endpoint(ws[3], arm)
            delta = b["heap_objects"] - a["heap_objects"]
            if group == "outage":
                out["resources"][arm]["gc_growth"].append(delta)
            record["resources"][arm] = dict(heap_objects_delta=delta, end={k: b[k] for k in prior["RESOURCES"]})
            for cap in (0, 8):
                for w in ws:
                    phase = w["window"]
                    grouped[group, phase, arm, cap].extend(arms[cycle, phase, arm, cap])
                compare = contrast(arms[cycle, "pre12", arm, cap], arms[cycle, "post12", arm, cap])
                record["latency"][f"{arm}/{cap}"] = compare
                if group == "outage" and arm == "new" and exceeds(compare, 20):
                    out["alerts"].append([cycle, cap])
                    compare["before_detail"] = attribution(arms[cycle, "pre12", arm, cap])
                    compare["after_detail"] = attribution(arms[cycle, "post12", arm, cap])
        if cycle == 0:
            start = {arm: endpoint(ws[0], arm)["heap_objects"] for arm in ARMS}
        if cycle == 5:
            for arm in ARMS:
                out["resources"][arm]["net"] = endpoint(ws[3], arm)["heap_objects"] - start[arm]
    for (group, phase, arm, cap), batches in grouped.items():
        item = out["combined"][f"{group}/{phase}/{arm}/{cap}"] = stats(batches, phase)
        if phase in ("pre12", "post12"):
            item["host"] = batch_stats(batches)
            item["worst"] = attribution(batches)
    for group in ("outage", "control"):
        for cap in (0, 8):
            end = grouped[group, "post12", "new", cap]
            for kind, phase, arm in (("upgrade", "post12", "old"), ("recovery", "pre12", "new")):
                change = contrast(grouped[group, phase, arm, cap], end)
                out["thresholds"].append(dict(group=group, pool=cap, kind=kind, **change,
                                              exceeded=exceeds(change, 10)))
    hot = out["hot"] = {}
    pairs = []
    for cap in (8, 9):
        raw = arms[6, "hot", "new", cap]
        batches = [dict(b, rows=b["rows"][:9]) for b in raw]
        pairs.append(batches)
        hot[cap] = dict(hot=stats(batches, "hot"), all=stats(raw, "hot"), host=batch_stats(raw))
    hot["paired"] = contrast(*pairs)
    hot["improved"] = (hot["paired"]["delta"] < 0 and
                       hot[9]["hot"]["wait_ns"]["p99"] <= hot[8]["hot"]["wait_ns"]["p99"] and
                       hot[9]["hot"]["prepares_total"] < hot[8]["hot"]["prepares_total"])
    new = out["resources"]["new"]
    out["resource_bound"] = max(new["gc_growth"]+[new["net"]]) < 1024
    out["performance_review"] = "smoke only" if smoke else (
        "hold" if out["alerts"] or not out["resource_bound"] or any(
            x["exceeded"] and x["group"] == "outage" for x in out["thresholds"]) else "within protocol")
    return out



def local_result(arms, smoke):
    out, pairs = {}, []
    for name in LOCAL:
        raw = arms[6, "hot", name, 8]
        hot = [dict(b, rows=b["rows"][:9]) for b in raw]
        pairs.append(hot)
        out[name] = dict(all=stats(raw, "hot"), hot=stats(hot, "hot"), host=batch_stats(raw))
    change = out["paired"] = contrast(*pairs)
    better = all(out["unix"]["hot"][k]["p99"]*10 <= out["tcp"]["hot"][k]["p99"]*9 for k in ("job_us", "wait_ns"))
    faster = sum(max(r["job_us"] for r in b["rows"]) < max(r["job_us"] for r in a["rows"])
                 for a, b in zip(*pairs, strict=True))
    change["faster"] = faster
    passed = better and faster >= 144 and all(o["p50"] < 0 for o in change["burst_medians"].values())
    out["performance_review"] = "smoke only" if smoke else ("within protocol" if passed else "hold")
    return out


def read_run(folder, smoke, version, names, schedule, ordering, counts, transport=False, *, idle_limits=None):
    """Verify a paired trial using the caller's independently specified plan."""
    run = json.loads((folder/"run.json").read_bytes())
    check(run["mode"] == ("smoke" if smoke else "full") and run["platform"] == "Linux/x86_64" and
          run["gomaxprocs"] == 2 and run["clock_ticks"] > 0 and len(run["images"]) == 2 and
          all(re.fullmatch("sha256:[a-f0-9]{64}", i) for i in run["images"]) and
          re.fullmatch(r"8\.4\.\d+", run["mysql"][0]) and run["mysql"][1:] == ["1", "1", "1", "4096"],
          "wrong run environment")
    if not smoke:
        check(run["limits"]["cpu.max"] == "400000 100000" and run["limits"]["memory.max"] == "34359738368"
              and run["disk"]["dev"] and run["limits"]["cpuset.cpus.effective"], "resource limits")
    windows = run["windows"]
    check(len(windows) == len(schedule), "missing windows")
    final_ms, last, delays = 0, None, []
    ids, slots, processes, ledger, arms = set(), set(), set(), [], defaultdict(list)
    previous, calls = {}, dict.fromkeys(names, 0)
    with (folder/"bursts.csv").open(newline="") as bf, (folder/"latency.csv").open(newline="") as rf:
        bs, rs = csv.reader(bf, strict=True), csv.reader(rf, strict=True)
        check(next(bs) == BURST and next(rs) == REQUEST, "column mismatch")
        for w, (cycle, phase, seconds, workers) in zip(windows, schedule):
            check((w["cycle"], w["window"], w["seconds"], w["workers"]) == (cycle, phase, seconds, workers)
                  and w["start_ms"] >= final_ms and w["end_ms"]-w["start_ms"] >= seconds*1000, "bad schedule")
            resources(w, previous, calls, len(ids), idle_limits)
            finish = w["start_ms"]
            final_ms = w["end_ms"]
            for tick in range(seconds):
                pair = ordering(version, cycle, tick)
                for pos, (arm, cap) in enumerate(pair):
                    key = (cycle, phase, tick, pos, arm, cap)
                    target = w["start_ms"] + tick*1000 + pos*500
                    b = burst(bs, key, max(finish, target), final_ms)
                    delays.append(b["start_ms"]-target)
                    finish = b["end_ms"]
                    b["rows"] = requests(rs, key, b, workers, ids, slots)
                    b["position"] = pos
                    b["tick"] = tick
                    arms[cycle, phase, arm, cap].append(b)
                    calls[arm] += workers*4
            check_pools(w, arms, names)
            a, z = w["before"], w["after"]
            if phase == "offline":
                check(a is z is None, "Redis active in offline window")
                last = None
            else:
                validate(a, z, "everysec")
                if last is None:
                    check(a["run_id"] not in processes, "missing Redis restart")
                    processes.add(a["run_id"])
                else:
                    check(a["run_id"] == last["run_id"] and a["server_time_usec"] > last["server_time_usec"] and
                          a["aof_current_size"] >= last["aof_current_size"] and
                          a["aof_delayed_fsync"] >= last["aof_delayed_fsync"], "Redis counter drift")
                last = z
            ledger.append(account(ids, slots))
        check(next(bs, None) is None and next(rs, None) is None, "unexpected trailing records")
    ledger.append(account(ids, slots))
    expected_processes = 1+sum(phase == "offline" for _, phase, _, _ in schedule)
    check(ledger == run["ledger"] and len(processes) == expected_processes
          and ((transport and smoke) or slots == set(range(16, 32))), "ledger or Redis restart")
    expected = {arm: dict(opened=count, closed=count, closed_resources=True, active=0) for arm, count in calls.items()}
    if transport:
        for arm in names:
            dials = run["drains"][arm]["dials"]
            check(type(dials) is int and dials > 0, "no transport dials")
            expected[arm].update(dials=dials, network=arm)
    check(run["drains"] == expected, "drain mismatch")
    elapsed = datetime.fromisoformat(run["finished"])-datetime.fromisoformat(run["started"])
    check(elapsed.total_seconds()*1000+1000 >= final_ms, "elapsed time")
    total = dict(http=sum(calls.values()), committed=len(ids), rejected=2*(sum(calls.values())//4-len(ids)),
                 seconds=sum(w["seconds"] for w in windows), bursts=len(delays))
    check(tuple(total.values()) == counts, "workload totals")
    if not smoke:
        check(all(any(b[k] > 0 for group in arms.values() for b in group)
                  for k in ("cpu_us", "writes", "sectors", "scheduled")), "missing system counters")
    return windows, arms, total, calls, delays


def report(folder, smoke, transport=False):
    names = LOCAL if transport else ARMS
    version = deployment(folder, smoke, names)
    schedule = list(plan(version, smoke))
    if transport:
        schedule = schedule[-1:]
    counts = (8064, 1728, 576, 100, 200) if smoke else (350208, 86976, 1152, 3888, 7776)
    if transport:
        counts = (384, 96, 0, 4, 8) if smoke else (23040, 5760, 0, 240, 480)

    def ordering(version, cycle, tick):
        if transport:
            first = (tick + int(version == "go1.27.0")) % 2
            return [(LOCAL[first], 8), (LOCAL[1-first], 8)]
        return layout(version, cycle, tick)

    windows, arms, total, calls, delays = read_run(folder, smoke, version, names, schedule, ordering, counts, transport)
    return dict(go=version, mode="smoke" if smoke else "full", total=total, by_arm=calls, protocol=LOCAL_PLAN if transport else PROTOCOL,
                lateness_ms=dict(**quantiles(delays), peak=max(delays), over_slot=sum(x >= 500 for x in delays)),
                sha256={x: digest(folder/x) for x in (*(n+".json" for n in names), "run.json", "bursts.csv", "latency.csv")},
                **(local_result(arms, smoke) if transport else analyze(windows, arms, smoke)))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    parser.add_argument("--smoke", action="store_true")
    parser.add_argument("--write", action="store_true")
    parser.add_argument("--transport", action="store_true")
    args = parser.parse_args()
    data = report(args.folder, args.smoke, args.transport)
    target = args.folder/"summary.json"
    text = json.dumps(data, indent=2)+"\n"
    if args.write:
        target.write_text(text)
    check(target.read_text() == text, "summary mismatch")
    print("M43", data["go"], data["mode"], data["total"], "verified", data["performance_review"])
