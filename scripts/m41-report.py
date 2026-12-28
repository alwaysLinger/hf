"""Replay the M41 schedule, account for every ID, and compute paired latency summaries."""
import argparse
import csv
from datetime import datetime
from hashlib import sha256
import json
from pathlib import Path
import re

from m41_persistence import validate

ROOT = Path(__file__).resolve().parents[1]
# Only the two archived builds predate the module rename.
LEGACY_BUILDS = {
    "go1.26.12": "1ddfb43c90878ba5a9a040c97bfc6dcd2a0a58d4fdcc6b6329ad51541b21c759",
    "go1.27.0": "224e445fe05cd1eb11e71a56daba9c2cbc3dcad5ba7394933048fba05a6a5233",
}
MODES = ("serial", "partitioned")
HTTP = ("echo", "db", "cache", "job")
SPANS = ("wait", "inbox", "commit", "ack")
COLUMNS = ["trial", "window", "tick", "worker", "mode", "start_ms",
           *(k + "_us" for k in HTTP), *(k + "_code" for k in HTTP), "slot",
           *(k + "_ns" for k in SPANS)]
RESOURCES = ("rss_kib", "heap_bytes", "heap_objects", "fds", "threads", "goroutines")


def check(condition, detail):
    if not condition:
        raise ValueError(f"M41: {detail}")


def digest(path):
    return sha256(path.read_bytes()).hexdigest()


def deployment(path, smoke):
    build = json.loads((path / "build.json").read_text())
    version = build["go"]
    check((smoke or path.name == version) and re.fullmatch(r"go1\.\d+(?:\.\d+|rc\d+)", version),
          "wrong toolchain")
    fixture = ROOT / "src/fixtures/m41"
    entry = (fixture / "entry.go.tmpl").read_bytes()
    if build["module"] == "github.com/hyperf/hyperf-go":
        check(not smoke and digest(path / "build.json") == LEGACY_BUILDS.get(version), "unexpected legacy build")
    else:
        check(build["module"] == "github.com/hyperf/hf", "wrong module")
        entry = entry.replace(b'"github.com/hyperf/hyperf-go/src/', b'"github.com/hyperf/hf/src/')
    sources = {"entry.go.tmpl": sha256(entry).hexdigest(), "measure.go.tmpl": digest(fixture / "measure.go.tmpl"),
               "partitions.go": digest(ROOT / "src/queue/partitions.go")}
    check(build["sources"] == sources and build["version"] == "v0.1.0-m41.0", "unexpected sources")
    files = {f"config/{name}.json" for name in ("app", "local", "prod", "production", "test")}
    check(set(build["config_sha256"]) == files and all(re.fullmatch("[0-9a-f]{64}", v) for v in
          [build["app_sha256"], *build["config_sha256"].values()]), "invalid deployment")
    return version


def partition(key):
    value = 2166136261
    for b in key.encode():
        value = ((value ^ b) * 16777619) & 0xffffffff
    return value % 16 + 1


