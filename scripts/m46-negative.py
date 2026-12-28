"""Reject damaged M46 smoke measurements in a disposable copy of both trials."""
import argparse
import csv
import json
from pathlib import Path
import runpy
import shutil
import tempfile

lib = runpy.run_path(str(Path(__file__).with_name("m46-report.py")))
MS = lib["MS"]


def read_csv(path):
    with path.open(newline="") as f:
        return list(csv.DictReader(f, strict=True))


def reject(folder, names, reason, edit):
    files = (names,) if isinstance(names, str) else names
    originals = {folder/name: (folder/name).read_bytes() for name in files}
    try:
        for path, original in originals.items():
            if path.suffix == ".csv":
                rows = read_csv(path)
                edit(rows)
                with path.open("w", newline="") as f:
                    writer = csv.DictWriter(f, fieldnames=list(rows[0]), lineterminator="\n")
                    writer.writeheader()
                    writer.writerows(rows)
            else:
                data = json.loads(original)
                edit(data)
                path.write_text(json.dumps(data))
        try:
            lib["report"](folder, True)
        except ValueError as exc:
            if str(exc) != reason:
                raise AssertionError(f"{names}: expected {reason!r}, got {str(exc)!r}") from exc
        else:
            raise AssertionError(f"{names}: accepted invalid input, expected {reason!r}")
    finally:
        for path, original in originals.items():
            path.write_bytes(original)


def reorder(rows):
    rows[0] = dict(reversed(rows[0].items()))


def redis(windows, **changes):
    for w in windows:
        if w["before"]:
            for side in ("before", "after"):
                w[side].update(changes)


def change_pool(run, arm, **changes):
    for w in run["windows"]:
        for s in w["samples"]:
            if s["arm"] == arm:
                s["pools"]["0"].update(changes)


def change_connection(rows, opened=True, **changes):
    next(r for r in rows if int(r["connect_count"]) == int(opened)).update(changes)


def hide_stage(rows, key):
    # Preserve the total so this tests missing stages independently of bad sums.
    event = next(r for r in rows if r["connect_count"] == "1")
    other = "auth_ns" if key == "tcp_ns" else "tcp_ns"
    event[other] = int(event[other])+int(event[key])
    event[key] = 0


def sparse_pulses(rows):
    wake = [r for r in rows if r["source"] == "wake"]
    rows[:] = [r for r in rows if r["source"] != "wake" or r is wake[0] or r is wake[-1]]


def no_sockets(rows, side):
    for r in rows:
        r.update({side+k: 0 for k in ("_n", "_tx", "_rx")})


def truncate(rows):
    del rows[2:]


def invalid_clock(data):
    data["anchors"]["pre12"][0][2] = -1


