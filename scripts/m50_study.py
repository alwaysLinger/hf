"""M50 shared schedule and deterministic replay. No container access."""
from bisect import bisect_left
from collections import Counter
import csv
from hashlib import sha256
import json
from pathlib import Path
import re

import m49_watch

ROOT = Path(__file__).resolve().parents[1]
PLAN = ROOT/"plans/m50"
MS = 1_000_000
HOLDS = (20, 30, 50)
PHASES = (22, 73, 126, 220, 410)
BASE = "c3fa072aa933ee7a22131a5874b6473ed572ced8"
PROTOCOL = "bfb37c0cfe5414391bee99284fdeef6991183ea82fd84de688dc706529199376"


def check(ok, message):
    if not ok:
        raise ValueError("M50: "+message)


def digest(path):
    return sha256(path.read_bytes()).hexdigest()


def sources(smoke=False):
    check(smoke or re.fullmatch(r"[0-9a-f]{40}", BASE), "missing M49 baseline SHA")
    check(digest(PLAN/"protocol.md") == PROTOCOL, "changed protocol")
    return {name: digest(ROOT/"scripts"/name) for name in (
        "m50-run.py", "m50_probe.py", "m50_load.py", "m50_study.py", "m49_watch.py", "m48_watch.py",
        "m43-run.py", "m42-run.py", "m41-run.py", "m41_persistence.py", "m39-run.py")}


def batches(smoke):
    if smoke:
        return [(20, 22), (30, 126), (50, 410)]
    return [(hold, phase) for hold in HOLDS for phase in PHASES]*2


def schedule(smoke):
    orders = ["ABC"] if smoke else ["ABC", "BCA", "CAB"]
    return [(sync, mode) for i, order in enumerate(orders)
            for sync in ((True, False) if i == 1 else (False, True)) for mode in order]