def quantiles(values):
    ordered = sorted(values)
    return {f"p{p}": ordered[(len(ordered)*p - 1)//100] for p in (50, 95, 99)}


def stats(rows):
    result = {"n": len(rows)}
    for kind in HTTP:
        result[kind + "_us"] = quantiles(r[kind + "_us"] for r in rows)
    if rows[0]["job_code"] == 503:
        return result
    result["job_less_wait_ns"] = quantiles(max(0, r["job_us"]*1000-r["wait_ns"]) for r in rows)
    for span in SPANS:
        result[span + "_ns"] = quantiles(r[span + "_ns"] for r in rows)
    # Attribute time on the SAME slowest requests. Commit is nested inside Inbox.
    tail = sorted(rows, key=lambda r: -r["job_us"])[:(len(rows)+99)//100]
    ns = {k: sum(r[k + "_ns"] for r in tail) for k in SPANS}
    total = sum(r["job_us"] for r in tail) * 1000
    ns["other_inbox"] = ns.pop("inbox") - ns["commit"]
    result["tail"] = dict(n=len(tail), total_ns=total, **{k + "_ns": v for k, v in ns.items()})
    if len(rows) >= 1000:
        # Drop one contiguous block at a time, preserving adjacent pairs in each block.
        leave_out = [quantiles(r["job_us"] for r in rows if r["tick"]//60 != b)["p99"]
                     for b in sorted({r["tick"]//60 for r in rows})]
        result["p99_drop_block_us"] = [min(leave_out), max(leave_out)]
    return result


def checkpoint(ids, slots):
    digest_ids = sha256("".join(key+"\n" for key in sorted(ids)).encode()).hexdigest()
    return dict(jobs=len(ids), receipts=len(ids), writes=len(ids), streams=len(slots),
                pending=0, retained=0, consumers=0, due=0, dead=0, ids_sha256=digest_ids)


def resources(window, calls, jobs, hz, offline):
    samples, workers = window["samples"], window["workers"]
    seconds, start, end = window["seconds"], window["start_ms"], window["end_ms"]
    check([s["tick"] for s in samples] == [*range(0, seconds, 10), seconds], "missing samples")
    last, user, system = start, 0, 0
    for s in samples:
        tick = s["tick"]
        check(all(type(v) is int and v >= 0 for v in s.values()) and min(s[k] for k in RESOURCES) > 0
              and last <= s["at_ms"] <= end and s["at_ms"] >= start + 1000*tick
              and s["user_ticks"] >= user and s["sys_ticks"] >= system, "bad process sample")
        check(s["opened"] == s["closed"] == calls + 4*workers*tick and not s["active"]
              and s["jobs"] == s["receipts"] == s["writes"] == jobs + (0 if offline else workers*tick),
              "scope or ledger mismatch")
        last, user, system = s["at_ms"], s["user_ticks"], s["sys_ticks"]
    cpu = user + system - samples[0]["user_ticks"] - samples[0]["sys_ticks"]
    return dict(cpu_ms=cpu*1000//hz, elapsed_ms=last-samples[0]["at_ms"],
                peak={k: max(s[k] for s in samples) for k in RESOURCES})


def read_rows(reader, trial, window, index, reverse, ids, slots):
    name, seconds, workers = window["window"], window["seconds"], window["workers"]
    arms, wins = {m: [] for m in MODES}, 0
    finish = window["start_ms"]
    for tick in range(seconds):
        mode = MODES[int(tick % 4 in (1, 2)) ^ (index % 2) ^ reverse]
        previous, worst = finish, 0
        for worker in range(workers):
            key = f"{trial}-{name}-{tick:06d}-{worker:02d}"
            fields = next(reader, [])
            check(len(fields) == len(COLUMNS) and fields[:5] == [trial, name, str(tick), str(worker), mode],
                  f"missing or displaced sample {key}")
            r = dict(zip(COLUMNS[5:], map(int, fields[5:])))
            r["tick"] = tick
            times = [r[k+"_us"] for k in HTTP]
            start = r["start_ms"]
            check(start >= max(previous, window["start_ms"] + 1000*tick) and min(times) > 0,
                  f"bad timing {key}")
            finish = max(finish, start + sum(times)//1000)
            worst = max(worst, r["job_us"])
            offline = name == "offline"
            check([r[k+"_code"] for k in HTTP] == [200, 200] + [503 if offline else 200]*2, f"status {key}")
            wait, inbox, commit, ack = [r[k+"_ns"] for k in SPANS]
            if offline:
                check(r["slot"] == -1 and wait == inbox == commit == ack == 0, f"offline write {key}")
            else:
                check(r["slot"] == (partition(key) if mode == "partitioned" else 0) and key not in ids
                      and 0 < commit <= inbox and min(wait, ack) > 0
                      and wait + inbox + ack < (r["job_us"]+1)*1000, f"bad partition or spans {key}")
                ids.add(key)
                slots.add(r["slot"])
            arms[mode].append(r)
        if tick % 2:
            wins += worst < prior if mode == "partitioned" else prior < worst
        else:
            prior = worst
    check(finish <= window["end_ms"], "requests outside window")
    return arms, dict(pairs=seconds//2, partitioned_lower_max=wins)


def analyze(trial, reader, reverse, smoke, hz, processes):
    name = trial["trial"]
    diagnostic = name == "diagnostic"
    policies = ["everysec", "no", "no", "everysec"] if diagnostic else ["everysec"]*4
    if diagnostic and reverse:
        policies = ["no", "everysec", "everysec", "no"]
    names = (["probe0", "probe1", "probe2", "probe3"] if diagnostic else
             ["pre12", "offline" if name == "outage" else "online", "post4", "post12"])
    check([w["window"] for w in trial["windows"]] == names, "wrong schedule")
    check(re.fullmatch(r"8\.4\.\d+", trial["mysql"][0]) and trial["mysql"][1:] == ["1"]*3
          and len(trial["images"]) == 2 and all(re.fullmatch("sha256:[0-9a-f]{64}", i)
          for i in trial["images"]), "wrong database settings or images")
    ids, slots, ledger, windows, pooled = set(), set(), [], {}, {}
    calls, last, previous = 0, 0, None
    for i, w in enumerate(trial["windows"]):
        label, policy = names[i], policies[i]
        offline = label == "offline"
        seconds = 4 if smoke else (60 if diagnostic else [610, 16, 610, 610][i])
        workers = 4 if label == "post4" else 12
        check(w["workers"] == workers and w["seconds"] == seconds and w["start_ms"] >= last
              and w["end_ms"] - w["start_ms"] >= seconds*1000, f"duration {label}")
        last = w["end_ms"]
        usage = resources(w, calls, len(ids), hz, offline)
        arms, metrics = read_rows(reader, name, w, i, reverse, ids, slots)
        metrics.update(resources=usage, **{k: stats(v) for k, v in arms.items()})
        windows[label] = metrics
        calls += seconds*workers*4
        if i == 3 or (not diagnostic and i in (0, 1)):
            ledger.append(checkpoint(ids, slots))
        a, b = w["before"], w["after"]
        if offline:
            check(a is b is None, "unexpected Redis process")
            previous = None
            continue
        validate(a, b, policy)
        # Every accepted ID appends at least its key. Rewrites are disabled,
        # so the byte count cannot shrink between windows on the same process.
        check(b["aof_current_size"]-a["aof_current_size"] >= workers*seconds, "implausible AOF growth")
        if previous is None:
            check(a["run_id"] not in processes, "missing fresh Redis process")
            processes.add(a["run_id"])
        else:
            check(a["run_id"] == previous["run_id"] and a["server_time_usec"] > previous["server_time_usec"]
                  and a["aof_current_size"] >= previous["aof_current_size"]
                  and a["aof_delayed_fsync"] >= previous["aof_delayed_fsync"],
                  "unplanned restart or Redis counter drift")
        previous = b
        metrics["redis"] = dict(appendfsync=policy, waitaof_us=b["waitaof_us"],
                                growth_bytes=b["aof_current_size"]-a["aof_current_size"],
                                delayed=b["aof_delayed_fsync"]-a["aof_delayed_fsync"],
                                aof_write_max_ms=max((ms for sec, ms in b["history"]["aof-write"]
                                                      if sec > a["server_time_usec"]//1_000_000), default=None))
        if diagnostic:
            for mode in MODES:
                pooled.setdefault(policy, {}).setdefault(mode, []).extend(arms[mode])
    check(trial["ledger"] == ledger and trial["drain"] ==
          dict(opened=calls, closed=calls, active=0, closed_resources=True), "ID reconciliation or drain")
    result = dict(windows=windows, http=calls, committed=len(ids), rejected=(calls//4-len(ids))*2)
    if diagnostic:
        result["by_policy"] = {p: {k: stats(v) for k, v in arms.items()} for p, arms in pooled.items()}
    elif not smoke:
        post = windows["post12"]
        left, right = post["serial"], post["partitioned"]
        a, b = left["tail"], right["tail"]
        check(left["job_us"]["p99"] > right["job_us"]["p99"] and
              a["wait_ns"]*b["total_ns"] > b["wait_ns"]*a["total_ns"], f"{name} post12 regression")
    return result


def report(path, smoke):
    version = deployment(path, smoke)
    reverse = int(version == "go1.26.12")
    info = json.loads((path / "run.json").read_text())
    check(info["mode"] == ("smoke" if smoke else "full") and info["gomaxprocs"] == 2
          and info["clock_ticks"] > 0 and info["platform"].startswith("Linux/")
          and (info["cpu_max"] is None or re.fullmatch(r"(max|\d+) \d+", info["cpu_max"])),
          "wrong execution environment")
    names = ["control", "outage"] if reverse else ["outage", "control"]
    check([t["trial"] for t in info["trials"]] == names + ["diagnostic"], "incomplete trials")
    summary = dict(go=version, mode=info["mode"], sha256={k: digest(path/k) for k in
                   ("build.json", "run.json", "latency.csv")})
    processes, end = set(), None
    with (path / "latency.csv").open(newline="") as f:
        reader = csv.reader(f, strict=True)
        check(next(reader) == COLUMNS, "unexpected columns")
        for trial in info["trials"]:
            start = datetime.fromisoformat(trial["started"])
            check(end is None or end <= start, "overlapping trials")
            end = datetime.fromisoformat(trial["finished"])
            check((end-start).total_seconds()*1000 + 1000 >= trial["windows"][-1]["end_ms"], "short trial")
            summary[trial["trial"]] = analyze(trial, reader, reverse, smoke, info["clock_ticks"], processes)
        check(next(reader, None) is None, "unexpected extra requests")
    summary["total"] = {k: sum(summary[n][k] for n in names+["diagnostic"])
                        for k in ("http", "committed", "rejected")}
    return summary


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("path", type=Path)
    parser.add_argument("--smoke", action="store_true")
    parser.add_argument("--write", action="store_true")
    args = parser.parse_args()
    result = report(args.path, args.smoke)
    target = args.path / "summary.json"
    text = json.dumps(result, indent=2, sort_keys=True) + "\n"
    if args.write:
        target.write_text(text)
    check(text == target.read_text(), "summary mismatch")
    print("M41", result["go"], result["mode"], result["total"], "verified")
