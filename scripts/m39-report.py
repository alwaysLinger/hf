"""Recompute one M39 run from its build, schedule, request and resource records."""
import argparse
from collections import Counter, defaultdict
import csv
from datetime import datetime, timedelta
from hashlib import sha256
import json
from pathlib import Path
import re

OLD = ("0714b463d6e965b4cebd34e6e2189683d83bcd96", "v0.1.0-m37.0")
CURRENT = ("618fea93c2964af1e8b54e949a3fee97d09c15dd", "v0.1.0-m38.0")
CANDIDATE = ("140a59e3ff5b4873545dd1a9c2a8114d8796bdb0", "v0.1.0-m39.0")
PROFILE = [
    ("before4", "old", 1, 4, 30), ("before12", "old", 1, 12, 30),
    ("base4", "current", 2, 4, 610), ("base12", "current", 2, 12, 610),
    ("restart4", "current", 3, 4, 610), ("restart12", "current", 3, 12, 610),
    ("offline", "current", 3, 12, 15),
    ("recover4", "current", 3, 4, 610), ("recover12", "current", 3, 12, 610),
    ("rollback4", "rollback", 4, 4, 30), ("rollback12", "rollback", 4, 12, 30),
]
OPS = ("echo", "db", "cache", "job")
LATENCY = "phase,tick,worker,start_ms,echo_us,db_us,cache_us,job_us,echo_code,db_code,cache_code,job_code"
SAMPLES = ("phase,tick,mono_ms,opened,closed,active,goroutines,heap_bytes,heap_objects,jobs,writes,"
           "receipts,rss_kib,fds,user_ticks,sys_ticks,threads")
GAUGES = ("goroutines", "heap_bytes", "heap_objects", "rss_kib", "fds", "threads")


def check(condition, message):
    if not condition:
        raise ValueError(message)


def unique(pairs):
    obj = dict(pairs)
    check(len(obj) == len(pairs), "duplicate JSON key")
    return obj


def read_csv(path, header, profile):
    """Group numeric records without relying on worker completion order."""
    groups = defaultdict(list)
    fields = header.split(",")
    with path.open(encoding="utf-8", newline="") as f:
        rows = csv.reader(f, strict=True)
        check(next(rows, None) == fields, f"{path.name}: wrong header")
        for line, row in enumerate(rows, 2):
            check(len(row) == len(fields) and all(x.isascii() and x.isdecimal() for x in row[1:]),
                  f"{path.name}:{line}: expected a phase and unsigned integers")
            groups[row[0]].append(dict(zip(fields[1:], map(int, row[1:]))))
    check(set(groups) == {p[0] for p in profile}, f"{path.name}: missing or unexpected phase")
    return groups


def validate_build(build, m40):
    old, current = (CURRENT, CANDIDATE) if m40 else (OLD, CURRENT)
    check(build["module"] == "github.com/hyperf/hyperf-go" and build["application"] == "example.org/soak",
          "unexpected module or application")
    check(re.fullmatch(r"go1\.\d+(?:\.\d+|rc\d+)", build["go"]), "invalid Go version")
    stages = build["stages"]
    digests = [build["fixture_sha256"]]
    for name, revision in (("old", old), ("current", current), ("rollback", old)):
        stage = stages[name]
        check((stage["commit"], stage["version"]) == revision, f"{name}: wrong module revision")
        digests.extend(stage[key + "_sha256"] for key in ("app", "hf", "go_mod", "go_sum", "manifest"))
        config = stage["config_sha256"]
        check(config and all(p.startswith("config/") and ".." not in p.split("/") for p in config),
              f"{name}: missing or invalid runtime configuration")
        digests.extend(config.values())
    check(all(re.fullmatch("[0-9a-f]{64}", s) for s in digests), "invalid build digest")
    check(stages["old"] == stages["rollback"], "rollback did not reproduce the original build")
    check(stages["old"]["config_sha256"] == stages["current"]["config_sha256"], "configuration changed")
    for key in ("app_sha256", "hf_sha256", "go_mod_sha256", "go_sum_sha256"):
        check(stages["current"][key] != stages["old"][key], f"upgrade missing for {key}")


def resources(samples, hz):
    """Compute endpoint deltas only within one process. Phase endpoints follow GC."""
    first, last = samples[0], samples[-1]
    elapsed = last["mono_ms"] - first["mono_ms"]
    check(elapsed > 0, "empty resource interval")
    result = {"elapsed_ms": elapsed, "samples": len(samples)}
    for key in GAUGES:
        delta = last[key] - first[key]
        result[key] = dict(first=first[key], last=last[key], peak=max(s[key] for s in samples),
                           delta=delta, delta_per_minute=round(delta * 60000 / elapsed, 3))
    for a, b in zip(samples, samples[1:]):
        check(all(b[k] >= a[k] for k in ("mono_ms", "user_ticks", "sys_ticks")),
              "decreasing sample time or CPU counter within a boot")
    user, system = (last[k] - first[k] for k in ("user_ticks", "sys_ticks"))
    cpu = (user + system) / hz
    result["cpu"] = dict(user_ticks=user, sys_ticks=system, seconds=cpu, mean_cores=round(cpu * 1000 / elapsed, 6))
    return result


