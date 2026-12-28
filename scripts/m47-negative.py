"""Check that M47 rejects corrupted raw smoke measurements before archiving."""
import argparse
import csv
import json
from pathlib import Path
import runpy
import shutil
import tempfile

here = Path(__file__).resolve().parent
lib = runpy.run_path(str(here/"m47-report.py"))
prior = runpy.run_path(str(here/"m46-negative.py"))
read_csv, reorder, MS = (prior[k] for k in ("read_csv", "reorder", "MS"))
SOCKET = lib["SOCKET"]


def reject(folder, names, reason, edit):
    files = (names,) if isinstance(names, str) else names
    originals = {folder/name: (folder/name).read_bytes() for name in files}
    try:
        for path, raw in originals.items():
            if path.suffix == ".csv":
                rows = read_csv(path)
                edit(rows)
                with path.open("w", newline="") as stream:
                    writer = csv.DictWriter(stream, fieldnames=list(rows[0]), lineterminator="\n")
                    writer.writeheader()
                    writer.writerows(rows)
            else:
                data = json.loads(raw)
                edit(data)
                path.write_text(json.dumps(data))
        try:
            lib["report"](folder, True)
        except ValueError as exc:
            if str(exc) != reason:
                raise AssertionError(f"{names}: expected {reason!r}, got {str(exc)!r}") from exc
        else:
            raise AssertionError(f"{names}: accepted damaged input, expected {reason!r}")
    finally:
        for path, raw in originals.items():
            path.write_bytes(raw)


def inherited(folder):
    # Retain the independent ledger, HTTP, clock, SQL, Redis and queue checks.
    # Only stock captures the M46 handshake. Neither profile keeps 12 idle connections.
    for files, reason, edit in prior["cases"](folder):
        if reason in ("M43: SQL resource limit", "M43: drain mismatch"):
            continue
        if reason == "M43: wrong run environment":
            files = "k0/run.json"  # later changes would fail the hardware comparison first
        if reason in ("M46: open or reset", "M46: unexpected initialization SQL", "M46: connection split"):
            yield files, reason, lambda rows, edit=edit: edit([r for r in rows if "-stock-" in r["id"]])
        elif reason in ("M46: insufficient sampling", "M46: online clock inventory", "M46: event columns",
                        "M46: extra events"):
            yield files, reason.replace("M46:", "M47:"), edit
        elif not reason.startswith("M46:"):
            yield files, reason, edit


