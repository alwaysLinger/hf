"""Replay the fixed M47 crossover and calibration, with per-ID queue evidence."""
import argparse
from collections import Counter, defaultdict
import csv
from datetime import datetime
import json
from pathlib import Path
import re
import runpy
import tempfile

import m46_queues as queues
from m47_archive import unpack

ROOT = Path(__file__).resolve().parents[1]
last = runpy.run_path(str(ROOT/"scripts/m46-report.py"))
old, paired = last["old"], last["paired"]
timing = old["old"]
load, digest, quantiles, MS = (last[k] for k in ("load", "digest", "quantiles", "MS"))
BASE = "4e35ff074d1929ea9fba39fc8b03687b619650a2"
PLAN = "5c44f65cd1eb7a5a0b658066503e20d7a47fae06e46e1219dae1ceb04f3004a8"
ARMS = ("detail", "stock")
SOCKET = ("port write_start_ns write_end_ns read_start_ns read_end_ns samples "
          "errors dropped first_tx first_rx").split()
COLUMNS = last["COLUMNS"] + SOCKET
PHASES = ("pre12", "post12")


def check(ok, reason):
    if not ok:
        raise ValueError("M47: "+reason)


def deployment(path, smoke):
    detail, stock = [load(path/(a+".json")) for a in ARMS]
    ref = load(ROOT/"plans/m46/evidence/go1.26.12/r0/stock.json")
    versions = (*paired["STABLE"], "go1.28rc1") if smoke else paired["STABLE"]
    check(stock == detail and stock["go"] in versions and stock["candidate"] == BASE
          and stock["version"] == "v0.1.0-m47.0" and re.fullmatch("[0-9a-f]{64}", stock["app_sha256"])
          and all(stock[k] == ref[k] for k in ("module", "redis", "config_sha256")), "deployment")
    sources = dict(ref["sources"])
    sources.update({"entry.go.tmpl": "8eec939eeb3e44098bb2e2fca1397a69f3049b248554c3fc1fdeeca182d3688e",
                    "measure.go.tmpl": "0dd79fb9af14581e75e1d494b8b0822b40030c4f3bd1f6075aff91045b441c1e"})
    for name in ("profile.patch", "socket.patch", "socket.go.tmpl"):
        sources[name] = digest(ROOT/"src/fixtures/m47"/name)
    check(stock["sources"] == sources, "instrumented sources")
    return stock


def ordering(version, n, tick):
    first = (n+tick+int(version == "go1.27.0")) % 2
    return [(ARMS[first], 0), (ARMS[1-first], 0)]


def socket_record(reader, event, mid, enabled):
    fields = [event[k] for k in SOCKET]
    if not enabled:
        check(not any(fields), "unexpected socket probe")
        return None
    port, a, b, c, d, count, errors, dropped, tx, rx = fields
    length = event["finish_ns"]
    check(0 < port <= 65535 and 0 < a <= b <= c <= d <= length, "socket timing")
    check(1 <= count <= 512 and min(errors, dropped, tx, rx) >= 0 and
          (dropped == 0 or count == 512) and max(tx, rx) < 2**32, "socket counters")
    if length < 15*MS:
        return None
    samples, gaps = [], []
    previous = 0
    for i in range(count):
        record = old["read_record"](reader, ["begin", "end", "tx", "rx"], mid)
        left, right, outq, inq = record.values()
        check(max(b, previous) <= left <= right <= d and 0 <= min(outq, inq)
              and max(outq, inq) < 2**32, "sample outside socket interval")
        if not i:
            check(right <= c and (tx, rx) == (outq, inq), "first sample")
        samples.append((left, right, outq, inq))
        gaps.append(left-previous)
        previous = right
    gaps.append(length-previous)
    return dict(n=count, port=port, errors=errors, dropped=dropped, max_gap_ns=max(gaps),
                tx=max(s[2] for s in samples), rx=max(s[3] for s in samples),
                intervals_ns=dict(to_write=a, write=b-a, to_read=c-b, read=d-c, returned=length-d),
                samples=samples)


