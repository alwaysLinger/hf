"""Independently reconstruct the workload and join synchronous spans and scheduler events."""
import argparse
from collections import Counter, defaultdict
import csv
import json
from pathlib import Path
import re
import runpy

ROOT = Path(__file__).resolve().parents[1]
paired = runpy.run_path(str(ROOT/"scripts/m43-report.py"))
scheduler = runpy.run_path(str(ROOT/"scripts/m44-schedule.py"))
digest, quantiles, contrast, exceeds = (paired[n] for n in ("digest", "quantiles", "contrast", "exceeds"))
GO = ("go1.26.12", "go1.27.0")
ARMS = ("plain", "detail")
BASE = "fb22606a9d00a9f6f50f6f23e05e1d0c37bd5803"
PLAN = "7e0084d507559ca587ada89fe595483d6397950b023e152ae10aa26e324b6151"
STAGES = ("dispatch due claim xadd published group autoclaim read renew begin "
          "inbox finish ack lookup info remove").split()
FIELDS = ["entered_ns", "lock_ns", "ended_ns", "loads",
          *(s+"_"+p+"_ns" for s in STAGES for p in ("start", "end")), "hellos", "hello_ns", "handler_ns"]
SCRIPT_BITS = sum(1 << STAGES.index(k) for k in "dispatch due claim published renew begin finish ack".split())


def check(ok, message):
    if not ok:
        raise ValueError("M44: "+message)


def deployment(folder, smoke):
    a, b = [json.loads((folder/(arm+".json")).read_bytes()) for arm in ARMS]
    check(a == b and a["candidate"] == BASE and a["module"] == "github.com/hyperf/hyperf-go"
          and a["version"] == "v0.1.0-m44.0" and a["redis"] == "v9.17.3"
          and a["go"] in ((*GO, "go1.28rc1") if smoke else GO), "deployment mismatch")
    check(digest(ROOT/"plans/m44/protocol.md") == PLAN, "changed protocol")
    expected = {"entry.go.tmpl": "9f07a8b5241249340de0928a2b94264adb3f6bdc4c9eb13162d5f2533fc5a149",
                "measure.go.tmpl": "de28b42937b93fca30167f6a482ff76a323f03a5e320ed1bc69cfad0d3238065",
                "partitions.go": digest(ROOT/"src/queue/partitions.go")}
    for phase, names in (("m43", ("instrument.patch", "probe.go.tmpl")), ("m44", ("timeline.patch", "timeline.go.tmpl"))):
        expected.update({n: digest(ROOT/"src/fixtures"/phase/n) for n in names})
    baseline = json.loads((ROOT/"plans/m43/evidence/go1.26.12/new.json").read_bytes())
    check(a["sources"] == expected and a["config_sha256"] == baseline["config_sha256"] and
          re.fullmatch("[0-9a-f]{64}", a["app_sha256"]), "fixture or configuration")
    return a


def ordering(version, cycle, tick):
    cap = 8*((tick+cycle) % 2)
    flip = (0, 1, 1, 0)[tick % 4] ^ (cycle % 2) ^ (version == "go1.27.0")
    return [(ARMS[flip], cap), (ARMS[1-flip], cap)]


def intervals(values, elapsed, mid):
    check(set(values) == set(FIELDS) and all(type(n) is int and n >= 0 for n in values.values()),
          "timeline fields "+mid)
    check(0 < values["entered_ns"] <= values["lock_ns"] < values["ended_ns"] <= values["handler_ns"] <= elapsed,
          "HTTP boundary "+mid)
    check(not values["loads"] & ~SCRIPT_BITS and (values["hellos"] == 0) == (values["hello_ns"] == 0),
          "nested commands "+mid)
    previous = values["lock_ns"]
    durations = {}
    for stage in STAGES:
        start, end = values[stage+"_start_ns"], values[stage+"_end_ns"]
        check(previous <= start < end <= values["ended_ns"], "command order "+mid)
        durations[stage] = end-start
        previous = end
    check(values["hello_ns"] <= sum(durations.values())-durations["inbox"], "handshake "+mid)
    return durations


