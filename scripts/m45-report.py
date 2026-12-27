"""Verify isolated M45 trials and align client, server and control measurements."""
import argparse
from bisect import bisect_left
from collections import Counter, defaultdict
import csv
from datetime import datetime
import json
from pathlib import Path
import re
import runpy

ROOT = Path(__file__).resolve().parents[1]
old = runpy.run_path(str(ROOT/"scripts/m44-report.py"))
paired = old["paired"]
digest, quantiles, exceeds = (paired[k] for k in ("digest", "quantiles", "exceeds"))
ARMS = ("plain", "detail")
PULSES = ("redis", "idle", "wake")
BASE = "339ebe819019cee9c9be518d11b87c1e6236a6e0"
PLAN = "644f5ea56d6207b5b61baf6b139568af28b38b5ffb6e6dde4d788ea0c3c1643a"
OPERATIONS = ("receipt", "lock", "write", "mark")
COLUMNS = ["start_ns", "end_ns", "finish_ns", "count", "connect_ns", "reset_ns",
           *(op+key for op in OPERATIONS for key in ("_ns", "_prepare_ns")), "monitor_us", "execute_us"]
MS = 1_000_000


def check(ok, msg):
    if not ok:
        raise ValueError("M45: "+msg)


def load(path):
    return json.loads(path.read_bytes())


def deployment(folder, smoke):
    plain, detail = [load(folder/(arm+".json")) for arm in ARMS]
    check(plain == detail and plain["candidate"] == BASE and plain["version"] == "v0.1.0-m45.0"
          and plain["module"] == "github.com/hyperf/hyperf-go" and plain["redis"] == "v9.17.3"
          and plain["go"] in ((*paired["STABLE"], "go1.28rc1") if smoke else paired["STABLE"]),
          "deployment mismatch")
    # These hashes identify the actual template contents after the three overlays.
    sources = {"entry.go.tmpl": "5748799f600119aee452466ba7da4eac2e043a4b4fd0d2ad19244e5a7534d2a5",
               "measure.go.tmpl": "38b56c97361ea5995c01a5c06831b0897e4d0b9f5341e30fc62a94d5dad81051",
               "probe.go.tmpl": "2e89fdccbe72440266365975129667ea95740b91b06026a08d2f53b1cdcabee6",
               "timeline.go.tmpl": "a75d0ac614caf2016b3da21e01d0d8ef2c6ccb4f623d50d65bfac41c3f68bcb7",
               "partitions.go": digest(ROOT/"src/queue/partitions.go")}
    for phase, name in (("m43", "instrument.patch"), ("m44", "timeline.patch"),
                        ("m45", "observe.patch"), ("m45", "observe.go.tmpl")):
        sources[name] = digest(ROOT/"src/fixtures"/phase/name)
    config = load(ROOT/"plans/m44/evidence/go1.26.12/plain.json")["config_sha256"]
    check(plain["sources"] == sources and plain["config_sha256"] == config and
          re.fullmatch("[a-f0-9]{64}", plain["app_sha256"]), "build input")
    return plain


def endpoints(first, last):
    # The wall clock is read between two calls to the monotonic clock.
    return min(x[1]-x[2] for x in (first, last)), max(x[1]-x[0] for x in (first, last))


def probes(path, w, stamps):
    first, last = stamps
    check(all(0 <= a <= b and wall > 0 for a, wall, b in stamps) and
          first[2]//MS <= w["start_ms"] < w["end_ms"] <= last[0]//MS and first[1] < last[1],
          "clock boundaries")
    origins = endpoints(first, last)
    series = {k: [] for k in PULSES}
    with path.open(newline="") as stream:
        data = csv.reader(stream, strict=True)
        check(next(data, []) == ["source", "start_ns", "elapsed_ns"], "probe columns")
        for source, raw, span in data:
            check(source in series, "probe kind")
            t, length = int(raw), int(span)
            seq = series[source]
            check(length >= (0 if source == "wake" else 1) and (not seq or t > seq[-1][0]), "probe timing")
            seq.append((t, length))
    stats = {}
    for name, seq in series.items():
        check(seq and first[1]-1_000*MS <= seq[0][0] <= first[1]+1_000*MS and
              last[1]-1_000*MS <= seq[-1][0] <= last[1]+1_000*MS and len(seq) >= 2, "probe window")
        gaps = [b[0]-a[0] for a, b in zip(seq, seq[1:])]
        durations = [x[1] for x in seq]
        stats[name] = dict(n=len(seq), max_gap_ns=max(gaps), peak_ns=max(durations),
                           over5=sum(x > 5*MS for x in durations), **quantiles(durations))
    return origins, series, stats


