"""Independent scheduling and per-batch diagnostics for verified C trials.

Scheduler counters are differences between successive capture boundaries.
They include idle time and other processes in the cgroup. They do not establish
a cause, change a call's quality or supply synthetic calls to the coverage gate.
"""
from bisect import bisect_left
from collections import Counter
import csv
import json

from frame_gaps import explain

STABLE = ("go1.26.12", "go1.27.0")
HOST = [0, 1, 2, 3]
CPU = ("usage_usec", "nr_throttled", "throttled_usec")
SCHED = ("run_ns", "delay_ns", "timeslices")
MS = 1_000_000
PERIOD = 4*MS
SLOW = 20_000_000


def check(condition, reason):
    if not condition:
        raise ValueError("sampler: " + reason)


def schedule(stage, version, shared):
    check(version in STABLE and stage in ("pilot", "abc", "panel") and
          type(shared) is bool and not (stage == "pilot" and shared), "unknown plan")
    if stage == "pilot":
        pairs = [("quiet", "shared"), ("quiet", "pinned"), ("sync", "pinned"), ("sync", "shared")]
        indices = (0, 1, 2, 3) if version == STABLE[0] else (1, 0, 3, 2)
        return [dict(load=pairs[i][0], placement=pairs[i][1], name="k2", scale=1) for i in indices]
    placement = "shared" if shared else "pinned"
    return [dict(load=mode, placement=placement, name=f"k{i}", scale=4 if stage == "panel" else 1)
            for start in (0, 3, 6)
            for mode in (("sync", "quiet") if start == 3 else ("quiet", "sync"))
            for i in range(start, start+3) if stage == "abc" or i in (2, 4, 6)]


def check_affinity(record, pids, mask):
    wanted = {k: HOST for k in ("driver", *pids)}
    if mask:
        wanted["observer"] = mask
    ids = record["pids"]
    check(ids.keys() == wanted.keys() and all(type(v) is int and v > 0 for v in ids.values())
          and len(set(ids.values())) == len(ids) and all(ids[k] == v for k, v in pids.items())
          and record["masks"] == [wanted]*4, "unexpected process or CPU affinity")


def difference(first, last):
    result = {}
    for key in ("mono_ns", *CPU, *SCHED):
        a, b = first[key], last[key]
        if a is None and b is None and key in SCHED:
            result[key] = None
        else:
            check(type(a) is int and type(b) is int and 0 <= a <= b, "invalid counter " + key)
            result[key] = b-a
    check(result["mono_ns"] > 0, "reordered samples")
    return result


def blind(frames, lifetime, lo, hi, width=SLOW):
    """Duration of eligible starts vs starts which cannot fit one entire scan.

    A width-long interval starting at t contains a scan [s, e] iff
    e-width <= t <= s. Clip and union those ranges, one generation at a time.
    """
    first, stop = lifetime
    end = hi-width
    if end <= lo:
        return 0, 0
    cursor, lost = lo, 0
    for i in range(max(first, bisect_left(frames, (lo,))), min(stop, bisect_left(frames, (hi,)))):
        wall, span, _ = frames[i]
        if span > width:
            continue
        left = wall+span-width
        if left > end:
            break
        if left > cursor:
            lost += left-cursor
        cursor = min(end, wall)
    return end-lo, lost+end-cursor


def classify(frames, lives, call):
    status = call["quality"]
    if status == "clock":
        return dict(reason="clock")
    start, end = call["interval"]
    lifetime = lives[call["arm"], call["gen"]]
    if status == "no_frame":
        return explain(frames, lifetime, start, end)
    first, stop = lifetime
    lower = max(first, bisect_left(frames, (start,)))
    upper = min(stop, bisect_left(frames, (end,)))
    count = sum(frames[i][0]+frames[i][1] <= end for i in range(lower, upper))
    check(status == "valid" and count == call["frames"]["n"] > 0, "invalid same-generation frame count")
    return dict(reason="valid", complete=count, owned=call["frames"]["owned"])


def boundaries(path):
    """Match the schedule samples to the validated bursts in exact order."""
    windows = {w["phase"]: w for w in json.loads((path/"m51.json").read_bytes())["windows"]}
    with (path/"bursts.csv").open(newline="") as stream:
        phase = None
        for row in csv.DictReader(stream, strict=True):
            if phase != row["window"]:
                phase = row["window"]
                window = windows[phase]
                yield phase, window["start_ns"], None
            mid = "c{}-{}-{}-{}-{:06d}-00".format(row["cycle"], row["arm"], row["profile"],
                                                     phase, int(row["tick"]))
            burst = dict(start_ns=window["zero"]+int(row["start_ms"])*MS,
                         throttles=int(row["throttles"]), throttled_us=int(row["throttled_us"]))
            yield mid, window["zero"]+int(row["end_ms"])*MS, burst