def calibration(folder, build):
    data = json.loads((folder/"calibration.json").read_bytes())
    ids = ["cal-"+s for s in STAGES]
    slots = {paired["slot"]("calibration", 16)}
    check(data["go"] == build["go"] and data["app"] == build["app_sha256"] and
          data["ledger"] == paired["account"](ids, slots) and [r["id"] for r in data["rows"]] == ids,
          "calibration inputs")
    result = {}
    for stage, row in zip(STAGES, data["rows"], strict=True):
        fields = {k: row[k] for k in FIELDS}
        observed = intervals(fields, row["elapsed_ns"], row["id"])
        check(observed[stage] >= 25_000_000, "delay missing "+stage)
        result[stage] = observed[stage]
    return result


def join(folder, arms):
    expected, jobs = {}, {}
    for (cycle, phase, arm, cap), batches in arms.items():
        for batch in batches:
            batch["cycle"] = cycle
            for i, row in enumerate(batch["rows"]):
                mid = f"c{cycle}-{arm}-{cap}-{phase}-{batch['tick']:06d}-{i:02d}"
                row["id"] = mid
                if arm == "detail":
                    expected[mid] = phase != "offline"
                    if expected[mid]:
                        jobs[mid] = row
    spans = scheduler["validate"](folder, expected)
    batches = sorted((b for (_, _, arm, _), group in arms.items() if arm == "detail" for b in group),
                     key=lambda b: b["start_ms"])
    order, previous = [], -1
    # All trace timestamps share one origin. Every request marker must fit
    # inside its observed client batch with the same offset for the run.
    origin_min, origin_max = 0, None
    for batch in batches:
        ends = []
        for row in batch["rows"]:
            mid = row["id"]
            job = spans[mid, "job"]
            check(job["start_ns"] > previous, "overlapping batches "+mid)
            ends.append(job["start_ns"]+job["duration_ns"])
            check(job["duration_ns"] <= (row["job_us"]+1)*1000+1_000_000, "trace exceeds HTTP "+mid)
            earliest = batch["start_ms"]*1_000_000-job["start_ns"]-1_000_000
            latest = (batch["end_ms"]+1)*1_000_000-ends[-1]+1_000_000
            origin_min = max(origin_min, earliest)
            origin_max = latest if origin_max is None else min(origin_max, latest)
            check(origin_min <= origin_max, "trace outside batch "+mid)
            if expected[mid]:
                order.append(mid)
        previous = max(ends)
    scheduler["validate_markers"](folder, spans)
    expected_ids = iter(order)
    with (folder/"timeline.csv").open(newline="") as stream:
        rows = csv.reader(stream, strict=True)
        check(next(rows, []) == ["id", *FIELDS], "timeline columns")
        for line in rows:
            check(len(line) == len(FIELDS)+1 and line[0] in jobs, "unknown or repeated timeline ID")
            mid = line[0]
            check(next(expected_ids) == mid, "timeline order "+mid)
            row = jobs.pop(mid)
            detail = dict(zip(FIELDS, map(int, line[1:]), strict=True))
            elapsed = row["job_us"]*1000
            costs = intervals(detail, elapsed, mid)
            check(detail["lock_ns"]+row["wait_ns"] <= detail["dispatch_start_ns"] and
                  costs["inbox"] == row["inbox_ns"] and costs["ack"] >= row["ack_ns"], "nested timings "+mid)
            costs["wait"] = row["wait_ns"]
            costs["http"] = elapsed-detail["handler_ns"]
            costs["gaps"] = elapsed-sum(costs.values())
            check(costs["gaps"] >= 0, "overlapping intervals "+mid)
            job, child = spans[mid, "job"], spans[mid, "inbox"]
            # Both clocks are monotonic, but the trace reader can correct
            # timestamps. Never treat these as synchronized wall clocks.
            # Time the four markers twice. Parsed clocks can move when
            # Go enforces causal ordering. Only use the parsed timeline
            # for state intersections, never shift its individual events.
            def bounds(j, offset, c):
                lo = max(detail["entered_ns"], detail["remove_end_ns"]-j,
                         detail["begin_end_ns"]-offset, detail["inbox_end_ns"]-offset-c)
                hi = min(detail["lock_ns"], detail["ended_ns"]-j,
                         detail["inbox_start_ns"]-offset, detail["finish_start_ns"]-offset-c)
                return lo, hi

            raw = job["raw_start"]
            first, last = bounds(job["raw_end"]-raw, child["raw_start"]-raw,
                                 child["raw_end"]-child["raw_start"])
            row["raw_skew_ns"] = max(0, first-last)
            check(row["raw_skew_ns"] <= 1_000_000, "scheduler nesting "+mid)
            lo, hi = bounds(job["duration_ns"], child["start_ns"]-job["start_ns"], child["duration_ns"])
            row["skew_ns"] = max(0, lo-hi)
            row["alignment"] = lo, hi
            row.update(costs=costs, job=job, child=child, detail=detail)
    check(not jobs, "missing timeline")
    return len(expected), len(spans)