def profile(arm, row, event, timeline):
    if arm == "stock":
        last["connection"](row, event)
        return
    check(not any(event[k] for k in last["COLUMNS"][-7:]), "unexpected connection split")
    mid = row["id"]
    fields = old["read_record"](timeline, timing["FIELDS"], mid)
    costs = timing["intervals"](fields, (row["job_us"]+1)*1000, mid)
    check(fields["lock_ns"]+row["wait_ns"] <= fields["dispatch_start_ns"]
          and costs["inbox"] == row["inbox_ns"] and costs["ack"] >= row["ack_ns"]
          and costs["finish"] >= event["finish_ns"], "nested intervals")
    costs["wait"] = row["wait_ns"]
    costs["http"] = row["job_us"]*1000-fields["handler_ns"]
    costs["gaps"] = row["job_us"]*1000-sum(costs.values())
    check(costs["gaps"] >= 0, "overlapping intervals")
    row.update(costs=costs, rest=row["parts"]["rest"])
    row["parts"].update({"timeline_"+k: v for k, v in timing["split"](row).items()})


def pulse_counts(series, start, end):
    # Use the same open overlap test as M45's peak calculation. The entire
    # sampled interval, including both endpoints, must fit to count as inside.
    spans = [(t, t+length) for t, length in series if t < end and t+length > start]
    return dict(n=len(spans), inside=sum(start <= a and b <= end for a, b in spans))


def classify(call, trace, socket, pulses):
    start, end = call["interval"]
    margin = abs(end-start-call["finish_ns"])+2000
    call["queues"] = call["pulse_counts"] = None
    if margin <= MS:
        call["queues"] = queues.overlap(trace, start, end)
        call["pulse_counts"] = {k: pulse_counts(seq, start, end) for k, seq in pulses.items()}
    if not socket:
        return
    samples = socket.pop("samples")
    # The first sample is synchronous. Separate it from later observations
    # and from samples well inside a lower bound on either side of execution.
    socket["later"] = len(samples)-1
    socket["first"] = samples[0]
    socket["last"] = samples[-1]
    socket["later_tx"] = max((s[2] for s in samples[1:]), default=None)
    socket["later_rx"] = max((s[3] for s in samples[1:]), default=None)
    socket["after5"] = sum(s[0] >= 5*MS for s in samples)
    socket["sides"] = {}
    if call["bounds"]:
        for side in ("before", "after"):
            lower = call["bounds"][side][0]
            a, b = (0, lower) if side == "before" else (call["finish_ns"]-lower, call["finish_ns"])
            inside = [s for s in samples if a <= s[0] and s[1] <= b]
            socket["sides"][side] = dict(n=len(inside), tx=max((s[2] for s in inside), default=None),
                                         rx=max((s[3] for s in inside), default=None))
    call["socket"] = socket


