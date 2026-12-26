"""Offline verification of the M42 crossover, account ledger and resource samples."""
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
prior = runpy.run_path(str(ROOT/"scripts/m41-report.py"))
COLUMNS, HTTP, SPANS, quantiles = (prior[name] for name in ("COLUMNS", "HTTP", "SPANS", "quantiles"))
BASELINE = "9408c9c7b08280c264d7ae1868792359a32c4dd1"
CANDIDATE = "df357ce818b7b8d5dd9e5b176302b0c1b2c936b8"
# These two pre-upgrade observations predate recording the Redis module in build.json.
LEGACY_BUILDS = {
    "go1.26.12": "9d3b2d5bcabc9546380844dc9456e6bbe353b23c5c43f28b0416d1f089ed85b2",
    "go1.27.0": "87a33230246dec85746c4499c4da1f9507b4978c9dd2390386e5579ad8d31904",
}
POOLS = (0, 4, 8, 12)
RESOURCES = ("fds", "goroutines", "heap_bytes", "heap_objects", "rss_kib", "threads")
COUNTERS = ("MaxIdleClosed", "MaxIdleTimeClosed", "MaxLifetimeClosed", "WaitCount", "WaitDuration")


def check(condition, detail):
    if not condition:
        raise ValueError("M42: " + detail)


def digest(path):
    return sha256(path.read_bytes()).hexdigest()


def build_info(path, baseline):
    build = json.loads((path/"build.json").read_text())
    expected = BASELINE if baseline else CANDIDATE
    version = "v0.1.0-m41.0" if baseline else "v0.1.0-m42.0"
    check(build["module"] == "github.com/hyperf/hyperf-go" and build["candidate"] == expected
          and build["version"] == version, "unexpected framework")
    if baseline and "redis" not in build:
        check(digest(path/"build.json") == LEGACY_BUILDS.get(build["go"]), "missing Redis module version")
    else:
        check(build["redis"] == ("v9.17.2" if baseline else "v9.17.3"), "unexpected Redis module")
    sources = ["fixtures/m42/entry.go.tmpl", "fixtures/m41/measure.go.tmpl", "queue/partitions.go"]
    check(build["sources"] == {Path(s).name: digest(ROOT/"src"/s) for s in sources}, "source mismatch")
    files = {f"config/{k}.json" for k in ("app", "local", "prod", "production", "test")}
    check(set(build["config_sha256"]) == files and all(re.fullmatch("[0-9a-f]{64}", v)
          for v in [build["app_sha256"], *build["config_sha256"].values()]), "bad deployment")
    return build


def plan(reverse, smoke):
    order = ["control", "outage", "outage", "control"]
    if not reverse:
        order = ["outage", "control", "control", "outage"]
    for cycle, condition in enumerate(order):
        middle = "offline" if condition == "outage" else "online"
        for phase, seconds in zip(("pre12", middle, "post4", "post12"), (360, 12, 180, 360)):
            yield cycle, condition, phase, 4 if smoke else seconds, 4 if phase == "post4" else 12
    yield 4, "grid", "grid", 20 if smoke else 800, 12