def cases(folder):
    run = lib["load"](folder/"r0/run.json")
    outage, control = ("r0", "r1") if run["windows"][1]["window"] == "offline" else ("r1", "r0")
    start = lib["load"](folder/"r0/clocks.json")["anchors"]["pre12"][0][1]
    both = ("r1/stock.json", "r1/keep.json")
    events, queues = "r0/events.csv", "r0/pre12-queues.csv"
    records = read_csv(folder/events)
    first = records[0]["id"]
    offline = next(r["trial"] for r in read_csv(folder/outage/"latency.csv") if r["window"] == "offline")

    def reused(d):
        windows = d["windows"]
        redis(windows[:1] if windows[1]["window"] == "offline" else windows,
              run_id=run["windows"][0]["before"]["run_id"])

    def sparse_queues(rows):
        # Keep both window fences and a valid two-sided sample inside them.
        rows[:] = [rows[0], rows[1], rows[-1]]
        rows[1].update(start_ns=start+1, app_begin_offset_ns=1, app_end_offset_ns=2, span_ns=3,
                       app_n=1, redis_n=1, app_tx=0, app_rx=0, redis_tx=0, redis_rx=0)
        rows[-1]["seq"] = 2

    def shift_call(rows):
        for field in ("start_ns", "end_ns"):
            rows[0][field] = int(rows[0][field])+30_000_000_000
        rows[0]["monitor_us"] = int(rows[0]["monitor_us"])+30_000_000

    return [
        ("r0/stock.json", "M46: deployment", lambda d: d.update(redis="v9.17.2")),
        (both, "M46: deployment", lambda d: d.update(candidate="0"*40)),
        (both, "M46: deployment", lambda d: d.update(config_sha256={})),
        (both, "M46: instrumented sources", lambda d: d["sources"].update({"connect.patch": "0"*64})),
        (both, "M46: different binaries", lambda d: d.update(app_sha256="0"*64)),
        ("r1/clocks.json", "M46: control", lambda d: d.update(reference=0)),
        ("r0/clocks.json", "M46: control", lambda d: d.update(idle_image=run["images"][0])),
        ("r1/run.json", "M46: hardware or service drift", lambda d: d.update(clock_ticks=run["clock_ticks"]+1)),
        ("r1/run.json", "M46: overlapping trials", lambda d: d.update(started=run["finished"])),
        ("r0/run.json", "M43: wrong run environment", lambda d: d.update(mysql=[d["mysql"][0], "0", "1", "1", "4096"])),
        ("r0/run.json", "M46: reused Redis or version", lambda d: redis(d["windows"], redis_version="8.2.0")),
        ("r0/run.json", "M46: reused Redis or version",
         lambda d: redis(d["windows"][-1:], redis_version=d["windows"][0]["before"]["redis_version"]+"1")),
        ("r1/run.json", "M46: hardware or service drift",
         lambda d: redis(d["windows"], redis_version=d["windows"][0]["before"]["redis_version"]+"1")),
        ("r1/run.json", "M46: reused Redis or version", reused),
        ("r0/run.json", "M41: Redis AOF configuration or status mismatch",
         lambda d: d["windows"][0]["before"].update(appendfsync="no")),
        ("r0/run.json", "M41: misplaced or missing local fsync probe",
         lambda d: d["windows"][0]["after"].update(waitaof_us=None)),
        (outage+"/run.json", "M43: Redis active in offline window",
         lambda d: d["windows"][1].update(before=d["windows"][0]["after"])),
        (outage+"/run.json", "M43: missing Redis restart",
         lambda d: redis(d["windows"][2:], run_id=d["windows"][0]["after"]["run_id"])),
        (control+"/run.json", "M43: Redis counter drift", lambda d: redis(d["windows"][1:], run_id="0"*40)),
        ("r0/run.json", "M43: bad schedule", lambda d: d["windows"][1].update(workers=4)),
        ("r0/run.json", "M43: live scope or ledger", lambda d: d["windows"][0]["samples"][0].update(active=1)),
        ("r0/run.json", "M43: SQL resource limit", lambda d: change_pool(d, "stock", Idle=3, OpenConnections=3)),
        ("r0/run.json", "M43: SQL resource limit", lambda d: change_pool(d, "keep", Idle=13, OpenConnections=13)),
        ("r0/run.json", "M43: SQL resource limit", lambda d: change_pool(d, "keep", MaxOpenConnections=12)),
        ("r0/run.json", "M43: SQL resource limit", lambda d: change_pool(d, "keep", InUse=1)),
        ("r0/run.json", "M46: idle policy witness", lambda d: change_pool(d, "keep", Idle=2, OpenConnections=2)),
        ("r0/run.json", "M46: unexpected expiry", lambda d: change_pool(d, "keep", MaxIdleTimeClosed=1)),
        ("r0/run.json", "M46: unexpected expiry", lambda d: change_pool(d, "stock", MaxLifetimeClosed=1)),
        ("r0/run.json", "M43: ledger or Redis restart", lambda d: d["ledger"][0].update(ids_sha256="0"*64)),
        ("r0/run.json", "M43: ledger or Redis restart", lambda d: d["ledger"][-1].update(pending=1)),
        ("r0/run.json", "M43: ledger or Redis restart", lambda d: d["ledger"][-1].update(writes=0)),
        ("r0/run.json", "M43: drain mismatch", lambda d: d["drains"]["keep"].update(closed_resources=False)),
        ("r0/latency.csv", "M43: column mismatch", reorder),
        ("r0/latency.csv", "M43: duplicate ID or wrong partition", lambda r: r[0].update(slot=-1)),
        ("r0/latency.csv", "M43: status "+first, lambda r: r[0].update(job_code=503)),
        ("r0/latency.csv", "M43: invalid spans "+first, lambda r: r[0].update(body_ns=10**15)),
        ("r0/latency.csv", "M43: parameter mode", lambda r: r[0].update(prepares=3)),
        (outage+"/latency.csv", "M43: unexpected work offline",
         lambda r: next(x for x in r if x["window"] == "offline").update(commit_ns=1)),
        (outage+"/latency.csv", "M43: status "+offline+"-offline-000000-00",
         lambda r: next(x for x in r if x["window"] == "offline").update(cache_code=200)),
        ("r0/bursts.csv", "M43: MySQL trace overflow", lambda r: r[0].update(events=4096)),
        ("r0/bursts.csv", "M43: scheduler or SQL pool", lambda r: r[0].update(pool_waits=1)),
        ("r0/bursts.csv", "M43: unaccounted pool counter MaxIdleClosed",
         lambda r: r[0].update(idle_closed=int(r[0]["idle_closed"])+1)),
        ("r0/clocks.json", "M46: online clock inventory", lambda d: d["anchors"].pop("post12")),
        ("r0/clocks.json", "M45: clock boundaries", invalid_clock),
        ("r0/pre12.csv", "M45: probe columns", reorder),
        ("r0/pre12.csv", "M45: probe timing", lambda r: r.insert(0, r[0])),
        ("r0/pre12.csv", "M46: insufficient sampling", sparse_pulses),
        (queues, "M46 queues: columns", reorder),
        (queues, "M46 queues: sample order or duration", lambda r: r.pop(1)),
        (queues, "M46 queues: sample order or duration", lambda r: r[1].update(start_ns=r[0]["start_ns"])),
        (queues, "M46 queues: sample order or duration", lambda r: r[0].update(span_ns=0)),
        (queues, "M46 queues: sample order or duration",
         lambda r: r[0].update(app_begin_offset_ns=r[0]["app_end_offset_ns"])),
        (queues, "M46 queues: socket count or bytes", lambda r: r[0].update(app_rx=-1)),
        (queues, "M46 queues: socket count or bytes", lambda r: r[0].update(redis_n=0, redis_tx=1)),
        (queues, "M46 queues: socket count or bytes", lambda r: r[0].update(app_n=65536)),
        (queues, "M46 queues: empty side", lambda r: no_sockets(r, "app")),
        (queues, "M46 queues: empty side", lambda r: no_sockets(r, "redis")),
        (queues, "M46 queues: window coverage", truncate),
        (queues, "M46: insufficient sampling", sparse_queues),
        (events, "M46: event columns", reorder),
        (events, "M45: message order "+first, lambda r: r.insert(0, r.pop(1))),
        (events, "M45: message order "+records[-1]["id"], lambda r: r.pop()),
        (events, "M46: extra events", lambda r: r.append(r[0])),
        (events, "M45: finish duration", lambda r: r[0].update(count=2)),
        (events, "M45: wall clock drift", lambda r: r[0].update(end_ns=r[0]["start_ns"])),
        (events, "M45: wrong observation batch", shift_call),
        (events, "M45: server outside call", lambda r: r[0].update(monitor_us=0)),
        (events, "M45: server outside call", lambda r: r[0].update(execute_us=10**12)),
        (events, "M45: statement order", lambda r: r[0].update(lock_ns=r[0]["receipt_ns"])),
        (events, "M45: connection callbacks", lambda r: r[0].update(connect_ns=10**15)),
        (events, "M46: open or reset", lambda r: change_connection(r, connect_count=0)),
        (events, "M46: open or reset", lambda r: change_connection(r, connect_count=2)),
        (events, "M46: open or reset", lambda r: change_connection(r, False, reset_ns=0)),
        (events, "M46: unexpected initialization SQL", lambda r: change_connection(r, session_writes=1)),
        (events, "M46: unexpected initialization SQL", lambda r: change_connection(r, session_ns=1)),
        (events, "M46: connection split", lambda r: change_connection(r, False, tcp_ns=1)),
        (events, "M46: connection split", lambda r: change_connection(r, driver_ns=10**12)),
        *((events, "M46: connection split", lambda r, k=k: hide_stage(r, k))
          for k in ("tcp_ns", "greeting_ns", "auth_ns", "driver_ns")),
    ]