def overlap(seq, begin, end):
    # A pulse started before the command may still be in progress.
    i = max(0, bisect_left(seq, (begin,))-1)
    values = []
    while i < len(seq) and seq[i][0] < end:
        t, length = seq[i]
        if t+length > begin:
            values.append(length)
        i += 1
    return max(values, default=None)


def read_record(reader, names, mid):
    raw = next(reader, [])
    check(len(raw) == len(names)+1 and raw[0] == mid, "message order "+mid)
    return dict(zip(names, map(int, raw[1:]), strict=True))


def sql_parts(row, event):
    before = row["until_begin_ns"]
    connect, reset = event["connect_ns"], event["reset_ns"]
    check(connect+reset <= before, "connection callbacks")
    result = dict(connect=connect, reset=reset, other_before=before-connect-reset,
                  begin=row["begin_ns"], body=row["body_ns"], commit=row["commit_ns"])
    starts = [event[op+"_ns"] for op in OPERATIONS]+[row["body_ns"]]
    result["body_entry"] = starts[0]
    for op, left, right in zip(OPERATIONS, starts[:-1], starts[1:], strict=True):
        prepare = event[op+"_prepare_ns"]
        check(0 < left < right and 0 < prepare <= right-left, "statement order")
        result[op] = right-left
        result[op+"_prepare"] = prepare
    return result


def observe(row, event, burst, origins, series):
    a, b, length = (event[k] for k in ("start_ns", "end_ns", "finish_ns"))
    check(min(event.values()) >= 0 and event["count"] == 1 and 0 < length <= old["residual"](row)+1000,
          "finish duration")
    check(a < b and b-a <= (row["job_us"]+1)*1000, "wall clock drift")
    row["skew"] = b-a-length
    check(origins[0]+(burst["start_ms"]-1)*MS <= a < b <= origins[1]+(burst["end_ms"]+2)*MS,
          "wrong observation batch")
    before = event["monitor_us"]*1000-a
    execute = event["execute_us"]*1000
    after = b-a-before-execute
    # MONITOR timestamps a point inside execution. The elapsed server time
    # may include work before that point. Check the point and duration
    # independently, and keep the signed residual for auditing overlaps.
    check(-1000 <= before <= b-a+1000 and execute <= min(length, b-a)+1000, "server outside call")
    row["parts"] = dict(job=row["job_us"]*1000, wait=row["wait_ns"], inbox=row["inbox_ns"],
                        ack=row["ack_ns"], rest=old["residual"](row), finish=length,
                        to_monitor=before, server=execute, remainder=after, **sql_parts(row, event))
    row["uncertain"] = min(before, after) < 0
    row["interval"] = a, b
    if length > 20*MS:
        aligned = abs(row["skew"])+2000 <= MS
        row["probes"] = {name: overlap(seq, a, b) if aligned else None for name, seq in series.items()}