def profile(cycle, tick, reverse):
    if cycle == 4:
        batch, offset = divmod(tick, 20)
        if bool(batch % 2) != reverse:
            offset = 19 - offset
        arm = (offset + 7*(batch//2)) % 20
        return batch, (1, 4, 8, 16, 32)[arm//4], (4, 8)[arm//2 % 2], bool(arm % 2)
    batch, i = divmod(tick, 4)
    offset = (0, 1, 3, 2)[3-i if reverse else i]
    return batch, 16, POOLS[(cycle + batch + offset) % 4], False


def slot(route, count):
    h = 2166136261
    for b in route.encode():
        h = ((h ^ b)*16777619) & 0xffffffff
    return count + h % count


def account(ids, slots):
    checksum = sha256("".join(k+"\n" for k in sorted(ids)).encode()).hexdigest()
    return dict(committed=len(ids), receipts=len(ids), writes=len(ids), slots=sorted(slots),
                ids_sha256=checksum, pending=0, retained=0, consumers=0, due=0, dead=0)


def inputs(reader, w, reverse, ids, slots):
    cycle, phase, workers = w["cycle"], w["window"], w["workers"]
    offline = phase == "offline"
    arms = defaultdict(list)
    finish = w["start_ms"]
    for tick in range(w["seconds"]):
        batch, n, cap, hot = profile(cycle, tick, reverse)
        arm = f"{n}/{cap}/" + ("hot" if hot else "spread") if cycle == 4 else str(cap)
        earliest = max(finish, w["start_ms"] + tick*1000)
        for worker in range(workers):
            route = "shop-hot" if hot and worker < 9 else f"shop-{batch:06d}-{worker:02d}"
            key = f"c{cycle}-{phase}-{tick:06d}-{worker:02d}"
            row = next(reader, [])
            expected = [f"c{cycle}", phase, str(tick), str(worker), f"{n}/{cap}/{route}"]
            check(len(row) == len(COLUMNS) and row[:5] == expected, f"unexpected request {key}")
            r = dict(zip(COLUMNS[5:], map(int, row[5:])))
            times = [r[k+"_us"] for k in HTTP]
            check(min(times) > 0 and r["start_ms"] >= earliest, f"bad request timing {key}")
            finish = max(finish, r["start_ms"] + sum(times)//1000)
            check([r[k+"_code"] for k in HTTP] == [200, 200] + [503 if offline else 200]*2,
                  f"bad response {key}")
            wait, inbox, commit, ack = [r[k+"_ns"] for k in SPANS]
            if offline:
                check(r["slot"] == -1 and wait == inbox == commit == ack == 0, "work during outage")
            else:
                check(r["slot"] == slot(route, n) and key not in ids, f"routing or ID drift {key}")
                check(min(wait, commit, ack) > 0 and commit <= inbox
                      and wait + inbox + ack < (r["job_us"]+1)*1000, f"invalid spans {key}")
                ids.add(key)
                slots.add(r["slot"])
            arms[arm].append(r)
    check(finish <= w["end_ms"], "window overrun")
    check(len(arms) == (20 if cycle == 4 else 4) and len(set(map(len, arms.values()))) == 1,
          "unbalanced profiles")
    return arms


def summarize(rows):
    out = {"n": len(rows)}
    for name in HTTP:
        out[name+"_us"] = quantiles(r[name+"_us"] for r in rows)
    if rows[0]["job_code"] == 503:
        return out
    for name in SPANS:
        out[name+"_ns"] = quantiles(r[name+"_ns"] for r in rows)
    out["job_less_wait_ns"] = quantiles(max(0, r["job_us"]*1000-r["wait_ns"]) for r in rows)
    out["inbox_less_commit_ns"] = quantiles(r["inbox_ns"]-r["commit_ns"] for r in rows)
    return out


def compare(arms, workers):
    # Within each block all four pools saw exactly the same routing keys.
    def maxima(rows):
        return [max(r["job_us"] for r in rows[i:i+workers]) for i in range(0, len(rows), workers)]
    base = maxima(arms["0"])
    return dict(blocks=len(base), lower_than_default={
        k: sum(a < b for a, b in zip(maxima(arms[k]), base)) for k in ("4", "8", "12")})


def sample_check(s, last):
    check(all(type(s[k]) is int and s[k] > 0 for k in RESOURCES), "bad process sample")
    check(set(s["pools"]) == set(map(str, POOLS)), "missing SQL pool")
    for k, pool in s["pools"].items():
        check(pool["MaxOpenConnections"] == int(k) and pool["InUse"] == 0
              and 0 <= pool["OpenConnections"] == pool["Idle"] <= (int(k) or 2), "pool limit or leak")
        for field in COUNTERS:
            check(pool[field] >= (last["pools"][k][field] if last else 0), "SQL counter rollback")
        if int(k):
            check(pool["MaxIdleClosed"] == 0, "unexpected bounded pool churn")
    for k in ("at_ms", "user_ticks", "sys_ticks"):
        check(s[k] >= (last[k] if last else 0), "process counter rollback")
    check(all(v >= 0 for v in s["cgroup"].values()), "bad cgroup counter")


def resources(w, previous, calls, committed, hz):
    samples = w["samples"]
    start, end, seconds = w["start_ms"], w["end_ms"], w["seconds"]
    check([s["tick"] for s in samples] == [*range(0, seconds, 20), seconds], "missing process sample")
    for s in samples:
        sample_check(s, previous)
        check(start + 1000*s["tick"] <= s["at_ms"] <= end, "misplaced sample")
        prior_rows = w["workers"]*s["tick"]
        expected = committed + (0 if w["window"] == "offline" else prior_rows)
        check(s["opened"] == s["closed"] == calls + 4*prior_rows and s["active"] == 0
              and s["jobs"] == s["receipts"] == s["writes"] == expected, "live scope or ledger mismatch")
        previous = s
    a, b = samples[0], samples[-1]
    cpu = sum(b[k]-a[k] for k in ("user_ticks", "sys_ticks"))
    return dict(elapsed_ms=b["at_ms"]-a["at_ms"], cpu_ms=cpu*1000//hz,
                peak={k: max(s[k] for s in samples) for k in RESOURCES},
                end={k: b[k] for k in RESOURCES},
                pools={key: {k: p[k]-a["pools"][key][k] for k in COUNTERS} for key, p in b["pools"].items()})


def environment(info, smoke):
    check(info["mode"] == ("smoke" if smoke else "full") and info["gomaxprocs"] == 2
          and info["platform"] == "Linux/x86_64" and info["clock_ticks"] > 0, "wrong run type")
    check(re.fullmatch(r"8\.4\.\d+", info["mysql"][0]) and info["mysql"][1:] == ["1"]*3
          and len(info["images"]) == 2 and all(re.fullmatch("sha256:[0-9a-f]{64}", i)
          for i in info["images"]), "wrong dependencies")
    if not smoke:
        check(all(info["limits"].get(k) for k in ("cpu.max", "cpuset.cpus.effective", "memory.max")),
              "full run requires recorded cgroup limits")


def report(path, smoke, baseline=False):
    build = build_info(path, baseline)
    version = build["go"]
    info = json.loads((path/"run.json").read_text())
    environment(info, smoke)
    reverse = version == "go1.27.0"
    schedule = list(plan(reverse, smoke))
    check(len(info["windows"]) == len(schedule), "incomplete crossover")
    summary = dict(go=version, mode=info["mode"], windows=[], sha256={k: digest(path/k)
                   for k in ("build.json", "run.json", "latency.csv")})
    ids, slots, processes, ledger = set(), set(), set(), []
    pooled = defaultdict(lambda: defaultdict(list))
    last, process = None, None
    end = calls = 0
    with (path/"latency.csv").open(newline="") as f:
        reader = csv.reader(f, strict=True)
        check(next(reader) == COLUMNS, "header mismatch")
        for w, (cycle, condition, phase, seconds, workers) in zip(info["windows"], schedule):
            check((w["cycle"], w["window"], w["seconds"], w["workers"]) == (cycle, phase, seconds, workers)
                  and w["start_ms"] >= end and w["end_ms"]-w["start_ms"] >= seconds*1000, "window timing")
            end = w["end_ms"]
            usage = resources(w, last, calls, len(ids), info["clock_ticks"])
            last = w["samples"][-1]
            arms = inputs(reader, w, reverse, ids, slots)
            calls += 4*seconds*workers
            a, b = w["before"], w["after"]
            if phase == "offline":
                check(a is b is None, "Redis present during offline window")
                process = None
            else:
                validate(a, b, "everysec")
                check(b["aof_current_size"]-a["aof_current_size"] >= seconds*workers, "implausible AOF growth")
                if process is None:
                    check(a["run_id"] not in processes, "Redis failed to restart")
                    processes.add(a["run_id"])
                else:
                    check(a["run_id"] == process["run_id"] and a["server_time_usec"] > process["server_time_usec"]
                          and a["aof_current_size"] >= process["aof_current_size"]
                          and a["aof_delayed_fsync"] >= process["aof_delayed_fsync"], "Redis counter drift")
                process = b
            if phase != "post4":
                ledger.append(account(ids, slots))
            for arm, rows in arms.items():
                pooled[condition+"/"+phase][arm].extend(rows)
            if phase in ("pre12", "post12", "post4"):
                usage["burst_maxima"] = compare(arms, workers)
            summary["windows"].append(dict(cycle=cycle, condition=condition, phase=phase, resources=usage,
                                           arms={k: summarize(v) for k, v in arms.items()}))
        check(next(reader, None) is None, "trailing samples")
    ledger.append(account(ids, slots))
    for pool in map(str, POOLS):
        check(any(s["pools"][pool]["OpenConnections"] > 0 for s in info["windows"][0]["samples"]),
              "unused SQL pool " + pool)
    check(info["ledger"] == ledger and len(processes) == 3, "account or restart mismatch")
    check(info["drain"] == dict(opened=calls, closed=calls, active=0, closed_resources=True), "bad drain")
    elapsed = datetime.fromisoformat(info["finished"])-datetime.fromisoformat(info["started"])
    check(elapsed.total_seconds()*1000 + 1000 >= end, "short run")
    summary["combined"] = {g: {k: summarize(v) for k, v in profiles.items()} for g, profiles in pooled.items()}
    summary["total"] = dict(http=calls, committed=len(ids), rejected=2*(calls//4-len(ids)),
                            seconds=sum(w["seconds"] for w in info["windows"]))
    return summary


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("path", type=Path)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--smoke", action="store_true")
    mode.add_argument("--baseline", action="store_true", help="verify the original M41 runtime observations")
    parser.add_argument("--write", action="store_true")
    args = parser.parse_args()
    data = report(args.path, args.smoke, args.baseline)
    target = args.path/"summary.json"
    text = json.dumps(data, indent=2, sort_keys=True)+"\n"
    if args.write:
        target.write_text(text)
    check(target.read_text() == text, "summary mismatch")
    print("M42", data["go"], data["mode"], data["total"], "verified")
