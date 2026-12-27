"""Reject damaged copies of M44 smoke inputs at the intended validation step."""
import argparse
import csv
import json
from pathlib import Path
import runpy
import shutil
import tempfile

lib = runpy.run_path(str(Path(__file__).with_name("m44-report.py")))
FILES = ("plain.json", "detail.json", "calibration.json", "run.json",
         "latency.csv", "bursts.csv", "schedule.csv", "timeline.csv", "markers.csv")


def read_csv(path):
    with path.open(newline="") as f:
        return list(csv.DictReader(f, strict=True))


def reject(folder, filename, expected, edit):
    path = folder / filename
    original = path.read_bytes()
    if path.suffix == ".csv":
        rows = read_csv(path)
        edit(rows)
        with path.open("w", newline="") as f:
            writer = csv.DictWriter(f, fieldnames=list(rows[0]), lineterminator="\n")
            writer.writeheader()
            writer.writerows(rows)
    else:
        doc = json.loads(original)
        edit(doc)
        path.write_text(json.dumps(doc))
    try:
        lib["report"](folder, True)
    except ValueError as exc:
        if str(exc) != expected:
            raise AssertionError(f"{filename}: expected {expected!r}, got {str(exc)!r}") from exc
    else:
        raise AssertionError(f"accepted invalid {filename}: {expected}")
    finally:
        path.write_bytes(original)


def reorder(rows):
    rows[0] = dict(reversed(rows[0].items()))


def shorten_calibration(data):
    row = next(r for r in data["rows"] if r["id"] == "cal-inbox")
    row["inbox_end_ns"] = row["inbox_start_ns"] + 24_999_999


def cases(folder):
    timeline = read_csv(folder / "timeline.csv")
    first = timeline[0]["id"]
    schedule = read_csv(folder / "schedule.csv")
    offline = next(r["id"] for r in schedule if "-offline-" in r["id"])
    # The last window is online. Its final closing marker belongs to a
    # parent job, so extending it preserves the trace's completion order.
    last = schedule[-1]["id"]
    child = next(r for r in schedule if r["id"] == last and r["role"] == "inbox")
    line = next(r for r in timeline if r["id"] == last)
    envelope = int(line["ended_ns"]) - int(line["entered_ns"])
    job_error = f"M44 schedule: {(last, 'job')}"

    def stretch(rows, duration):
        # Preserve state totals and parent/child containment. Only an
        # independent clock can rule out the new duration.
        extra = duration - int(rows[-1]["duration_ns"])
        for field in ("duration_ns", "running_ns"):
            rows[-1][field] = int(rows[-1][field]) + extra

    def wrong_original_time(rows):
        # Keep the parsed endpoint intact, but give the final job an
        # impossible original start two milliseconds earlier.
        row = rows[-1]
        row.update(raw_start_ns=int(row["raw_start_ns"])-2_000_000,
                   start_shift_ns=int(row["start_shift_ns"])+2_000_000)

    def shift_batch(rows):
        for row in rows:
            if row["id"].rsplit("-", 1)[0] == last.rsplit("-", 1)[0]:
                row["start_ns"] = int(row["start_ns"]) + 30_000_000_000

    def wrong_redis(data):
        for window in data["windows"]:
            for side in ("before", "after"):
                if window[side]:
                    window[side]["redis_version"] = "8.2.0"

    def false_callback(rows):
        next(r for r in rows if r["id"] == offline)["role"] = "inbox"

    return [
        ("detail.json", "M44: deployment mismatch", lambda d: d.update(redis="v9.17.2")),
        ("calibration.json", "M44: calibration inputs", lambda d: d["rows"].reverse()),
        ("calibration.json", "M44: calibration inputs", lambda d: d["ledger"].update(writes=17)),
        ("calibration.json", "M44: delay missing inbox", shorten_calibration),
        ("run.json", "M43: ledger or Redis restart", lambda d: d["ledger"][-1].update(pending=1)),
        ("run.json", "M43: ledger or Redis restart", lambda d: d["ledger"][0].update(ids_sha256="0"*64)),
        ("run.json", "M44: Redis version", wrong_redis),
        ("run.json", "M43: drain mismatch", lambda d: d["drains"]["detail"].update(active=1)),
        ("latency.csv", "M43: column mismatch", reorder),
        ("latency.csv", "M43: duplicate ID or wrong partition", lambda r: r[0].update(slot=-1)),
        ("latency.csv", "M43: unexpected work offline",
         lambda r: next(a for a in r if a["window"] == "offline").update(commit_ns=1)),
        ("bursts.csv", "M43: MySQL trace overflow", lambda r: r[0].update(events=4096)),
        ("timeline.csv", "M44: timeline columns", reorder),
        ("timeline.csv", "M44: timeline order "+timeline[1]["id"], lambda r: r.insert(0, r.pop(1))),
        ("timeline.csv", "M44: unknown or repeated timeline ID",
         lambda r: r[0].update(id=first.replace("-detail-", "-plain-"))),
        ("timeline.csv", "M44: unknown or repeated timeline ID", lambda r: r[0].update(id=offline)),
        ("timeline.csv", "M44: unknown or repeated timeline ID", lambda r: r.append(r[0])),
        ("timeline.csv", "M44: missing timeline", lambda r: r.pop()),
        ("timeline.csv", "M44: HTTP boundary "+first, lambda r: r[0].update(handler_ns=0)),
        ("timeline.csv", "M44: command order "+first, lambda r: r[0].update(read_start_ns=r[0]["group_start_ns"])),
        ("timeline.csv", "M44: nested timings "+first,
         lambda r: r[0].update(inbox_end_ns=int(r[0]["inbox_end_ns"])-1)),
        ("timeline.csv", "M44: nested commands "+first, lambda r: r[0].update(loads=1 << lib["STAGES"].index("xadd"))),
        ("timeline.csv", "M44: nested commands "+first, lambda r: r[0].update(hellos=0, hello_ns=1)),
        ("timeline.csv", "M44: handshake "+first, lambda r: r[0].update(hellos=1, hello_ns=r[0]["handler_ns"])),
        ("schedule.csv", "M44 schedule: columns", reorder),
        ("schedule.csv", f"M44 schedule: {(offline, 'inbox')}", false_callback),
        ("schedule.csv", "M44 schedule: missing records or origin", lambda r: r.pop()),
        ("schedule.csv", job_error, lambda r: r[-1].update(start_ns=child["start_ns"])),
        ("schedule.csv", job_error, lambda r: r[-1].update(network_ns=int(r[-1]["network_ns"])+1)),
        ("schedule.csv", job_error, lambda r: r[-1].update(runnable_count=int(r[-1]["runnable_count"])+1)),
        ("schedule.csv", job_error, lambda r: r[-1].update(timeline="1+"+r[-1]["duration_ns"])),
        ("schedule.csv", "M44: trace outside batch "+last[:-2]+"00", shift_batch),
        ("schedule.csv", "M44: trace exceeds HTTP "+last, lambda r: stretch(r, 10**15)),
        ("schedule.csv", "M44 schedule: marker times "+last, lambda r: stretch(r, envelope+1_000_001)),
        ("markers.csv", "M44 schedule: marker columns", reorder),
        ("markers.csv", "M44: scheduler nesting "+last, wrong_original_time),
        ("markers.csv", "M44 schedule: marker order", lambda r: r.pop()),
        ("markers.csv", "M44 schedule: marker times "+last, lambda r: r[-1].update(raw_end_ns=1)),
    ]