def quantiles(values):
    data = sorted(values)
    check(data, "no observations")
    return {"p"+str(p): data[(len(data)*p-1)//100] for p in (50, 95, 99)}


def costs(reference, value):
    delta = value-reference
    return dict(delta_ns=delta, exceeded=delta > 10*MS and delta*10 > reference)


def series(path, anchor, duration_ms, sync):
    period = 50 if sync else 10
    count = duration_ms//period
    last, previous = -1, anchor
    elapsed, total = [], []
    with path.open(newline="") as stream:
        records = csv.reader(stream, strict=True)
        check(next(records, None) == ["seq", "scheduled_ns", "start_ns", "end_ns", "result"], "load header")
        for row in records:
            check(len(row) == 5 and all(s.isascii() and s.isdigit() for s in row), "load columns")
            seq, due, start, end, result = map(int, row)
            check(last < seq < count and due == anchor+seq*period*MS and previous <= due <= start < end and start < due+period*MS
                  and result == (4096 if sync else 7), "load timings, reply or write")
            elapsed.append(end-start)
            total.append(end-due)
            previous, last = end, seq
    check(elapsed, "empty load")
    return elapsed, total, count-len(elapsed)


def check_ports(mode, trace, port, reference):
    check(all(type(p) is int and 0 < p <= 65535 for p in (port, reference)) and port != reference,
          "invalid or duplicate client ports")
    if mode == "B":
        ports = {port, reference}
        check(all(r[3].keys() <= ports for r in trace) and any(r[3].keys() == ports for r in trace),
              "TCP observer client mismatch")
    if mode == "C":
        check(trace and all(list(r[3]) == [port] for r in trace), "FD target changed")


def gap(trace, start, end, port):
    # Exclude process startup, alignment lead time and shutdown.
    frames = [(a, b) for a, b, _, clients in trace if start <= a and b <= end and port in clients]
    edges = [(start, start), *frames, (end, end)]
    return max(y[0]-x[1] for x, y in zip(edges, edges[1:]))


def classify(trace, start, end, port, expected):
    """Only whole, unambiguous frames on the target socket can be evidence."""
    part = trace[bisect_left(trace, (start,)):bisect_left(trace, (end,))]
    inside = [clients for _, stop, _, clients in part if stop <= end]
    values = [clients[port][1] for clients in inside if port in clients]
    if values:
        return "hit" if all(v == expected for v in values) else "wrong"
    if any(isinstance(clients, m49_watch.Ambiguous) for clients in inside):
        return "ambiguous"
    return "missing" if inside else "no_frame"


def check_slot(sent, due, phase):
    check(due <= sent < due+(500-phase)*MS, "early or expired target batch")


def windows(row, seq, hold, phase, anchor, last, limit, trace, port, origin):
    due = anchor + (seq*500+phase)*MS
    check(all(type(value) is int for value in row.values()), "non-integer timing")
    check((row["seq"], row["hold_ms"], row["phase_ms"], row["due"]) ==
          (seq, hold, phase, due), "batch schedule")
    check([row[k] for k in ("before", "queued", "pending", "read", "drained", "after")] ==
          [0, 7, 7, 7, 0, 0], "unread reply or drain")
    check_slot(row["sent"], due, phase)
    check(last <= row["sent"] <= row["start"] and
          row["start"]+hold*MS <= row["stop"] <= row["idle"] and
          row["idle"]+20*MS <= row["end"] <= limit, "overlap or short hold")
    drift = [row[key+"_wall"]-row[key] for key in ("start", "stop", "idle", "end")]
    if max(drift)-min(drift) > MS or max(abs(n-origin) for n in drift) > MS:
        return "clock", "clock"
    if row["sent"]-due > 5*MS:
        return "phase", "phase"
    if trace is None:
        return "unobserved", "unobserved"
    a, b = row["start_wall"], row["idle_wall"]
    return (classify(trace, a, min(row["stop_wall"], a+hold*MS), port, 7),
            classify(trace, b, min(row["end_wall"], b+20*MS), port, 0))


def replay(folder, smoke):
    hashes, inputs = {}, sources(smoke)
    layout, cases = schedule(smoke), batches(smoke)
    duration = 500*len(cases)
    check({p.name for p in folder.iterdir()} == {f"run{i:02}" for i in range(len(layout))}, "trial inventory")
    seen, previous, identity = set(), 0, None
    summary, groups = [], {}
    for i, (sync, mode) in enumerate(layout):
        code = f"run{i:02}"
        path = folder/code
        expected = {"run.json", "ping.csv"}
        if sync:
            expected.add("sync.csv")
        if mode != "A":
            expected.add("observer.csv")
        check(path.is_dir() and not path.is_symlink() and {p.name for p in path.iterdir()} == expected,
              "files for "+code)
        for f in sorted(path.iterdir()):
            check(f.is_file() and not f.is_symlink() and f.stat().st_size < 4 << 20, "unsafe record")
            hashes[code+"/"+f.name] = digest(f)
        data = json.loads((path/"run.json").read_text())
        check(data["base"] == BASE and data["protocol"] == PROTOCOL and data["sources"] == inputs and
              data["smoke"] is smoke and data["sync"] is sync and data["mode"] == mode
              and data["index"] == i, "trial identity or input drift")
        hardware = data["system"]
        check(identity is None or identity == hardware, "machine or container changed")
        identity = hardware
        check(re.fullmatch(r"8\.0\.\d+", identity["redis"]) and
              re.fullmatch(r"sha256:[0-9a-f]{64}", identity["image"]), "Redis version or image")
        check(identity["config"] == {"appendonly": "yes", "appendfsync": "everysec", "save": ""},
              "Redis persistence mismatch")
        if not smoke:
            check(hardware["arch"] == "x86_64" and hardware["limits"]["cpu.max"] == "400000 100000"
                  and hardware["limits"]["memory.max"] == str(32 << 30) and
                  all(hardware["disk"]["queue/"+k+"_block_size"] == "4096" for k in ("physical", "logical")),
                  "formal storage and CPU limits")
        server = data["server"]
        check(re.fullmatch("[0-9a-f]{40}", server) and server not in seen, "server identity")
        seen.add(server)
        anchor, port = data["anchor"], data["client"]
        a, b = data["opened"], data["closed"]
        check(anchor-data["begin"] == 200*MS and previous < a < b and 0 < port < 65536 and b-a >= duration*MS, "window boundaries")
        previous = b
        label = ("sync" if sync else "quiet")+"-"+mode
        group = groups.setdefault(label, dict(events=[], ping=[], planned=[], sync=[], cpu=[], gaps=[],
                                              missed=0, sync_missed=0))
        trace, active, stats = None, None, None
        if mode != "A":
            trace, stats = m49_watch.read(path/"observer.csv", a, b)
            check(stats["cpu_ns"] > 0, "missing observer CPU")
            group["cpu"].append(stats["cpu_ns"])
            origin = a+(anchor-data["begin"])
            stop = origin+duration*MS
            active = [r for r in trace if origin <= r[0] and r[1] <= stop]
            check(active, "no complete frame in scheduled interval")
            stats["active_gap_ns"] = gap(active, origin, stop, port)
            group["gaps"].append(stats["active_gap_ns"])
        workload = data["workload"]
        check_ports(mode, active if mode == "B" else trace, port, workload["ping_port"])
        before, after = data["initial"], data["final"]
        delta = [y-x for x, y in zip(before, after, strict=True)]
        check(len(delta) == 9 and min(delta) >= 0, "device counters")
        timing, planned, missed = series(path/"ping.csv", anchor, duration, False)
        group["ping"].extend(timing)
        group["planned"].extend(planned)
        group["missed"] += missed
        io, skipped = [], 0
        if sync:
            io, _, skipped = series(path/"sync.csv", anchor, duration, True)
            group["sync"].extend(io)
            group["sync_missed"] += skipped
        check(workload["ping_count"] == len(timing) and workload.get("sync_count") == (len(io) if sync else None),
              "worker and CSV counts differ")
        last, last_wall = anchor, a
        for seq, ((hold, phase), row) in enumerate(zip(cases, data["events"], strict=True)):
            check(last_wall <= row["start_wall"] < row["stop_wall"] <= row["idle_wall"] < row["end_wall"] <= b,
                  "wall bounds")
            hot, idle = windows(row, seq, hold, phase, anchor, last, data["finish"], active, port, a-data["begin"])
            last, last_wall = row["end"], row["end_wall"]
            group["events"].append((hold, phase, hot, idle))
        check(data["finish"] >= anchor+duration*MS and
              abs((b-a)-(data["finish"]-data["begin"])) <= 2*MS and data["begin"] < anchor, "clock interval")
        summary.append(dict(name=code, group=label, observer=stats, counts=delta, ping=len(timing),
                            p99_ns=quantiles(timing)["p99"], skipped=missed, writes=len(io), missed_writes=skipped,
                            max_phase_delay_ns=max(r["sent"]-r["due"] for r in data["events"]),
                            max_extra_hold_ns=max(r["stop"]-r["start"]-r["hold_ms"]*MS for r in data["events"])))
    report = {}
    for label, g in groups.items():
        mode = label[-1]
        enough = (100*g["missed"] <= len(g["ping"])+g["missed"] and
                  100*g["sync_missed"] <= len(g["sync"])+g["sync_missed"])
        info = dict(ping_ns=quantiles(g["ping"]), planned_ns=quantiles(g["planned"]),
                    pings=len(g["ping"]), missed=g["missed"], writes=len(g["sync"]),
                    write_ns=quantiles(g["sync"]) if g["sync"] else None,
                    missed_writes=g["sync_missed"], cadence=enough, tested=len(g["events"]),
                    invalid_time=sum(e[2] in ("clock","phase") for e in g["events"]))
        if mode != "A":
            control = report[label[:-1]+"A"]
            c = {k: costs(control[k]["p99"], info[k]["p99"]) for k in ("ping_ns", "planned_ns")}
            cells = {}
            for hold in HOLDS:
                rows = [e for e in g["events"] if e[0] == hold]
                for phase in [None, *PHASES]:
                    batch = [r for r in rows if phase is None or r[1] == phase]
                    if not batch:
                        continue
                    hot, idle = [Counter(r[i] for r in batch) for i in (2, 3)]
                    cells[f"{hold}/{phase or 'all'}"] = dict(
                        n=len(batch), unread=dict(hot), idle=dict(idle),
                        covered=hot["hit"]+hot["wrong"], idle_covered=idle["hit"]+idle["wrong"],
                        ok=all(5*x["hit"] >= 4*len(batch) and not x["wrong"] for x in (hot, idle)))
            cpu = sum(g["cpu"])/(len(g["cpu"])*duration*MS)
            info.update(cells=cells, costs=c, core_fraction=cpu, max_gap_ns=max(g["gaps"]))
        report[label] = info
    verdict = {}
    for load in ("quiet", "sync"):
        a, b, c = (report[load+"-"+m] for m in "ABC")
        for mode, entry in (("B", b), ("C", c)):
            verdict[load+"-"+mode] = None if smoke else (
                a["cadence"] and entry["cadence"] and all(cell["ok"] for cell in entry["cells"].values())
                and not any(v["exceeded"] for v in entry["costs"].values())
                and (mode == "B" or c["core_fraction"] < b["core_fraction"]))
    return dict(base=BASE, protocol=PROTOCOL, smoke=smoke, system=identity,
                runs=summary, groups=report, qualified=verdict, sha256=hashes)