def collect(path, windows, arms, anchors, enabled, *, per_cycle=False):
    def label(w):
        return f"c{w['cycle']}/{w['window']}" if per_cycle else w["window"]

    check(list(anchors) == [label(w) for w in windows if w["window"] != "offline"],
          "online clock inventory")
    counts, metrics = Counter(), {}
    slow, common = [], []
    with ((path/"events.csv").open(newline="") as events, (path/"timeline.csv").open(newline="") as timeline,
          (path/"samples.csv").open(newline="") as samples):
        reader, hooks, series = [csv.reader(s, strict=True) for s in (events, timeline, samples)]
        check(next(reader, []) == ["id", *COLUMNS], "event columns")
        check(next(hooks, []) == ["id", *timing["FIELDS"]], "timeline columns")
        check(next(series, []) == ["id", "begin_ns", "end_ns", "tx", "rx"], "sample columns")
        for w in windows:
            n, phase = w["cycle"], w["window"]
            if phase == "offline":
                continue
            key = label(w)
            stamps = anchors[key]
            origins, pulses, stats = old["probes"](path/(key+".csv"), w, stamps)
            trace, q = queues.read(path/(key+"-queues.csv"), stamps[0][1], stamps[1][1])
            check(all(s["n"] >= w["seconds"]*10 for s in stats.values()) and q["inside"] >= w["seconds"]*4,
                  "insufficient sampling")
            metrics[key] = dict(pulses=stats, queues=q, clock_width_ns=origins[1]-origins[0],
                                  signed_residuals={}, drift={})
            sockets = {}
            groups = [(b, a) for a in ARMS for b in arms[n, phase, a, 0]]
            for burst, arm in sorted(groups, key=lambda x: (x[0]["tick"], x[0]["position"])):
                for i, row in enumerate(burst["rows"]):
                    mid = f"c{n}-{arm}-0-{phase}-{burst['tick']:06d}-{i:02d}"
                    row["id"] = mid
                    event = old["read_record"](reader, COLUMNS, mid)
                    old["observe"](row, event, burst, origins, pulses)
                    profile(arm, row, event, hooks)
                    check(int(event["reset_ns"] > 0)+int(event["connect_ns"] > 0) == 1, "open or reset")
                    record = socket_record(series, event, mid, enabled)
                    if record:
                        sockets[mid] = record
                    counts["finish"] += 1
                    counts["timeline"] += int(arm == "detail")
                    counts["connected"] += int(event["connect_ns"] > 0)
                    counts["reset"] += int(event["reset_ns"] > 0)
                    counts["socket"] += int(event["samples"] > 0)
                    for k in ("samples", "errors", "dropped"):
                        counts[k] += event[k]
                    if row["uncertain"]:
                        metrics[key]["signed_residuals"][mid] = row["parts"]["remainder"]
                    if abs(row["skew"])+2000 > MS:
                        metrics[key]["drift"][mid] = row["skew"]
            # Classify before discarding the pulse series for this window.
            calls, overlaps = old["stalls"]({k: bs for k, bs in arms.items() if k[:2] == (n, phase)})
            for call in calls:
                classify(call, trace, sockets[call["id"]] if enabled else None, pulses)
            slow.extend(calls)
            common.extend(overlaps)
        check(all(next(s, None) is None for s in (reader, hooks, series)), "extra events")
    return counts, metrics, slow, common


def resources(windows, arm):
    stats = old["resources"](windows, arm)
    pools = [s["pools"]["0"] for w in windows for s in w["samples"] if s["arm"] == arm]
    closed = pools[-1]["MaxIdleClosed"]-pools[0]["MaxIdleClosed"]
    check(closed > 0 and all(p["MaxLifetimeClosed"] == p["MaxIdleTimeClosed"] == 0 for p in pools),
          "idle policy witness")
    return dict(**stats, closed=closed, idle_final=pools[-1]["Idle"])