def boundaries(folder):
    for pct in (10, 20):
        for before in (50_000, 100_000, 150_009):
            limit = max(pct*1000, before*pct//100)
            for step in (-1, 0, 1):
                if lib["paired"]["exceeds"](dict(before=before, delta=limit+step), pct) != (step > 0):
                    raise AssertionError(("p99 threshold", pct, before, step))

    windows = lib["load"](folder/"r0/run.json")["windows"]
    for arm in lib["ARMS"]:
        first, last = [next(s for s in reversed(w["samples"]) if s["arm"] == arm)
                       for w in (windows[0], windows[-1])]
        for growth in (1023, 1024):
            last["heap_objects"] = first["heap_objects"] + growth
            if lib["resources"](windows, arm)["bounded"] != (growth < 1024):
                raise AssertionError(("heap growth", arm, growth))

    # One slow trial is an alert. Two in the same group and arm count as repeated.
    pair = [dict(position=pos, rows=[dict(job_us=50_000, connect=0)]) for pos in (0, 1)]
    grouped = {(g, a, w): pair for g in ("outage", "control") for a in lib["ARMS"] for w in ("pre12", "post12")}
    trials = []
    for n, group in enumerate(["outage"]*3+["control"]*3):
        cases = {"stock": dict(exceeded=n < 2), "keep": dict(exceeded=n < 1)}
        trials.append(dict(number=n, group=group, cases=cases))
    for result in lib["combine"](trials, grouped):
        if result["repeated"] != (result["group"] == "outage" and result["arm"] == "stock"):
            raise AssertionError("repeated alert")

    # Crossing the observation boundary is not the same as a fully enclosed sample.
    samples = [(100, 110, 1, 8, 0, 1, 0, 9), (130, 140, 1, 0, 0, 1, 0, 0)]
    for start, end, n, inside, tx in ((105, 130, 1, 0, 8), (100, 110, 1, 1, 8),
                                      (110, 130, 0, 0, None), (130, 141, 1, 1, 0)):
        q = lib["queues"].overlap(samples, start, end)
        if (q["n"], q["inside"], q["app_tx"]) != (n, inside, tx):
            raise AssertionError(("queue coverage", start, end, q))

    # The latency ranking must change when subtracting each job's own cost.
    rows = [dict(job_us=90_000, connect=40*MS), dict(job_us=80_000, connect=0)]
    stats = lib["pooled"]([dict(rows=rows)])
    if stats["connected"] != 1 or stats["job_us"]["p99"] != 90_000 or stats["without_ns"]["p99"] != 80*MS:
        raise AssertionError(("adjusted order", stats))

    # A measured slow finish requires more than 20 ms. Mark the observation
    # unavailable when the skew plus its clock margin exceeds one ms.
    for length, skew, slow, covered in ((20*MS, 0, False, False), (20*MS+1, 0, True, True),
                                        (21*MS, MS-2000, True, True), (21*MS, MS-1999, True, False)):
        row = dict(job_us=50_000, until_begin_ns=100, begin_ns=10, body_ns=50, commit_ns=10,
                   wait_ns=50, inbox_ns=200, ack_ns=50)
        event = dict(start_ns=MS, end_ns=MS+length+skew, finish_ns=length, monitor_us=2000,
                     execute_us=10, count=1, connect_ns=0, reset_ns=10)
        for i, op in enumerate(lib["old"]["OPERATIONS"], 1):
            event[op+"_ns"] = i*10
            event[op+"_prepare_ns"] = 5
        lib["old"]["observe"](row, event, dict(start_ms=0, end_ms=50), (0, 0), {"redis": [(MS, 10)]})
        if ("probes" in row) != slow or (row.get("probes", {}).get("redis") is not None) != covered:
            raise AssertionError(("slow call or skew boundary", length, skew))


def main(source):
    with tempfile.TemporaryDirectory() as tmp:
        folder = Path(tmp)
        for name in ("r0", "r1"):
            shutil.copytree(source/name, folder/name)
        baseline = lib["report"](folder, True)
        total = baseline["total"]
        counts = tuple(total[k] for k in ("http", "committed", "rejected", "seconds", "bursts", "finish"))
        if (baseline["review"] != "smoke only" or counts != (2560, 544, 192, 32, 64, 544)
                or total["connected"] + total["reset"] != 544):
            raise AssertionError(("smoke coverage", total))
        tests = cases(folder)
        for test in tests:
            reject(folder, *test)
        boundaries(folder)
        if lib["report"](folder, True) != baseline:
            raise AssertionError("inputs changed after replay")
        print(f"M46: {len(tests)} invalid smoke records rejected, threshold boundaries checked")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    main(parser.parse_args().folder)