def runnable_bounds(row):
    """Job goroutine Runnable inside the old residual, excluding the entire ACK hook.

    Shifting an interval changes its intersection linearly between
    endpoint crossings. Test every crossing, not just the two extremes.
    With no feasible offset, keep the ID and use the uninformative bound.
    """
    lo, hi = row["alignment"]
    t, job = row["detail"], row["job"]
    upper = min(job["runnable_ns"], row["rest"]-(row["costs"]["ack"]-row["ack_ns"]))
    if lo > hi:
        return 0, upper
    runs = job["timeline"]
    excluded = [(t["lock_ns"], t["lock_ns"]+row["wait_ns"]),
                (t["inbox_start_ns"], t["inbox_end_ns"]), (t["ack_start_ns"], t["ack_end_ns"])]
    points = {lo, hi}
    for a, b in runs:
        for u, v in excluded:
            points.update(x for x in (u-a, u-b, v-a, v-b) if lo < x < hi)
    values = [job["runnable_ns"]-sum(max(0, min(b+z, v)-max(a+z, u))
                                     for a, b in runs for u, v in excluded) for z in points]
    check(0 <= min(values) <= max(values) <= upper, "runnable bounds")
    return min(values), max(values)


def residual(row):
    return row["job_us"]*1000-row["wait_ns"]-row["inbox_ns"]-row["ack_ns"]


def split(row):
    costs = row["costs"]
    parts = dict(publish=sum(costs[k] for k in STAGES[:5]), read=sum(costs[k] for k in STAGES[5:8]),
                 lease=costs["renew"]+costs["begin"], finish=costs["finish"], lookup=costs["lookup"],
                 cleanup=costs["info"]+costs["remove"], ack_extra=costs["ack"]-row["ack_ns"],
                 gaps=costs["gaps"], http=costs["http"])
    check(sum(parts.values()) == row["rest"], "residual sum")
    return parts