def costs(batches, ticks, hz):
    rows = [r["parts"] for b in batches for r in b["rows"]]
    return dict(n=len(rows), job_us=quantiles([p["job"]//1000 for p in rows]),
                finish_ns=quantiles([p["finish"] for p in rows]), ticks=ticks,
                cpu_ns=ticks*10**9//(hz*len(rows)))


def calibration(trials, groups, hz):
    results = {}
    for arm in ARMS:
        def aggregate(enabled):
            ticks = sum(t["costs"][arm]["ticks"] for t in trials if t["enabled"] == enabled)
            return costs(groups[enabled, arm], ticks, hz)
        off, on = aggregate(False), aggregate(True)
        contrast = old["compare"](groups[False, arm], groups[True, arm], 10)
        directions = []
        for i, j in ([(0, 1), (3, 2)] if len(trials) == 4 else [(0, 1)]):
            a, b = [trials[r]["costs"][arm] for r in (i, j)]
            directions.append(dict(off=i, on=j, job_p99_us=b["job_us"]["p99"]-a["job_us"]["p99"],
                                   finish_p99_ns=b["finish_ns"]["p99"]-a["finish_ns"]["p99"],
                                   cpu_ns=b["cpu_ns"]-a["cpu_ns"]))
        results[arm] = dict(off=off, on=on, contrast=contrast, directions=directions)
    return results


def tail_batches(stages):
    # Preserve the rank concentration in each short calibration. Every row
    # stays in the primary comparison, even when one burst dominates.
    values = [(r["parts"]["job"], r["id"], phase, b["tick"], r["parts"])
              for phase, batches in stages.items() for b in batches for r in b["rows"]]
    ranked = sorted(values, reverse=True)[:(len(values)+99)//100]
    return dict(ids=[r[1] for r in ranked], mean_ns=old["means"]([r[-1] for r in ranked]),
                batches=dict(Counter(f"{r[2]}/{r[3]}" for r in ranked)))


def without(parts):
    # The same request supplies both the total and the subtracted duration.
    # Re-rank after subtraction. Neither this nor a burst association is causal.
    reduced = {key: quantiles([p["job"]-p[key] for p in parts])["p99"]
               for key in ("wait", "inbox", "connect", "begin", "body", "commit", "finish", "ack", "rest")}
    reduced["other"] = quantiles([p["job"]-p["rest"]+p["finish"] for p in parts])["p99"]
    return reduced


def window(batches):
    stats = old["window"](batches)
    stats["without_ns"] = without([r["parts"] for b in batches for r in b["rows"]])
    return stats


def exploratory(batches, tail):
    # Identified after inspection. Never used by the protocol decision.
    # Count tail IDs individually, but host events just once per batch.
    def inside(b):
        return 90 <= b["tick"] < 150
    def describe(selected):
        sync = [max(b["bin_max_ps"], b["redo_max_ps"]) > 20*10**9 for b in selected]
        slow = [max(r["job_us"] for r in b["rows"]) > 50_000 for b in selected]
        return dict(n=len(selected), slow=sum(slow), sync=sum(sync),
                    both=sum(a and b for a, b in zip(sync, slow, strict=True)))
    keep = [b for b in batches if not inside(b)]
    jobs = [r["job_us"] for b in keep for r in b["rows"]]
    counts = Counter(b["tick"]//30 for b in tail)
    return dict(buckets=[counts[i] for i in range(9)], remaining=len(jobs),
                p99_us=quantiles(jobs)["p99"], inside=describe([b for b in batches if inside(b)]),
                outside=describe(keep))


def pooled(batches):
    items = [(r["parts"], r["id"], b) for b in batches for r in b["rows"]]
    items.sort(key=lambda item: (item[0]["job"], item[1]), reverse=True)
    tail = items[:(len(items)+99)//100]
    parts = [p for p, _, _ in items]
    tail_batches = {id(b): b for _, _, b in tail}.values()
    def host(bs):
        return dict(n=len(bs), throttled=sum(b["throttled_us"] > 0 for b in bs),
                    gc=sum(b["gc"] > 0 for b in bs), wait=sum(b["pool_waits"] for b in bs),
                    **{k: quantiles([b[k] for b in bs]) for k in ("bin_max_ps", "redo_max_ps", "cpu_us")})
    return dict(n=len(parts), job_us=quantiles([p["job"]//1000 for p in parts]),
                finish_ns=quantiles([p["finish"] for p in parts]), connected=sum(p["connect"] > 0 for p in parts),
                without_ns=without(parts), tail=len(tail), mean_ns=old["means"]([p for p, _, _ in tail]),
                batches=host(batches), tail_batches=host(tail_batches),
                exploratory=exploratory(batches, [b for _, _, b in tail]))


def combine(trials, groups):
    combined, profiles = [], []
    for group in ("outage", "control"):
        for arm in ARMS:
            pair = [groups[group, arm, phase] for phase in PHASES]
            alerts = [t["number"] for t in trials if t["group"] == group and t["cases"][arm]["exceeded"]]
            combined.append(dict(group=group, arm=arm, alerts=alerts, repeated=len(alerts) >= 2,
                                 pre=pooled(pair[0]), post=pooled(pair[1]), **old["compare"](*pair, 10)))
        for phase in PHASES:
            pair = [groups[group, arm, phase] for arm in ARMS]
            profiles.append(dict(group=group, phase=phase, **old["compare"](*pair, 10)))
    return combined, profiles


def coverage(trials):
    calls = [s for t in trials for s in t["stalls"]]
    def summarize(rows):
        ports = [s["queues"] for s in rows if s["queues"] is not None]
        sockets = [s["socket"] for s in rows]
        matched = sum(s["n"] > 0 for s in sockets)
        return dict(n=len(rows), unaligned=len(rows)-len(ports),
                    port_overlap=sum(q["n"] > 0 for q in ports), port_inside=sum(q["inside"] > 0 for q in ports),
                    socket_inside=matched, repeated_sample=sum(s["later"] > 0 for s in sockets),
                    after5=sum(s["after5"] > 0 for s in sockets),
                    max_gap_ns=max((s["max_gap_ns"] for s in sockets), default=None),
                    largest=dict(Counter(s["largest"] for s in rows)),
                    target=10*matched >= 9*len(rows) if rows else None)
    return dict(all=summarize(calls), to30=summarize([s for s in calls if s["finish_ns"] <= 30*MS]),
                over30=summarize([s for s in calls if s["finish_ns"] > 30*MS]))


def review(smoke, bounded, interference, target, totals, combined):
    if smoke:
        return "smoke only"
    if (not bounded or interference or target is False or totals["errors"] or totals["dropped"]
            or any(c["exceeded"] or c["alerts"] for c in combined)):
        return "hold"
    return "coverage unknown" if target is None else "within protocol"


def layout(version, smoke, name):
    number = int(name[1:])
    calibrating = name.startswith("k")
    n = int(version != "go1.27.0") if calibrating else number
    enabled = not calibrating or number in (1, 2)
    plan = list(paired["plan"](version, smoke))[4*n:4*n+4]
    if calibrating and not smoke:
        plan = [(n, phase, s, workers) for (_, phase, _, workers), s in zip(plan, (12, 8, 8, 12), strict=True)]
    offline = plan[1][1] == "offline"
    if smoke:
        counts = (1280, 320-96*offline, 192*offline, 16, 32)
    elif calibrating:
        counts = (3328, 832, 0, 40, 80)
    else:
        counts = (54528, 13632-192*offline, 384*offline, 608, 1216)
    return n, enabled, plan, counts


def report(folder, smoke):
    check(digest(ROOT/"plans/m47/protocol.md") == PLAN, "protocol changed")
    names = [f"k{i}" for i in range(2 if smoke else 4)]+[f"r{i}" for i in range(2 if smoke else 6)]
    check({p.name for p in folder.iterdir()} == set(names), "trial inventory")
    build = deployment(folder/"k0", smoke)
    v = build["go"]
    trials, calibrations, hashes, processes = [], [], {}, set()
    groups, controls, totals, controls_total = defaultdict(list), defaultdict(list), Counter(), Counter()
    hardware, previous = None, None
    for name in names:
        path = folder/name
        check(deployment(path, smoke) == build, "different binaries")
        n, enabled, plan, counts = layout(v, smoke, name)
        run, clocks = load(path/"run.json"), load(path/"clocks.json")
        check(clocks["reference"] == n and clocks["idle_image"] == run["images"][1], "control")
        config = {k: run[k] for k in ("disk", "limits", "images", "mysql", "clock_ticks", "platform", "gomaxprocs")}
        config["redis_version"] = run["windows"][0]["before"]["redis_version"]
        check(not hardware or config == hardware, "hardware or service drift")
        hardware = config
        if not smoke:
            disk = config["disk"]
            check(disk["queue/logical_block_size"] == disk["queue/physical_block_size"] == "4096", "storage")
        start, end = [datetime.fromisoformat(run[k]) for k in ("started", "finished")]
        check(start < end and (previous is None or previous < start), "overlapping trials")
        previous = end
        windows, arms, total, _, delays = paired["read_run"](path, smoke, v, ARMS, plan, ordering, counts)
        servers = [w["before"] for w in windows if w["before"]]
        check(re.fullmatch(r"8\.0\.\d+", config["redis_version"]) and all(
              s["run_id"] not in processes and s["redis_version"] == config["redis_version"] for s in servers),
              "reused Redis or version")
        processes.update(s["run_id"] for s in servers)
        observed, probes, slow, common = collect(path, windows, arms, clocks["anchors"], enabled)
        check(total["committed"] == observed["finish"] == observed["connected"]+observed["reset"]
              == 2*observed["timeline"] and observed["socket"] == total["committed"]*enabled, "coverage")
        usage = {arm: resources(windows, arm) for arm in ARMS}
        trial = dict(name=name, number=n, enabled=enabled, started=run["started"], finished=run["finished"],
                     probes=probes, stalls=slow, common=common, resources=usage, total=total, observed=dict(observed),
                     lateness_ms=dict(**quantiles(delays), peak=max(delays), over_slot=sum(d >= 500 for d in delays)))
        calibrating = name.startswith("k")
        sums = controls_total if calibrating else totals
        sums.update(total)
        sums.update(observed)
        group = "outage" if plan[1][1] == "offline" else "control"
        cases = {}
        for arm in ARMS:
            stages = {phase: bs for (_, phase, a, _), bs in arms.items() if a == arm and phase != "offline"}
            if calibrating:
                batches = [b for bs in stages.values() for b in bs]
                controls[enabled, arm].extend(batches)
                cases[arm] = costs(batches, sum(usage[arm]["ticks"].values()), config["clock_ticks"])
                cases[arm]["tail"] = tail_batches(stages)
            else:
                pair = [stages[p] for p in PHASES]
                cases[arm] = dict(windows={p: window(bs) for p, bs in stages.items()},
                                  **old["compare"](*pair, 20))
                for phase in PHASES:
                    groups[group, arm, phase].extend(stages[phase])
        if calibrating:
            calibrations.append(dict(**trial, costs=cases))
        else:
            trials.append(dict(**trial, group=group, cases=cases))
        expected = {"detail.json", "stock.json", "run.json", "clocks.json", "events.csv", "latency.csv",
                    "bursts.csv", "timeline.csv", "samples.csv"}
        expected.update(phase+suffix for phase in probes for suffix in (".csv", "-queues.csv"))
        check({p.name for p in path.iterdir()} == expected, "file inventory")
        for filename in sorted(expected):
            hashes[f"{name}/{filename}"] = digest(path/filename)
    combined, profiles = combine(trials, groups)
    baseline = calibration(calibrations, controls, hardware["clock_ticks"])
    interference = any(s["contrast"]["exceeded"] for s in baseline.values())
    bounded = all(r["bounded"] for t in trials for r in t["resources"].values())
    cov = coverage(trials)
    return dict(go=v, candidate=BASE, protocol=PLAN, mode="smoke" if smoke else "full", total=dict(totals),
                hardware=hardware, calibration_total=dict(controls_total), calibration=baseline,
                interference=interference, calibrations=calibrations, combined=combined, profiles=profiles,
                bounded=bounded, coverage=cov, trials=trials, sha256=hashes,
                review=review(smoke, bounded, interference, cov["all"]["target"], totals, combined))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    parser.add_argument("--smoke", action="store_true")
    parser.add_argument("--write", action="store_true")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as work:
        unpack(args.folder/"data", Path(work))
        data = report(Path(work), args.smoke)
    target = args.folder/"summary.json"
    raw = json.dumps(data, indent=2)+"\n"
    if args.write:
        target.write_text(raw)
    check(raw == target.read_text(), "summary mismatch")
    print("M47", data["go"], data["mode"], data["total"], "verified", data["review"])