def cases(folder):
    both = ("k1/stock.json", "k1/detail.json")
    run = json.loads((folder/"k0/run.json").read_bytes())
    reference = run["windows"][0]["cycle"]
    burst = read_csv(folder/"k0/bursts.csv")[0]
    key = (reference, "pre12", 0, 0, burst["arm"], 0)
    first = read_csv(folder/"k0/events.csv")[0]["id"]
    timeline = "k0/timeline.csv"
    detail = read_csv(folder/timeline)[0]["id"]
    enabled = read_csv(folder/"k1/events.csv")[0]
    change_pool = prior["change_pool"]

    def change_detail(rows, **changes):
        next(r for r in rows if "-detail-" in r["id"]).update(changes)

    def reuse(d):
        prior["redis"](d["windows"], run_id=run["windows"][0]["before"]["run_id"])

    def reassign(rows):
        rows[0]["id"] = detail.replace("-detail-", "-stock-")

    def remove_socket(rows):
        rows[0].update(dict.fromkeys(SOCKET, 0))

    def swap_roles(rows):
        rows[0]["arm"], rows[1]["arm"] = rows[1]["arm"], rows[0]["arm"]

    return [
        *inherited(folder),
        ("k0/stock.json", "M47: deployment", lambda d: d.update(redis="v9.17.2")),
        (both, "M47: deployment", lambda d: d.update(candidate="0"*40)),
        (both, "M47: deployment", lambda d: d.update(config_sha256={})),
        (both, "M47: different binaries", lambda d: d.update(app_sha256="0"*64)),
        *((both, "M47: instrumented sources", lambda d, k=k: d["sources"].update({k: "0"*64}))
          for k in ("socket.go.tmpl", "socket.patch", "profile.patch", "connect.patch")),
        ("k1/clocks.json", "M47: control", lambda d: d.update(reference=1-reference)),
        ("r0/clocks.json", "M47: control", lambda d: d.update(idle_image=run["images"][0])),
        ("k1/run.json", "M47: hardware or service drift", lambda d: d.update(clock_ticks=run["clock_ticks"]+1)),
        ("k1/run.json", "M47: overlapping trials", lambda d: d.update(started=run["finished"])),
        ("k1/run.json", "M47: reused Redis or version", reuse),
        ("k0/run.json", "M47: reused Redis or version", lambda d: prior["redis"](d["windows"], redis_version="8.2.0")),
        ("k0/run.json", "M43: bad schedule", lambda d: d["windows"][1].update(window="offline")),
        ("k0/run.json", "M43: SQL resource limit", lambda d: change_pool(d, "detail", Idle=3, OpenConnections=3)),
        ("k0/run.json", "M43: SQL resource limit", lambda d: change_pool(d, "stock", Idle=3, OpenConnections=3)),
        ("k0/run.json", "M43: SQL resource limit", lambda d: change_pool(d, "stock", MaxOpenConnections=12)),
        ("k0/run.json", "M43: SQL resource limit", lambda d: change_pool(d, "detail", InUse=1)),
        ("k0/run.json", "M47: idle policy witness", lambda d: change_pool(d, "detail", MaxIdleTimeClosed=1)),
        ("k0/run.json", "M47: idle policy witness", lambda d: change_pool(d, "stock", MaxLifetimeClosed=1)),
        ("k0/run.json", "M43: drain mismatch", lambda d: d["drains"]["detail"].update(closed_resources=False)),
        ("k0/bursts.csv", f"M43: burst order {key}", swap_roles),
        ("k0/bursts.csv", f"M43: burst order {key}", lambda r: r[0].update(profile=8)),
        ("k0/latency.csv", "M43: request "+first, lambda r: r[0].update(trial=r[12]["trial"])),
        (timeline, "M47: timeline columns", reorder),
        (timeline, "M45: message order "+detail, reassign),
        (timeline, "M44: HTTP boundary "+detail, lambda r: r[0].update(entered_ns=0)),
        (timeline, "M44: command order "+detail, lambda r: r[0].update(finish_end_ns=r[0]["finish_start_ns"])),
        (timeline, "M47: extra events", lambda r: r.append(r[0])),
        (timeline, "M47: nested intervals", lambda r: r[0].update(inbox_start_ns=int(r[0]["inbox_start_ns"])+1)),
        ("k0/events.csv", "M47: unexpected connection split", lambda r: change_detail(r, tcp_ns=1)),
        ("k0/events.csv", "M47: open or reset", lambda r: change_detail(r, connect_ns=0, reset_ns=0)),
        ("k0/events.csv", "M47: unexpected socket probe", lambda r: r[0].update({k: enabled[k] for k in SOCKET})),
        ("k1/events.csv", "M47: socket timing", remove_socket),
        ("r0/events.csv", "M47: socket timing", remove_socket),
        ("k1/events.csv", "M47: socket timing", lambda r: r[0].update(port=65536)),
        ("k1/events.csv", "M47: socket timing", lambda r: r[0].update(write_start_ns=int(r[0]["write_end_ns"])+1)),
        ("k1/events.csv", "M47: socket timing", lambda r: r[0].update(read_start_ns=0)),
        ("k1/events.csv", "M47: socket timing", lambda r: r[0].update(read_end_ns=int(r[0]["finish_ns"])+1)),
        ("k1/events.csv", "M47: socket counters", lambda r: r[0].update(samples=0)),
        ("k1/events.csv", "M47: socket counters", lambda r: r[0].update(samples=513)),
        ("k1/events.csv", "M47: socket counters", lambda r: r[0].update(first_rx=2**32)),
        ("k1/events.csv", "M47: socket counters", lambda r: r[0].update(samples=1, dropped=1)),
        ("k0/samples.csv", "M47: sample columns",
         lambda r: r.append(dict(id=first, end_ns=2, begin_ns=1, tx=0, rx=0))),
        ("k0/samples.csv", "M47: extra events",
         lambda r: r.append(dict(id=first, begin_ns=1, end_ns=2, tx=0, rx=0))),
    ]