def means(records):
    return {k: sum(r[k] for r in records)//len(records) for k in records[0]}


def common_wait(spans, burst):
    """Find distinct partitions with calls in flight together for at least 5 ms."""
    best = []
    width = 0
    for left, *_ in spans:
        items = [s for s in spans if s[0] <= left and s[1] >= left+5_000_000]
        count = len({s[3] for s in items})
        if count < 2:
            continue
        duration = min(s[1] for s in items)-left
        if (count, duration) > (len({s[3] for s in best}), width):
            best, width = items, duration
    rows = {r["id"]: r for r in burst}
    calls = []
    for _, _, stage, slot, mid in best:
        row = rows[mid]
        job = row["job"]
        length = row["costs"][stage]
        # Even if every non-network state fell inside this call, at least
        # this much of the call would still be waiting for network readiness.
        non_network = job["duration_ns"]-job["network_ns"]
        calls.append(dict(stage=stage, slot=slot, id=mid, duration_ns=length,
                          network_min_ns=max(0, length-non_network)))
    return width, calls


def tail(batches, detail):
    # Clock ticks restart each cycle. Never collapse different cycles in
    # a pooled tail, even if time, worker and latency are all identical.
    index = {(b["cycle"], b["tick"]): b for b in batches}
    check(len(index) == len(batches), "duplicate batch")
    ranked = sorted(((row["job_us"], key, i, row) for key, b in index.items()
                     for i, row in enumerate(b["rows"])), reverse=True)
    chosen = ranked[:(len(ranked)+99)//100]
    selected = [item[3] for item in chosen]
    ticks = {item[1] for item in chosen}
    slow = [index[k] for k in sorted(ticks)]
    result = dict(n=len(selected), ids=[r["id"] for r in selected], ticks=sorted(ticks),
                  partitions=len({r["slot"] for r in selected}),
                  mean_ns=means([dict(job=r["job_us"]*1000, wait=r["wait_ns"], inbox=r["inbox_ns"],
                                      commit=r["commit_ns"], ack=r["ack_ns"], rest=r["rest"]) for r in selected]),
                  host=means([{k: b[k] for k in ("bin_max_ps", "redo_max_ps", "pool_ns", "gc", "pause_ns",
                                                "slow", "throttled_us")} for b in slow]))
    # Locate the batch with the most selected IDs. Tie-break by the
    # earliest tick, then inspect every partition in that batch.
    counts = Counter(tick for _, tick, _, _ in chosen)
    focus = min(counts, key=lambda t: (-counts[t], t))
    burst = index[focus]
    block = result["focus"] = dict(cycle=focus[0], tick=focus[1], selected=counts[focus],
                                    slots=len({r["slot"] for r in burst["rows"]}),
                                    p99_id=chosen[-1][3]["id"],
                                    ids=[r["id"] for r in burst["rows"]])
    if not detail:
        return result
    time_spans = []
    for r in burst["rows"]:
        t, job = r["detail"], r["job"]
        # For fully aligned IDs only, bound simultaneous stalls at
        # different partitions by intersecting possible command spans.
        lo, hi = r["alignment"]
        if lo > hi:
            continue
        for stage in STAGES:
            if stage in ("inbox", "ack"):
                continue
            first = job["start_ns"]+t[stage+"_start_ns"]-lo
            last = job["start_ns"]+t[stage+"_end_ns"]-hi
            if last-first >= 5_000_000:
                time_spans.append((first, last, stage, r["slot"], r["id"]))
    block["aligned"] = sum(r["skew_ns"] == 0 for r in burst["rows"])
    block["common_ns"], block["overlap_5ms"] = common_wait(time_spans, burst["rows"])
    result["parts_ns"] = means([split(r) for r in selected])
    result["stage_ns"] = means([r["costs"] for r in selected])
    durations, gaps = [], []
    for r in selected:
        low, high = runnable_bounds(r)
        t = r["detail"]
        # End of the lease call to callback entry includes the initial
        # dispatch to a different goroutine, which has no earlier marker.
        spans = dict(start=t["dispatch_start_ns"]-t["lock_ns"]-r["wait_ns"],
                     enter=t["inbox_start_ns"]-t["begin_end_ns"],
                     leave=t["finish_start_ns"]-t["inbox_end_ns"],
                     join=t["ack_start_ns"]-t["finish_end_ns"])
        gaps.append(dict(**spans, other=r["costs"]["gaps"]-sum(spans.values())))
        durations.append(dict(runnable_min=low, runnable_max=high, job_ready=r["job"]["runnable_ns"],
                              child_ready=r["child"]["runnable_ns"], job_network=r["job"]["network_ns"],
                              child_network=r["child"]["network_ns"], hello=r["detail"]["hello_ns"]))
    result["overlap_ns"] = means(durations)
    result["gap_ns"] = means(gaps)
    result["handshakes"] = sum(r["detail"]["hellos"] for r in selected)
    result["loads"] = sum(r["detail"]["loads"].bit_count() for r in selected)
    result["uncertain"] = sum(r["skew_ns"] > 0 for r in selected)
    return result


def compare(before, after, detail, factor):
    change = contrast(before, after)
    return dict(**change, exceeded=exceeds(change, factor),
                pre=tail(before, detail), post=tail(after, detail))


def resources(windows, arm):
    def sample(i):
        return next(s for s in reversed(windows[i]["samples"]) if s["arm"] == arm)

    series = [s for w in windows for s in w["samples"] if s["arm"] == arm]
    growth = [sample(i+3)["heap_objects"]-sample(i)["heap_objects"] for i in range(0, 24, 4)
              if windows[i+1]["window"] == "offline"]
    net = sample(-1)["heap_objects"]-sample(0)["heap_objects"]
    return dict(samples=len(series), growth=growth, net=net, bounded=max(net, *growth) < 1024,
                peak={k: max(s[k] for s in series) for k in paired["prior"]["RESOURCES"]},
                ticks={k: series[-1][k]-series[0][k] for k in ("user_ticks", "sys_ticks")})


def analyze(windows, arms, smoke):
    rows = [r for (_, phase, arm, _), batches in arms.items() if phase != "offline"
            for b in batches for r in b["rows"]]
    for r in rows:
        r["rest"] = residual(r)
    detail = [r for r in rows if "detail" in r]
    skew = [r["skew_ns"] for r in detail]
    shifts = [max(r["job"]["shift"], r["child"]["shift"]) for r in detail]
    quality = dict(shifted=sum(n != 0 for n in shifts), max_shift_ns=max(shifts),
                   max_raw_skew_ns=max(r["raw_skew_ns"] for r in detail),
                   parsed_over_1ms=sum(n > 1_000_000 for n in skew),
                   messages=len(detail), unaligned=sum(n > 0 for n in skew),
                   over_10us=sum(n > 10000 for n in skew), max_skew_ns=max(skew),
                   loads=sum(r["detail"]["loads"].bit_count() for r in detail),
                   hellos=sum(r["detail"]["hellos"] for r in detail),
                   runnable=quantiles([r["job"]["runnable_ns"] for r in detail]))
    by_group = defaultdict(list)
    cycles, combined, probes = [], [], []
    for i in range(6):
        group = "outage" if windows[4*i+1]["window"] == "offline" else "control"
        for cap in (0, 8):
            for arm in ARMS:
                for phase in ("pre12", "post4", "post12"):
                    by_group[group, cap, arm, phase].extend(arms[i, phase, arm, cap])
                cycles.append(dict(group=group, cycle=i, cap=cap, arm=arm,
                                   **compare(arms[i, "pre12", arm, cap], arms[i, "post12", arm, cap],
                                             arm == "detail", 20)))
    for group in ("outage", "control"):
        for cap in (0, 8):
            for arm in ARMS:
                combined.append(dict(group=group, cap=cap, arm=arm,
                                     **compare(by_group[group, cap, arm, "pre12"],
                                               by_group[group, cap, arm, "post12"], arm == "detail", 10)))
            for phase in ("pre12", "post4", "post12"):
                change = contrast(*(by_group[group, cap, arm, phase] for arm in ARMS))
                probes.append(dict(group=group, phase=phase, cap=cap, **change, exceeded=exceeds(change, 10)))
    usage = {arm: resources(windows, arm) for arm in ARMS}
    hold = (any(not u["bounded"] for u in usage.values()) or any(r["exceeded"] for r in probes) or
            any(r["exceeded"] for r in combined+cycles if r["group"] == "outage"))
    return dict(quality=quality, combined=combined, cycles=cycles, probes=probes, resources=usage,
                review="smoke only" if smoke else "hold" if hold else "within protocol")


def report(folder, smoke):
    build = deployment(folder, smoke)
    version = build["go"]
    calibration_ns = calibration(folder, build)
    plan = list(paired["plan"](version, smoke))[:-1]
    counts = (7680, 1632, 576, 96, 192) if smoke else (327168, 81216, 1152, 3648, 7296)
    windows, arms, total, calls, delays = paired["read_run"](folder, smoke, version, ARMS, plan,
                                                             ordering, counts)
    redis = {w[k]["redis_version"] for w in windows for k in ("before", "after") if w[k]}
    check(len(redis) == 1 and re.fullmatch(r"8\.0\.\d+", redis.pop()), "Redis version")
    marked, roles = join(folder, arms)
    check(2*marked == total["http"]//4 and 2*(roles-marked) == total["committed"], "trace coverage")
    files = ("plain.json", "detail.json", "calibration.json", "run.json",
             "bursts.csv", "latency.csv", "timeline.csv", "schedule.csv", "markers.csv")
    return dict(go=version, mode="smoke" if smoke else "full", total=total, by_arm=calls, protocol=PLAN,
                marked=marked, roles=roles, calibration_ns=calibration_ns,
                lateness_ms=dict(**quantiles(delays), peak=max(delays), over_slot=sum(x >= 500 for x in delays)),
                sha256={x: digest(folder/x) for x in files}, **analyze(windows, arms, smoke))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    parser.add_argument("--smoke", action="store_true")
    parser.add_argument("--write", action="store_true")
    args = parser.parse_args()
    data = report(args.folder, args.smoke)
    target = args.folder/"summary.json"
    raw = json.dumps(data, indent=2)+"\n"
    if args.write:
        target.write_text(raw)
    check(target.read_text() == raw, "summary mismatch")
    print("M44", data["go"], data["mode"], data["total"], data["roles"], "marked intervals verified", data["review"])
