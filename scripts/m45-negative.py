"""Damage disposable copies of M45 smoke inputs and check each rejection reason."""
import argparse
import csv
import json
from pathlib import Path
import runpy
import shutil
import tempfile

lib = runpy.run_path(str(Path(__file__).with_name("m45-report.py")))


def read_csv(path):
    with path.open(newline="") as f:
        return list(csv.DictReader(f, strict=True))


def reject(folder, files, expected, edit):
    names = (files,) if isinstance(files, str) else files
    originals = {folder/name: (folder/name).read_bytes() for name in names}
    for path, raw in originals.items():
        if path.suffix == ".csv":
            rows = read_csv(path)
            edit(rows)
            with path.open("w", newline="") as f:
                writer = csv.DictWriter(f, fieldnames=list(rows[0]), lineterminator="\n")
                writer.writeheader()
                writer.writerows(rows)
        else:
            data = json.loads(raw)
            edit(data)
            path.write_text(json.dumps(data))
    try:
        lib["report"](folder, True)
    except ValueError as exc:
        if str(exc) != expected:
            raise AssertionError(f"{files}: expected {expected!r}, got {str(exc)!r}") from exc
    else:
        raise AssertionError(f"accepted invalid {files}: {expected}")
    finally:
        for path, raw in originals.items():
            path.write_bytes(raw)


def reorder(rows):
    rows[0] = dict(reversed(rows[0].items()))