def boundaries(folder):
    # Integer microseconds, including an exact tie and a fractional relative limit.
    for pct in (10, 20):
        for before in (50_000, 100_000, 150_000, 150_009):
            limit = max(pct*1000, before*pct//100)
            for step in (-1, 0, 1):
                if lib["exceeds"](dict(before=before, delta=limit+step), pct) != (step > 0):
                    raise AssertionError((pct, before, step))
    windows = json.loads((folder/"run.json").read_bytes())["windows"]
    samples = [next(s for s in reversed(w["samples"]) if s["arm"] == "detail") for w in windows]
    for sample in samples:
        sample["heap_objects"] = 10_000
    outage = next(i for i, w in enumerate(windows) if w["window"] == "offline")
    for index in (outage+2, -1):
        for delta in (1023, 1024):
            samples[index]["heap_objects"] = 10_000+delta
            if lib["resources"](windows, "detail")["bounded"] != (delta < 1024):
                raise AssertionError(("heap growth", index, delta))
        samples[index]["heap_objects"] = 10_000


def main(source):
    with tempfile.TemporaryDirectory() as tmp:
        folder = Path(tmp)
        for filename in FILES:
            shutil.copyfile(source/filename, folder/filename)
        baseline = lib["report"](folder, True)
        if baseline["review"] != "smoke only" or (baseline["marked"], baseline["roles"]) != (960, 1776):
            raise AssertionError("unexpected smoke coverage")
        tests = cases(folder)
        for test in tests:
            reject(folder, *test)
        boundaries(folder)
        print(f"M44: {len(tests)} invalid smoke records rejected, threshold boundaries checked")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    main(parser.parse_args().folder)