def inspect(path, trial, record):
    """Read observer and lifetime records after the pinned reader validated them."""
    frames, mono, grid, active, lives = [], [], [], [], {}
    if trial["profile"] == "C":
        with (path/"observer.csv").open(newline="") as stream:
            for row in csv.reader(stream, strict=True):
                if not frames and row[0] == "seq":
                    continue
                _, wall, stamp, span, _, late, _, n = map(int, row[:-1])
                frames.append((wall, span, late))
                mono.append(stamp)
                grid.append(stamp-late)
                active.append(n)
        with (path/"lifecycle.csv").open(newline="") as stream:
            lifecycle = list(csv.DictReader(stream, strict=True))
        lives = {(life["arm"], int(life["gen"])): (int(life["first_seq"]), int(life["end_seq"]))
                 for life in lifecycle}

    timings = record["samples"]
    result = dict(total=difference(timings[0], timings[-1]), batches=[], generations=len(lives),
                  unscanned_generations=sum(start == stop for start, stop in lives.values()))
    slow = {}
    if frames:
        check(mono[0] <= timings[0]["mono_ns"] < timings[-1]["mono_ns"] <= mono[-1],
              "observer does not span scheduler records")
        for call in trial["stalls"]:
            batch = call["id"].rsplit("-", 1)[0]+"-00"
            slow.setdefault(batch, []).append(dict(id=call["id"], gen=call["gen"],
                                                   **classify(frames, lives, call)))

    late, counts = [], Counter()
    previous = None
    for (mid, earliest, burst), current in zip(boundaries(path), timings, strict=True):
        check(mid == current["id"] and current["mono_ns"] >= earliest, "counter batch mismatch")
        if previous is not None:
            delta = difference(previous, current)
        if burst:
            # The driver's start time is rounded down to integer milliseconds.
            check(previous["mono_ns"] < burst["start_ns"]+MS, "counter sampled after batch start")
            details = slow.pop(mid, [])
            a = bisect_left(mono, previous["mono_ns"])
            b = bisect_left(mono, current["mono_ns"])
            # Only count deadlines inside this capture interval with live
            # descriptors. Startup and teardown gaps stay in the full trace.
            slots = [i for i in range(a, b) if active[i]]
            late.extend(frames[i][2] for i in slots)
            peak = max((frames[i][2] for i in slots), default=0)
            missed = sum((grid[i]-grid[i-1])//PERIOD-1 for i in slots if i and active[i-1])
            throttled = delta["nr_throttled"] > 0
            problem = peak >= PERIOD or bool(missed)
            counts.update(batches=1, skipped=missed, delayed=problem, throttled=throttled,
                          delayed_throttled=problem and throttled, slow=bool(details),
                          burst_throttled=burst["throttles"] > 0,
                          slow_burst_throttled=bool(details) and burst["throttles"] > 0,
                          slow_throttled=bool(details) and throttled)
            if details or problem:
                result["batches"].append(dict(first_id=mid, max_late_ns=peak, skipped=missed,
                                              counters=delta, burst=burst, slow=details))
        previous = current
    check(not slow and counts["batches"] == trial["total"]["bursts"], "incomplete batch accounting")
    result["counts"] = dict(counts)
    sched = result["total"]
    result["schedstat"] = ("unavailable" if sched["run_ns"] is None else
                           "no_ticks" if not sched["timeslices"] else
                           "no_delay_recorded" if not sched["delay_ns"] else "recorded")
    if frames:
        late.sort()
        result["active"] = dict(frames=len(late), late_periods=sum(n >= PERIOD for n in late),
                                late_p99_ns=late[(99*len(late)-1)//100] if late else None,
                                max_late_ns=max(late, default=None))
        # Time-weighted diagnostic over generation/window intersections. It
        # never changes the 20 ms strict > threshold or actual ID coverage.
        result["potential"] = None
        if trial["observer"]["max_clock_ns"] <= 1_000_000:
            result["potential"] = {}
            windows = json.loads((path/"clocks.json").read_bytes())["anchors"]
            for life in lifecycle:
                key = life["arm"], int(life["gen"])
                group = result["potential"].setdefault(key[0], dict(possible_ns=0, blind_ns=0))
                for phases in windows.values():
                    for start, end in phases.values():
                        duration, lost = blind(frames, lives[key], max(start[1], int(life["open_ns"])),
                                              min(end[1], int(life["close_ns"])))
                        group["possible_ns"] += duration
                        group["blind_ns"] += lost
    return result