def cases(folder):
    run = lib["load"](folder/"r0/run.json")
    outage, control = ("r0", "r1") if run["windows"][1]["window"] == "offline" else ("r1", "r0")
    events = read_csv(folder/"r0/events.csv")
    first = events[0]["id"]
    timeline = read_csv(folder/"r0/timeline.csv")
    detail = timeline[0]["id"]
    both = ("r1/plain.json", "r1/detail.json")

    def redis(windows, **changes):
        for w in windows:
            if w["before"]:
                for side in ("before", "after"):
                    w[side].update(changes)

    def reuse_process(d):
        # Change only the first Redis lifetime, preserving all intra-trial restarts.
        windows = d["windows"]
        redis(windows[:1] if windows[1]["window"] == "offline" else windows,
              run_id=run["windows"][0]["before"]["run_id"])

    def shift_call(rows):
        row = rows[0]
        for field in ("start_ns", "end_ns"):
            row[field] = int(row[field])+30_000_000_000
        row["monitor_us"] = int(row["monitor_us"])+30_000_000

    def drop_wake(rows):
        rows[:] = [r for r in rows if r["source"] != "wake"]

    def broken_clock(data):
        data["anchors"]["pre12"][0][2] = -1

    def exceed_outer_finish(rows):
        # Keep the HTTP residual, wall-clock tolerance and Redis timestamps valid.
        # Only the independent detail timeline can reject this extra nanosecond.
        by_id = {r["id"]: r for r in rows}
        requests = read_csv(folder/"r0/latency.csv")
        residual = {
            f"{r['trial']}-{r['window']}-{int(r['tick']):06d}-{int(r['worker']):02d}":
                int(r["job_us"])*1000-sum(int(r[k]) for k in ("wait_ns", "inbox_ns", "ack_ns"))
            for r in requests
        }
        for hook in timeline:
            event = by_id[hook["id"]]
            length = int(hook["finish_end_ns"])-int(hook["finish_start_ns"])+1
            wall = int(event["end_ns"])-int(event["start_ns"])
            if length < residual[hook["id"]] and abs(wall-length) <= lib["MS"]:
                event["finish_ns"] = length
                return
        raise AssertionError("no detail call with spare HTTP time")

    return [
        ("r0/detail.json", "M45: deployment mismatch", lambda d: d.update(redis="v9.17.2")),
        (both, "M45: build input", lambda d: d["sources"].update({"observe.patch": "0"*64})),
        (both, "M45: build changed across repeats", lambda d: d.update(app_sha256="0"*64)),
        ("r1/clocks.json", "M45: control deployment", lambda d: d.update(reference=4)),
        ("r0/clocks.json", "M45: control deployment", lambda d: d.update(idle_image=run["images"][0])),
        ("r1/run.json", "M45: host or service drift", lambda d: d.update(clock_ticks=run["clock_ticks"]+1)),
        ("r1/run.json", "M45: overlapping trials", lambda d: d.update(started=run["finished"])),
        ("r1/run.json", "M45: reused Redis or wrong version", reuse_process),
        ("r0/run.json", "M45: reused Redis or wrong version", lambda d: redis(d["windows"], redis_version="8.2.0")),
        (outage+"/run.json", "M43: missing Redis restart",
         lambda d: redis(d["windows"][2:], run_id=d["windows"][0]["after"]["run_id"])),
        (control+"/run.json", "M43: Redis counter drift", lambda d: redis(d["windows"][1:], run_id="0"*40)),
        ("r0/run.json", "M43: bad schedule", lambda d: d["windows"][1].update(workers=4)),
        ("r0/run.json", "M43: live scope or ledger", lambda d: d["windows"][0]["samples"][0].update(active=1)),
        ("r0/run.json", "M43: SQL resource limit",
         lambda d: d["windows"][0]["samples"][0]["pools"]["8"].update(InUse=1)),
        ("r0/run.json", "M43: ledger or Redis restart", lambda d: d["ledger"][0].update(ids_sha256="0"*64)),
        ("r0/run.json", "M43: ledger or Redis restart", lambda d: d["ledger"][-1].update(pending=1)),
        ("r0/run.json", "M43: ledger or Redis restart", lambda d: d["ledger"][-1].update(writes=0)),
        ("r0/run.json", "M43: drain mismatch", lambda d: d["drains"]["detail"].update(active=1)),
        ("r0/latency.csv", "M43: column mismatch", reorder),
        ("r0/latency.csv", "M43: duplicate ID or wrong partition", lambda r: r[0].update(slot=-1)),
        ("r0/latency.csv", "M43: status "+first, lambda r: r[0].update(job_code=503)),
        ("r0/latency.csv", "M43: invalid spans "+first, lambda r: r[0].update(body_ns=10**15)),
        ("r0/latency.csv", "M43: parameter mode", lambda r: r[0].update(prepares=3)),
        (outage+"/latency.csv", "M43: unexpected work offline",
         lambda r: next(x for x in r if x["window"] == "offline").update(commit_ns=1)),
        ("r0/bursts.csv", "M43: MySQL trace overflow", lambda r: r[0].update(events=4096)),
        ("r0/bursts.csv", "M43: unaccounted pool counter WaitDuration",
         lambda r: r[0].update(pool_ns=int(r[0]["pool_ns"])+1)),
        ("r0/clocks.json", "M45: clock windows", lambda d: d["anchors"].pop("post12")),
        ("r0/clocks.json", "M45: clock boundaries", broken_clock),
        ("r0/pre12.csv", "M45: probe columns", reorder),
        ("r0/pre12.csv", "M45: probe kind", lambda r: r[0].update(source="unknown")),
        ("r0/pre12.csv", "M45: probe timing", lambda r: r.insert(0, r[0])),
        ("r0/pre12.csv", "M45: probe timing",
         lambda r: next(x for x in r if x["source"] == "redis").update(elapsed_ns=0)),
        ("r0/pre12.csv", "M45: probe window", drop_wake),
        ("r0/events.csv", "M45: event columns", reorder),
        ("r0/events.csv", "M45: message order "+first, lambda r: r.insert(0, r.pop(1))),
        ("r0/events.csv", "M45: message order "+events[-1]["id"], lambda r: r.pop()),
        ("r0/events.csv", "M45: trailing observations", lambda r: r.append(r[0])),
        ("r0/events.csv", "M45: finish duration", lambda r: r[0].update(count=2)),
        ("r0/events.csv", "M45: finish duration", lambda r: r[0].update(finish_ns=0)),
        ("r0/events.csv", "M45: nested intervals", exceed_outer_finish),
        ("r0/events.csv", "M45: wall clock drift",
         lambda r: r[0].update(end_ns=r[0]["start_ns"])),
        ("r0/events.csv", "M45: wrong observation batch", shift_call),
        ("r0/events.csv", "M45: server outside call", lambda r: r[0].update(monitor_us=0)),
        ("r0/events.csv", "M45: server outside call", lambda r: r[0].update(execute_us=10**12)),
        ("r0/events.csv", "M45: connection callbacks", lambda r: r[0].update(connect_ns=10**15)),
        ("r0/events.csv", "M45: connection callbacks", lambda r: r[0].update(reset_ns=10**15)),
        ("r0/events.csv", "M45: statement order", lambda r: r[0].update(lock_ns=r[0]["receipt_ns"])),
        ("r0/events.csv", "M45: statement order", lambda r: r[0].update(write_prepare_ns=0)),
        ("r0/events.csv", "M45: statement order", lambda r: r[0].update(mark_prepare_ns=10**15)),
        ("r0/timeline.csv", "M45: timeline columns", reorder),
        ("r0/timeline.csv", "M45: message order "+detail, lambda r: r[0].update(id=r[1]["id"])),
        ("r0/timeline.csv", "M45: trailing observations", lambda r: r.append(r[0])),
        ("r0/timeline.csv", "M44: HTTP boundary "+detail, lambda r: r[0].update(handler_ns=0)),
        ("r0/timeline.csv", "M44: command order "+detail, lambda r: r[0].update(read_start_ns=r[0]["group_start_ns"])),
        ("r0/timeline.csv", "M45: nested intervals", lambda r: r[0].update(inbox_end_ns=int(r[0]["inbox_end_ns"])-1)),
    ]