def socket_boundaries():
    # Exercise retained series even when every real smoke call is short.
    record = lib["socket_record"]
    event = dict(port=20000, finish_ns=21*MS, write_start_ns=100, write_end_ns=200,
                 read_start_ns=500, read_end_ns=20*MS, samples=2, errors=0, dropped=0,
                 first_tx=17, first_rx=0)
    first = ["mid", "250", "350", "17", "0"]
    last = ["mid", str(18*MS), str(19*MS), "0", "8"]
    rows = [first, last]
    stats = record(iter(rows), event, "mid", True)
    if (stats["n"], stats["tx"], stats["rx"], stats["max_gap_ns"]) != (2, 17, 8, 18*MS-350):
        raise AssertionError(("sample count, peaks or gap", stats))
    if sum(stats["intervals_ns"].values()) != event["finish_ns"]:
        raise AssertionError(("socket intervals", stats))

    # The edges of the conservative time bounds are inclusive. A sample
    # straddling one of them contributes no evidence for that side.
    for shift in (0, 1):
        bounds = {"before": (350-shift, MS), "after": (3*MS-shift, 5*MS)}
        call = dict(interval=(0, 21*MS), finish_ns=21*MS, bounds=bounds)
        lib["classify"](call, [], dict(stats), {})
        sides = call["socket"]["sides"]
        expected = ((17, 8) if not shift else (None, None))
        if (sides["before"]["tx"], sides["after"]["rx"]) != expected:
            raise AssertionError(("side coverage", shift, sides))

    # Samples may just touch the write/read boundaries. Loss counters must
    # survive aggregation even when valid observations have zero queue bytes.
    points = [["mid", "200", "500", "0", "0"], ["mid", "500", str(20*MS), "0", "0"]]
    zero = record(iter(points), dict(event, first_tx=0, errors=2), "mid", True)
    if (zero["errors"], zero["tx"], zero["rx"]) != (2, 0, 0):
        raise AssertionError(("lost sample accounting", zero))
    saturated = [first] + [["mid", str(i*MS), str(i*MS+50), "0", "0"] for i in range(1, 512)]
    long = dict(event, read_end_ns=600*MS, finish_ns=601*MS, samples=512, dropped=5)
    clipped = record(iter(saturated), long, "mid", True)
    if (clipped["n"], clipped["dropped"]) != (512, 5):
        raise AssertionError(("truncated sample accounting", clipped))

    for delta in (-1, 0, 1):
        # 15 ms is the retention threshold. It differs from the slow-call threshold.
        one = dict(event, finish_ns=15*MS+delta, read_end_ns=14*MS, samples=1)
        reader = iter([first])
        record(reader, one, "mid", True)
        if (next(reader, None) is not None) != (delta < 0):
            raise AssertionError(("series retention", delta))

    order = "M45: message order mid"
    interval = "M47: sample outside socket interval"
    bad = [
        (order, [first]), (order, [first, ["other", *last[1:]]]), (order, [first, last[:-1]]),
        (interval, [first, first]),
        (interval, [["mid", "199", "350", "17", "0"], last]),
        (interval, [["mid", "250", "249", "17", "0"], last]),
        (interval, [first, ["mid", "349", "600", "0", "0"]]),
        (interval, [first, ["mid", "500", str(20*MS+1), "0", "0"]]),
        (interval, [first, ["mid", "500", "600", "-1", "0"]]),
        (interval, [first, ["mid", "500", "600", "0", "-1"]]),
        (interval, [first, ["mid", "500", "600", str(2**32), "0"]]),
        ("M47: first sample", [["mid", "250", "501", "17", "0"], last]),
        ("M47: first sample", [["mid", "250", "350", "16", "0"], last]),
        ("M47: first sample", [["mid", "250", "350", "17", "1"], last]),
    ]
    for reason, broken in bad:
        try:
            record(iter(broken), event, "mid", True)
        except ValueError as exc:
            if str(exc) != reason:
                raise AssertionError((reason, broken, str(exc))) from exc
        else:
            raise AssertionError(("accepted invalid socket series", broken))
    return len(bad)


