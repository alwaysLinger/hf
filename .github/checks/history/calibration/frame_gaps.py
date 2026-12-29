"""Explain missing frames after diagnostic replay, without changing eligibility.

Pass the diagnostic directory and the summary SHA-256 from the evidence record.
Only no_frame calls are attributed. A scan must fit entirely in the caller's
wall-clock interval and cover the exact connection generation.
"""
import argparse
from bisect import bisect_left
import csv
from hashlib import sha256
from io import StringIO
import json
from pathlib import Path


def verified(path, digest):
    data = path.read_bytes()
    if path.is_symlink() or sha256(data).hexdigest() != digest:
        raise ValueError(f"{path}: unverified diagnostic input")
    return data


def explain(frames, lifetime, start, end):
    # Frames are (wall start, duration, delay relative to the monotonic grid).
    index = bisect_left(frames, (start,))
    if not 0 < index < len(frames) or start >= end or frames[-1][0] < end:
        raise ValueError("observation does not bracket the call")
    first, stop = lifetime
    if not 0 < first <= stop <= len(frames):
        raise ValueError("invalid connection lifetime")
    previous, current = frames[index-1], frames[index]
    reason = "between_scans"
    if previous[0]+previous[1] > start and first <= index-1 < stop:
        reason = "scan_crosses_start"
    for seq in range(index, bisect_left(frames, (end,))):
        wall, span, _ = frames[seq]
        if first <= seq < stop:
            if wall + span <= end:
                raise ValueError("complete same-generation frame contradicts no_frame")
            reason = "scan_crosses_end"
        elif reason == "between_scans":
            reason = "outside_generation"
    return dict(reason=reason, previous_seq=index-1, next_seq=index,
                start_gap_ns=current[0]-previous[0], previous_end_ns=previous[0]+previous[1]-start,
                next_start_ns=current[0]-start, next_span_ns=current[1], next_late_ns=current[2])


def analyze(folder, digest):
    study = json.loads(verified(folder / "summary.json", digest))
    if study.get("diagnostic_only") is not True:
        raise ValueError("expected independent diagnostic results")
    results = []
    for mode, trials in study["groups"].items():
        for trial in trials:
            missing = [c for c in trial["stalls"] if c["quality"] == "no_frame"]
            if not missing:
                continue
            prefix = Path(mode) / trial["name"]
            if prefix.is_absolute() or ".." in prefix.parts:
                raise ValueError("invalid trial path")

            def rows(name):
                key = (prefix / name).as_posix()
                data = verified(folder / "raw" / key, study["sha256"][key])
                return csv.DictReader(StringIO(data.decode()), strict=True)

            lives = {(r["arm"], int(r["gen"])): (int(r["first_seq"]), int(r["end_seq"]))
                     for r in rows("lifecycle.csv")}
            frames = []
            for r in rows("observer.csv"):
                wall, span, late = int(r["wall_ns"]), int(r["span_ns"]), int(r["late_ns"])
                if (int(r["seq"]) != len(frames) or span <= 0 or
                        (frames and wall < frames[-1][0] + frames[-1][1])):
                    raise ValueError(f"{prefix}: unordered frames")
                frames.append((wall, span, late))
            for call in missing:
                bounds = lives[call["arm"], call["gen"]]
                details = explain(frames, bounds, *call["interval"])
                results.append(dict(load=mode, trial=trial["name"], id=call["id"],
                                    gen=call["gen"], finish_ns=call["finish_ns"], **details))
    expected = sum(v["no_frame"] for group in study["coverage"].values() for v in group.values())
    if len(results) != expected:
        raise ValueError("missing-frame total differs from diagnostic replay")
    return dict(go=study["go"], diagnostic_only=True, missing=results)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("diagnostic", type=Path)
    parser.add_argument("summary_sha256")
    args = parser.parse_args()
    print(json.dumps(analyze(args.diagnostic, args.summary_sha256), indent=2, sort_keys=True))