def boundaries(folder):
    # Integer microseconds, with ties and nonintegral relative bounds.
    for pct in (10, 20):
        for before in (50_000, 100_000, 150_000, 150_009):
            limit = max(pct*1000, before*pct//100)
            for step in (-1, 0, 1):
                if lib["exceeds"](dict(before=before, delta=limit+step), pct) != (step > 0):
                    raise AssertionError((pct, before, step))
    windows = lib["load"](folder/"r0/run.json")["windows"]
    start, end = [next(s for s in reversed(w["samples"]) if s["arm"] == "detail")
                  for w in (windows[0], windows[-1])]
    for growth in (1023, 1024):
        end["heap_objects"] = start["heap_objects"]+growth
        if lib["resources"](windows, "detail")["bounded"] != (growth < 1024):
            raise AssertionError(("heap growth", growth))

    # A pulse ending at the start does not overlap. No probe is different from zero latency.
    pulses = [(0, 10), (10, 20), (40, 10)]
    for a, b, expected in ((8, 10, 10), (10, 11, 20), (29, 31, 20), (30, 40, None)):
        if lib["overlap"](pulses, a, b) != expected:
            raise AssertionError(("pulse overlap", a, b))

    # MONITOR need not be the beginning of the execution interval.
    for t, cost, expected in ((1, 4, "after"), (9, 4, "before"), (4, 7, "server"),
                              (5, 1, "unknown"), (11, 1, "unknown")):
        bounds, side = lib["boundaries"](t, cost, 10)
        if side != expected or (t > 10) != (bounds is None):
            raise AssertionError(("execution bounds", t, cost, side, bounds))

    if lib["boundaries"](0, 500_000, 25_000_000, 1_000_001) != (None, "unknown"):
        raise AssertionError("attributed a call with uncertain wall time")

    # Same batch alone is insufficient. Require two slots in flight together for at least 5 ms.
    def slow(mid, slot, start):
        return dict(id=mid, slot=slot, interval=(start, start+25_000_000), probes={}, uncertain=False,
                    parts=dict(finish=25_000_000, to_monitor=1_000_000, server=0, remainder=24_000_000))

    skewed = slow("a", 16, 0)
    skewed["interval"] = (0, 4_000_000)
    batch = dict(tick=0, rows=[skewed])
    rows, common = lib["stalls"]({(0, "post12", "plain", 0): [batch]})
    if common or rows[0]["bounds"] is not None:
        raise AssertionError("used skewed interval for attribution")

    for slot, start, expected in ((16, 0, False), (17, 20_000_001, False), (17, 20_000_000, True)):
        batch = dict(tick=0, rows=[slow("a", 16, 0), slow("b", slot, start)])
        rows, common = lib["stalls"]({(0, "post12", "plain", 8): [batch]})
        if len(rows) != 2 or bool(common) != expected:
            raise AssertionError(("concurrent stalls", slot, start))


def main(source):
    with tempfile.TemporaryDirectory() as tmp:
        folder = Path(tmp)
        for name in ("r0", "r1"):
            shutil.copytree(source/name, folder/name)
        baseline = lib["report"](folder, True)
        counts = tuple(baseline["total"][k] for k in ("http", "committed", "rejected", "finish", "timeline"))
        if baseline["review"] != "smoke only" or counts != (2560, 544, 192, 544, 272):
            raise AssertionError(("unexpected smoke coverage", counts))
        tests = cases(folder)
        for test in tests:
            reject(folder, *test)
        boundaries(folder)
        print(f"M45: {len(tests)} invalid smoke records rejected, threshold boundaries checked")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    main(parser.parse_args().folder)