def collect(path, windows, arms, clock):
    phases = [w["window"] for w in windows if w["window"] != "offline"]
    check(list(clock["anchors"]) == phases, "clock windows")
    metrics, totals = {}, Counter()
    with (path/"events.csv").open(newline="") as source, (path/"timeline.csv").open(newline="") as hooks:
        events, timeline = csv.reader(source, strict=True), csv.reader(hooks, strict=True)
        check(next(events, []) == ["id", *COLUMNS], "event columns")
        check(next(timeline, []) == ["id", *old["FIELDS"]], "timeline columns")
        for w in windows:
            n, phase = w["cycle"], w["window"]
            if phase == "offline":
                continue
            stamps = clock["anchors"][phase]
            origins, series, stats = probes(path/(phase+".csv"), w, stamps)
            metrics[phase] = dict(samplers=stats, clock_width_ns=origins[1]-origins[0], overlaps={}, drift={})
            batches = [(batch, arm, cap) for (cycle, window, arm, cap), group in arms.items()
                       if window == phase for batch in group]
            for burst, arm, cap in sorted(batches, key=lambda x: (x[0]["tick"], x[0]["position"])):
                for i, row in enumerate(burst["rows"]):
                    mid = f"c{n}-{arm}-{cap}-{phase}-{burst['tick']:06d}-{i:02d}"
                    row["id"] = mid
                    event = read_record(events, COLUMNS, mid)
                    observe(row, event, burst, origins, series)
                    totals["finish"] += 1
                    totals["uncertain"] += int(row["uncertain"])
                    if row["uncertain"]:
                        metrics[phase]["overlaps"][mid] = row["parts"]["remainder"]
                    if abs(row["skew"]) > MS:
                        metrics[phase]["drift"][mid] = row["skew"]
                    totals["connected"] += int(event["connect_ns"] > 0)
                    totals["reset"] += int(event["reset_ns"] > 0)
                    if arm == "detail":
                        fields = read_record(timeline, old["FIELDS"], mid)
                        costs = old["intervals"](fields, (row["job_us"]+1)*1000, mid)
                        check(fields["lock_ns"]+row["wait_ns"] <= fields["dispatch_start_ns"]
                              and costs["inbox"] == row["inbox_ns"] and costs["ack"] >= row["ack_ns"]
                              and costs["finish"] >= event["finish_ns"], "nested intervals")
                        totals["timeline"] += 1
        check(next(events, None) is None and next(timeline, None) is None, "trailing observations")
    return metrics, totals


def resources(windows, arm):
    series = [s for w in windows for s in w["samples"] if s["arm"] == arm]
    first = next(s for s in reversed(windows[0]["samples"]) if s["arm"] == arm)
    growth = series[-1]["heap_objects"]-first["heap_objects"]
    return dict(n=len(series), growth=growth, bounded=growth < 1024,
                peak={k: max(s[k] for s in series) for k in paired["prior"]["RESOURCES"]},
                ticks={k: series[-1][k]-series[0][k] for k in ("user_ticks", "sys_ticks")})