def calibration_pairs():
    # Compare on-minus-off in both directions. The off/on pairs must not be
    # formed by sorting the measured costs or by swapping the second sign.
    controls, trials = {}, []
    for number, latency in enumerate((50_000, 60_001, 58_000, 40_000)):
        enabled = number in (1, 2)
        row = dict(job_us=latency, parts=dict(job=latency*1000, finish=latency))
        batches = [dict(position=i, rows=[row]) for i in (0, 1)]
        costs = {}
        for arm in lib["ARMS"]:
            controls.setdefault((enabled, arm), []).extend(batches)
            costs[arm] = lib["costs"](batches, number+1, 100)
        trials.append(dict(enabled=enabled, costs=costs))
    for values in lib["calibration"](trials, controls, 100).values():
        pairs = [(s["off"], s["on"], s["job_p99_us"], s["cpu_ns"]) for s in values["directions"]]
        if pairs != [(0, 1, 10_001, 5*MS), (3, 2, 18_000, -5*MS)] or not values["contrast"]["exceeded"]:
            raise AssertionError(("calibration pairs", values))


def replay_boundaries():
    # The observation just touching a call from outside does not overlap.
    # A reading ending exactly at its right edge is fully contained.
    call = dict(interval=(100, 100+21*MS), finish_ns=21*MS, bounds=None)
    end = call["interval"][1]
    pulses = dict(redis=[(80, 20), (100, 50), (end-30, 30), (end, 10)],
                  idle=[(90, 20), (end-1, 30)], wake=[])
    for offset in (-1, 0):
        sample = 5*MS+offset
        socket = dict(samples=[(1, 2, 0, 0), (sample, sample+10, 0, 0)])
        lib["classify"](call, [], socket, pulses)
        if call["pulse_counts"] != dict(redis=dict(n=2, inside=2), idle=dict(n=2, inside=0),
                                         wake=dict(n=0, inside=0)):
            raise AssertionError(("pulse overlap", call))
        if (socket["later"], socket["after5"]) != (1, int(offset == 0)):
            raise AssertionError(("follow-up coverage", socket))

    # With 100 rows p99 is the second highest value. Removing a duration
    # changes which ID supplies it, and 'other' must leave finish intact.
    empty = dict.fromkeys(("wait", "inbox", "connect", "begin", "body", "commit", "finish", "ack", "rest"), 0)
    parts = [dict(empty, job=100, wait=50), dict(empty, job=90, rest=30, finish=25),
             dict(empty, job=80)] + [dict(empty, job=10)]*97
    reduced = lib["without"](parts)
    if (reduced["wait"], reduced["finish"], reduced["other"]) != (80, 80, 85):
        raise AssertionError(("re-ranked p99", reduced))

    def review(target=True, interference=False, **changes):
        control = dict(group="control", exceeded=False, alerts=[])
        control.update(changes)
        return lib["review"](False, True, interference, target, dict(errors=0, dropped=0), [control])

    if (review(), review(None), review(False), review(exceeded=True), review(alerts=[0])) != (
            "within protocol", "coverage unknown", "hold", "hold", "hold"):
        raise AssertionError("control or coverage review")
    if review(None, interference=True) != "hold":
        raise AssertionError("missing slow calls must not hide interference")