def latency(rows, elapsed_ms):
    result = {}
    for op in OPS:
        times = sorted(row[op + "_us"] for row in rows)
        count = len(times)
        # Nearest rank, with 1-based index ceil(p * n / 100).
        ranks = {f"p{p}_us": times[(p * count - 1) // 100] for p in (50, 95, 99)}
        result[op] = dict(requests=count, rps=round(count * 1000 / elapsed_ms, 6),
                          expected_503=sum(row[op + "_code"] == 503 for row in rows),
                          max_us=times[-1], **ranks)
    return result


def compare(phases):
    # Compare only like concurrency and fully available dependencies.
    result = {}
    for reference, target in (("before", "base"), ("base", "restart"), ("base", "recover"), ("before", "rollback")):
        for workers in ("4", "12"):
            a, b = reference + workers, target + workers
            left, right = phases[a]["operations"], phases[b]["operations"]
            result[f"{b}_minus_{a}"] = {
                op: {key: round(right[op][key] - left[op][key], 6)
                     for key in ("rps", "p50_us", "p95_us", "p99_us", "max_us")}
                for op in OPS
            }
    return result


def utc(text):
    value = datetime.fromisoformat(text.replace("Z", "+00:00"))
    check(value.utcoffset() == timedelta(0), "expected UTC timestamp")
    return value


def matches(record, **expected):
    return all(type(record[k]) is type(v) and record[k] == v for k, v in expected.items())


def ledger(ids):
    # Reconstruct IDs independently from all successful ticks, including
    # the numeric phase index. MySQL ordering is deliberately irrelevant.
    digest = sha256("".join(key + "\n" for key in sorted(ids)).encode()).hexdigest()
    return dict(jobs=len(ids), writes=len(ids), receipts=len(ids), ids_sha256=digest,
                stream_length=0, pending=0, consumers=0)


def report(path, smoke, *, m40=False, control=False):
    build = json.loads((path / "build.json").read_text(), object_pairs_hook=unique)
    validate_build(build, m40)
    run = json.loads((path / "run.json").read_text(), object_pairs_hook=unique)
    check(not control or (m40 and not smoke), "control requires a full M40 run")
    mode = "control" if control else "smoke" if smoke else "full"
    profile = [("online15", *p[1:]) if control and p[0] == "offline" else p for p in PROFILE]
    check(run["mode"] == mode and len(run["phases"]) == len(profile), "wrong mode or incomplete schedule")
    hz = run["clock_ticks"]
    check(type(hz) is int and hz > 0, "invalid CPU tick rate")
    requests = read_csv(path / "latency.csv", LATENCY, profile)
    samples = read_csv(path / "samples.csv", SAMPLES, profile)
    phases, boot_samples = {}, defaultdict(list)
    scopes = Counter()
    ids, checkpoints = [], []
    previous_end = measured = current_online = unavailable = 0
    for index, (name, stage, boot, workers, seconds) in enumerate(profile):
        if smoke:
            seconds = 2
        online = name != "offline"
        phase = run["phases"][index]
        check(matches(phase, name=name, stage=stage, boot=boot, seconds=seconds, workers=workers, redis=online),
              f"{name}: wrong phase, concurrency, dependency or process")
        start, end = phase["start_ms"], phase["end_ms"]
        check(type(start) is type(end) is int and start >= previous_end and end - start >= seconds * 1000,
              f"{name}: overlapping or short load interval")
        elapsed = end - start
        previous_end = end
        measured += elapsed
        if online and stage == "current":
            current_online += elapsed
        rows = requests[name]
        check(len(rows) == workers * seconds, f"{name}: wrong request count")
        seen = set()
        starts = [end] * seconds
        finishes = [start] * seconds
        max_lag = 0
        for row in rows:
            tick, worker = row["tick"], row["worker"]
            location = f"{name} tick={tick} worker={worker}"
            check(tick < seconds and worker < workers and (tick, worker) not in seen,
                  f"{location}: duplicate or out-of-range request")
            seen.add((tick, worker))
            begin = row["start_ms"]
            lag = begin - (start + tick * 1000)
            check(lag >= 0 and begin <= end, f"{location}: start outside schedule")
            max_lag = max(max_lag, lag)
            starts[tick] = min(starts[tick], begin)
            # Four sequential durations give a lower bound on worker completion.
            finishes[tick] = max(finishes[tick], begin + sum(row[k + "_us"] for k in OPS) // 1000)
            for op in OPS:
                code = 503 if not online and op in ("cache", "job") else 200
                check(row[op + "_code"] == code and row[op + "_us"] > 0, f"{location}: unexpected {op} result")
        check(all(a <= b + 1 for a, b in zip(finishes, starts[1:] + [end])), f"{name}: overlapping rounds")
        observed = samples[name]
        check([s["tick"] for s in observed] == [*range(0, seconds, 10), seconds], f"{name}: incomplete samples")
        for s in observed:
            tick = s["tick"]
            after = finishes[tick - 1] if tick else start
            before = starts[tick] if tick < seconds else end
            check(start + tick * 1000 <= s["mono_ms"] <= before and after <= s["mono_ms"] + 1,
                  f"{name} tick={tick}: sample outside its round boundary")
            n = scopes[boot] + tick * workers * len(OPS)
            jobs = len(ids) + (tick * workers if online else 0)
            check(s["opened"] == s["closed"] == n and s["active"] == 0,
                  f"{name} tick={tick}: unbalanced scopes")
            check(s["jobs"] == s["writes"] == s["receipts"] == jobs, f"{name} tick={tick}: database mismatch")
            check(all(s[k] > 0 for k in GAUGES), f"{name} tick={tick}: empty resource reading")
        boot_samples[boot].extend(observed)
        if online:
            ids.extend(f"p{index}-{tick:06d}-{worker:02d}" for tick, worker in seen)
        # The runner reconciles on each clean shutdown and immediately
        # before taking Redis down, then checks the same IDs on recovery.
        if name in ("before12", "base12", "restart12", "recover12", "rollback12"):
            checkpoints.append(ledger(ids))
        count = len(rows) * len(OPS)
        scopes[boot] += count
        operations = latency(rows, elapsed)
        rejected = sum(op["expected_503"] for op in operations.values())
        unavailable += rejected
        phases[name] = dict(workers=workers, boot=boot, stage=stage, seconds=elapsed / 1000,
                            max_start_lag_ms=max_lag, requests=count, expected_503=rejected,
                            rps=round(count * 1000 / elapsed, 6),
                            operations=operations, resources=resources(observed, hz))
    check(len(run["drains"]) == len(scopes), "incomplete drain records")
    for boot, drain in enumerate(run["drains"], 1):
        check(matches(drain, boot=boot, opened=scopes[boot], closed=scopes[boot], active=0, resources=0, exit_code=0),
              f"boot {boot}: incomplete drain")
    check(len(run["checkpoints"]) == len(checkpoints), "missing ledger checkpoints")
    for i, expected in enumerate(checkpoints):
        check(matches(run["checkpoints"][i], **expected), f"ledger checkpoint {i}: wrong counts or ID digest")
    check(matches(run["database"], **checkpoints[-1]), "wrong final database counts or ID digest")
    wall = (utc(run["finished_utc"]) - utc(run["started_utc"])).total_seconds()
    check(wall + 1 >= (previous_end - run["phases"][0]["start_ms"]) / 1000, "inconsistent UTC duration")
    count = sum(scopes.values())
    boots = {str(boot): resources(rows, hz) for boot, rows in boot_samples.items()}
    totals = dict(requests=count, expected_503=unavailable, unexpected_errors=0, committed_ids=len(ids),
                  measured_seconds=measured / 1000, current_online_seconds=current_online / 1000,
                  wall_seconds=wall, rps=round(count * 1000 / measured, 6),
                  sampled_cpu_seconds=round(sum(b["cpu"]["seconds"] for b in boots.values()), 6),
                  peak={k: max(b[k]["peak"] for b in boots.values()) for k in GAUGES})
    files = ("build.json", "run.json", "latency.csv", "samples.csv")
    hashes = {name: sha256((path / name).read_bytes()).hexdigest() for name in files}
    # Pool the online windows by operation, never average phase percentiles.
    online = [row for phase in run["phases"] if phase["stage"] == "current" and phase["redis"]
              for row in requests[phase["name"]]]
    return dict(mode=mode, go=build["go"], totals=totals, phases=phases, boots=boots,
                current_online_operations=latency(online, current_online),
                comparisons=compare(phases), sha256=hashes)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("run_dir", type=Path)
    parser.add_argument("--m40", action="store_true", help="require the M38 to M39 candidate upgrade")
    parser.add_argument("--control", action="store_true", help="require the always-online M40 control")
    parser.add_argument("--smoke", action="store_true", help="require the short run profile")
    parser.add_argument("--write", action="store_true", help="write summary.json instead of verifying it")
    args = parser.parse_args()
    try:
        data = report(args.run_dir, args.smoke, m40=args.m40, control=args.control)
        output = args.run_dir / "summary.json"
        encoded = (json.dumps(data, sort_keys=True, indent=2, allow_nan=False) + "\n").encode()
        if args.write:
            output.write_bytes(encoded)
        else:
            check(output.read_bytes() == encoded, "summary.json does not match raw input")
        print("M40" if args.m40 else "M39", data["go"], data["mode"], json.dumps(data["totals"], sort_keys=True))
    except (OSError, ValueError, TypeError, KeyError, csv.Error) as err:
        parser.error(str(err))


if __name__ == "__main__":
    main()