def means(rows):
    return {k: sum(r[k] for r in rows)//len(rows) for k in rows[0]}


def window(group):
    # Preserve the tail by total client time, including its statement costs.
    ranked = sorted(((r["job_us"], b["tick"], i, r) for b in group
                     for i, r in enumerate(b["rows"])), reverse=True)
    tail = ranked[:(len(ranked)+99)//100]
    ticks = {item[1] for item in tail}
    selected = [item[3] for item in tail]
    scores = [r["parts"] for r in selected]
    jobs = [item[0] for item in ranked]
    finish = [r["parts"]["finish"] for _, _, _, r in ranked]
    server = [r["parts"]["server"] for _, _, _, r in ranked]
    host = ("bin_max_ps", "redo_max_ps", "pool_waits", "pool_ns", "gc", "pause_ns", "throttled_us")
    slow = [b for b in group if b["tick"] in ticks]
    return dict(n=len(jobs), job_us=quantiles(jobs), finish_ns=quantiles(finish), server_ns=quantiles(server),
                peak_us=max(jobs), p99_id=ranked[len(jobs)//100][3]["id"],
                tail_ids=[r["id"] for r in selected], mean_ns=means(scores), tail_batches=len(slow),
                tail_host={k: sum(b[k] for b in slow) for k in host},
                window_host={k: sum(b[k] for b in group) for k in host})


def boundaries(monitor, execute, duration, margin=0):
    # Place the execution interval inside the client call with MONITOR
    # somewhere inside execution. Widen nominal bounds for clock precision.
    left = max(0, monitor-execute)
    right = min(monitor, duration-execute)
    if left > right or margin > MS:
        return None, "unknown"

    def widen(a, b):
        return max(0, a-margin), min(duration, b+margin)
    ranges = {"before": widen(left, right), "server": widen(execute, execute),
              "after": widen(duration-execute-right, duration-execute-left)}
    for key, (low, _) in ranges.items():
        if all(low > high for other, (_, high) in ranges.items() if other != key):
            return ranges, key
    return ranges, "unknown"


def stalls(arms):
    rows, common = [], []
    for (_, phase, arm, cap), group in arms.items():
        for batch in group:
            slow = [r for r in batch["rows"] if "probes" in r]
            for r in slow:
                p = r["parts"]
                start, end = r["interval"]
                skew = abs(end-start-p["finish"])
                bounds, largest = boundaries(p["to_monitor"], p["server"], end-start, skew+2000)
                rows.append(dict(id=r["id"], bounds=bounds, largest=largest, arm=arm, cap=cap,
                                 phase=phase, tick=batch["tick"], slot=r["slot"],
                                 interval=r["interval"], probes=r["probes"], uncertain=r["uncertain"],
                                 finish_ns=p["finish"], to_monitor_ns=p["to_monitor"],
                                 execute_ns=p["server"], remainder_ns=p["remainder"]))
            # At least 5 ms of common in-flight time, not just the same batch.
            best = (1, 0)
            aligned = [x for x in slow if abs(x["interval"][1]-x["interval"][0]-x["parts"]["finish"])+2000 <= MS]
            for r in aligned:
                start = r["interval"][0]
                together = [x for x in aligned if x["interval"][0] <= start and x["interval"][1] >= start+5*MS]
                slots = len({x["slot"] for x in together})
                if slots < 2:
                    continue
                key = slots, min(x["interval"][1] for x in together)-start
                if key > best:
                    best = key
                    ids = sorted(x["id"] for x in together)
            if best[0] >= 2:
                common.append(dict(slots=best[0], ns=best[1], ids=ids))
    return rows, common


def compare(before, after, limit):
    change = paired["contrast"](before, after)
    return dict(**change, exceeded=exceeds(change, limit))


def summarize(arms, run, number, windows):
    group = "outage" if windows[1]["window"] == "offline" else "control"
    cases = []
    for arm in ARMS:
        for cap in (0, 8):
            groups = {phase: batches for (n, phase, a, k), batches in arms.items()
                      if a == arm and k == cap and phase != "offline"}
            cases.append(dict(arm=arm, cap=cap, **compare(groups["pre12"], groups["post12"], 20),
                              windows={phase: window(bs) for phase, bs in groups.items()}))
    slow, common = stalls(arms)
    return dict(number=number, group=group, started=run["started"], finished=run["finished"],
                cases=cases, stalls=slow, common=common, resources={a: resources(windows, a) for a in ARMS})


def combine(trials, values):
    combined = []
    for group in ("outage", "control"):
        for arm in ARMS:
            for cap in (0, 8):
                pair = [values[group, arm, cap, phase] for phase in ("pre12", "post12")]
                change = compare(*pair, 10)
                alerts = [r["number"] for r in trials if r["group"] == group
                          for c in r["cases"] if c["arm"] == arm and c["cap"] == cap and c["exceeded"]]
                quant = [quantiles([r["job_us"] for b in section for r in b["rows"]]) for section in pair]
                combined.append(dict(group=group, arm=arm, cap=cap, alerts=alerts, repeated=len(alerts) >= 2,
                                     pre95=quant[0]["p95"], post95=quant[1]["p95"], **change))
    return combined


def report(folder, smoke):
    check(digest(ROOT/"plans/m45/protocol.md") == PLAN, "changed protocol")
    build = deployment(folder/"r0", smoke)
    v = build["go"]
    reference = 5 if v == "go1.27.0" else 3
    phases = list(paired["plan"](v, smoke))
    trials, hashes = [], {}
    hardware, previous = None, None
    grouped = defaultdict(list)
    totals, processes = Counter(), set()
    check({p.name for p in folder.iterdir() if p.is_dir()} ==
          {f"r{i}" for i in range(2 if smoke else 6)}, "trial inventory")
    for n in range(2 if smoke else 6):
        path = folder/f"r{n}"
        check(deployment(path, smoke) == build, "build changed across repeats")
        run, clocks = load(path/"run.json"), load(path/"clocks.json")
        check(clocks["reference"] == reference and clocks["idle_image"] == run["images"][1],
              "control deployment")
        config = {k: run[k] for k in ("disk", "limits", "images", "mysql", "clock_ticks", "platform", "gomaxprocs")}
        check(not hardware or config == hardware, "host or service drift")
        hardware = config
        start, end = [datetime.fromisoformat(run[k]) for k in ("started", "finished")]
        check(start < end and (previous is None or start > previous), "overlapping trials")
        previous = end
        schedule = phases[4*n:4*n+4]
        offline = schedule[1][1] == "offline"
        counts = ((1280, 320-96*offline, 192*offline, 16, 32) if smoke else
                  (54528, 13632-192*offline, 384*offline, 608, 1216))
        windows, arms, total, _, delays = paired["read_run"](
            path, smoke, v, ARMS, schedule, lambda ver, _, tick: old["ordering"](ver, reference, tick), counts)
        totals.update(total)
        servers = {w["before"]["run_id"] for w in windows if w["before"]}
        check(not servers.intersection(processes) and all(
            re.fullmatch(r"8\.0\.\d+", w["before"]["redis_version"]) for w in windows if w["before"]),
              "reused Redis or wrong version")
        processes.update(servers)
        metrics, observed = collect(path, windows, arms, clocks)
        check(observed["finish"] == 2*observed["timeline"] == total["committed"], "message coverage")
        totals.update(observed)
        result = summarize(arms, run, n, windows)
        result.update(probes=metrics, observed=dict(observed), total=total,
                      lateness_ms=dict(**quantiles(delays), peak=max(delays), over_slot=sum(x >= 500 for x in delays)))
        trials.append(result)
        # Retain only client times for pooled quantiles. Each trial has its own
        # tick origin. Never merge distinct batches with the same tick.
        for (_, phase, arm, cap), batches in arms.items():
            if phase in ("pre12", "post12"):
                grouped[result["group"], arm, cap, phase].extend(
                    dict(position=b["position"], rows=[dict(job_us=r["job_us"]) for r in b["rows"]])
                    for b in batches)
        expected = {"plain.json", "detail.json", "run.json", "clocks.json",
                    "events.csv", "latency.csv", "bursts.csv", "timeline.csv", *(phase+".csv" for phase in metrics)}
        check({p.name for p in path.iterdir()} == expected, "trial files")
        for name in sorted(expected):
            hashes[f"r{n}/{name}"] = digest(path/name)
    combined = combine(trials, grouped)
    bounded = all(x["bounded"] for trial in trials for x in trial["resources"].values())
    hold = not bounded or any(x["group"] == "outage" and (x["alerts"] or x["exceeded"]) for x in combined)
    return dict(go=v, candidate=BASE, protocol=PLAN, mode="smoke" if smoke else "full", total=dict(totals),
                hardware=hardware, combined=combined, bounded=bounded, trials=trials, sha256=hashes,
                review="smoke only" if smoke else "hold" if hold else "within protocol")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    parser.add_argument("--smoke", action="store_true")
    parser.add_argument("--write", action="store_true")
    args = parser.parse_args()
    data = report(args.folder, args.smoke)
    result = args.folder/"summary.json"
    raw = json.dumps(data, indent=2)+"\n"
    if args.write:
        result.write_text(raw)
    check(result.read_text() == raw, "summary mismatch")
    print("M45", data["go"], data["mode"], data["total"], "verified", data["review"])