def decision_boundaries(folder):
    for version, reference in (("go1.26.12", 1), ("go1.27.0", 0)):
        for i, expected in enumerate([False, True, True, False]):
            number, enabled, plan, totals = lib["layout"](version, False, f"k{i}")
            if ((number, enabled) != (reference, expected) or plan[1][1] != "online" or
                    [w[2] for w in plan] != [12, 8, 8, 12] or totals != (3328, 832, 0, 40, 80)):
                raise AssertionError(("calibration order", version, i, plan, totals))

    # Both limits are strict. Calibration uses the pooled 10% / 10 ms rule.
    for factor in (10, 20):
        for before in (50_000, 100_000, 150_009):
            limit = max(factor*1000, before*factor//100)
            for step in (-1, 0, 1):
                change = dict(before=before, delta=limit+step)
                if lib["paired"]["exceeds"](change, factor) != (step > 0):
                    raise AssertionError(("p99 threshold", factor, change))

    windows = lib["load"](folder/"r0/run.json")["windows"]
    for arm in lib["ARMS"]:
        first, last = [next(s for s in reversed(w["samples"]) if s["arm"] == arm)
                       for w in (windows[0], windows[-1])]
        for growth in (1023, 1024):
            last["heap_objects"] = first["heap_objects"]+growth
            if lib["resources"](windows, arm)["bounded"] != (growth < 1024):
                raise AssertionError(("heap growth", arm, growth))

    # A skew exceeding the margin by one ns must remove cross-clock evidence
    # while retaining the per-connection measurements from the monotonic clock.
    for skew in (MS-2000, MS-1999):
        call = dict(interval=(0, 21*MS+skew), finish_ns=21*MS, bounds=None)
        socket = dict(samples=[(MS+100, MS+200, 0, 0)])
        lib["classify"](call, [(100, 200, 1, 8, 0, 1, 0, 9)], socket, {"redis": [(100, 100)]})
        aligned = skew == MS-2000
        if ((call["queues"] is not None, call["pulse_counts"] is not None, socket["sides"], socket["later"])
                != (aligned, aligned, {}, 0)):
            raise AssertionError(("clock margin", skew, call))
        if aligned and (call["queues"]["inside"], call["pulse_counts"]["redis"]["inside"]) != (1, 1):
            raise AssertionError(("clock margin coverage", call))

    # No natural slow calls means no coverage verdict. An exact 30 ms event
    # stays in the first bucket, and a queue overlap need not be contained.
    empty = lib["coverage"]([])
    if any(group["target"] is not None for group in empty.values()):
        raise AssertionError(("coverage without slow calls", empty))
    for hits in (8, 9):
        stalls = [dict(finish_ns=30*MS+int(i == 9), largest="unknown", queues=dict(n=1, inside=0),
                       socket=dict(n=int(i < hits)+int(i < 2), later=int(i < 2), after5=int(i == 0),
                                   max_gap_ns=(i+1)*MS)) for i in range(10)]
        stalls[-1]["queues"] = None
        stats = lib["coverage"]([dict(stalls=stalls)])
        total = stats["all"]
        if (stats["to30"]["n"], stats["over30"]["n"], total["target"], total["port_inside"],
                total["port_overlap"], total["unaligned"], total["repeated_sample"], total["after5"],
                total["max_gap_ns"]) != (9, 1, hits == 9, 0, 9, 1, 2, 1, 10*MS):
            raise AssertionError(("coverage threshold", stats))


def check_slice():
    def batch(tick, job, sync):
        return dict(tick=tick, rows=[dict(job_us=job)], bin_max_ps=sync, redo_max_ps=sync)
    batches = [batch(89, 3, 20*10**9+1), batch(90, 50_000, 20*10**9),
               batch(149, 50_001, 20*10**9+1), batch(150, 4, 0)]
    stats = lib["exploratory"](batches, batches)
    if (stats["buckets"], stats["remaining"], stats["p99_us"], stats["inside"], stats["outside"]) != (
            [0, 0, 1, 1, 1, 1, 0, 0, 0], 2, 4,
            dict(n=2, slow=1, sync=1, both=1), dict(n=2, slow=0, sync=1, both=0)):
        raise AssertionError(("exploratory tick and sync boundaries", stats))


def check_totals(report):
    if report["mode"] != "smoke" or report["review"] != "smoke only":
        raise AssertionError("expected smoke results")
    for trial in report["trials"]:
        for case in trial["cases"].values():
            for phase in lib["PHASES"]:
                if "without_ns" not in case["windows"][phase]:
                    raise AssertionError(("missing per-round re-ranking", trial["name"], phase))
    for key, expected in (("calibration_total", (2560, 640, 0, 32, 64, 640, 320, 320)),
                          ("total", (2560, 544, 192, 32, 64, 544, 272, 544))):
        counts = report[key]
        actual = tuple(counts[k] for k in ("http", "committed", "rejected", "seconds", "bursts",
                                            "finish", "timeline", "socket"))
        if actual != expected or counts["connected"]+counts["reset"] != counts["finish"]:
            raise AssertionError((key, counts))


def main(source):
    with tempfile.TemporaryDirectory() as tmp:
        folder = Path(tmp)
        for trial in ("k0", "k1", "r0", "r1"):
            shutil.copytree(source/trial, folder/trial)
        baseline = lib["report"](folder, True)
        check_totals(baseline)
        tests = cases(folder)
        for test in tests:
            reject(folder, *test)
        check_slice()
        calibration_pairs()
        replay_boundaries()
        decision_boundaries(folder)
        n = socket_boundaries()
        if lib["report"](folder, True) != baseline:
            raise AssertionError("inputs changed after replay")
        print(f"M47: {len(tests)} invalid smoke records and {n} invalid socket series rejected, boundaries checked")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    main(parser.parse_args().folder)
