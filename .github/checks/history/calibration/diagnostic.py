"""Replay the six extended, natural C trials separately from M53 qualification."""
import argparse
from collections import Counter, defaultdict
import csv
from datetime import datetime
from hashlib import sha256
import json
from pathlib import Path

import m51_report as replay
import m53_session as s
from m53_session import check

SCALE = 4


def encode(value):
    return (json.dumps(value, sort_keys=True, indent=2, allow_nan=False)+"\n").encode()


def inventory(raw):
    plan = list(s.diagnostic_order())
    check(len(plan) == 6 and len(set(plan)) == 6, "diagnostic schedule")
    check(not raw.is_symlink() and not any(p.is_symlink() for p in raw.rglob("*")), "linked input")
    check({p.name for p in raw.iterdir()} == set(s.LOADS), "diagnostic storage groups")
    for mode in s.LOADS:
        expected = {name for m, name in plan if m == mode}
        check({p.name for p in (raw/mode).iterdir()} == expected, "diagnostic trial inventory")
    return plan


def baseline(reference):
    # Recalculate the original standalone report before trusting its identity,
    # environment or timing. Never append experimental calls to its controls.
    original = s.report(reference/"raw", False)
    saved = (reference/"summary.json").read_bytes()
    check(saved == encode(original), "reference summary mismatch")
    servers = set()
    for key in original["sha256"]:
        if key.endswith("/run.json"):
            run = replay.load(reference/"raw"/key)
            servers.update(w["before"]["run_id"] for w in run["windows"] if w["before"])
    end = max(datetime.fromisoformat(t["finished"]) for group in original["groups"].values() for t in group)
    pairs = [(datetime.fromisoformat(t["started"]), datetime.fromisoformat(t["finished"]))
             for t in original["trials"]]
    return original, sha256(saved).hexdigest(), servers, end, pairs


def reconcile(trial, controls, counterpart):
    """Check the complete ID set for this trial, keeping storage groups separate."""
    name = trial["name"]
    ids = set()
    for arm in replay.ARMS:
        rows = [r for batch in controls["C", arm] for r in batch["rows"]]
        check(len(rows) == trial["cases"][arm]["n"] == 1408*SCALE, "diagnostic arm size")
        ids.update(r["id"] for r in rows)
        slow = {(name, r["id"]): r["parts"]["finish"] for r in rows if r["parts"]["finish"] > 20*replay.MS}
        counted = s.gate["coverage"]([trial], arm, slow)
        check(counted == replay.quality([trial], arm), "diagnostic clock or coverage discrepancy")
    with (counterpart/"events.csv").open(newline="") as stream:
        original = {event["id"] for event in csv.DictReader(stream, strict=True)}
    check(len(ids) == trial["total"]["committed"] == SCALE*len(original) and original < ids,
          "duplicate or mismatched application IDs")


def summarize(trials, arm):
    calls = sum(t["cases"][arm]["n"] for t in trials)
    hits = [(t["name"], c["phase"], c["tick"]) for t in trials for c in t["stalls"] if c["arm"] == arm]
    coverage = replay.quality(trials, arm)
    # This stream has no pass/fail target. A zero denominator remains unknown.
    del coverage["target"]
    n = coverage["n"]
    check(n == len(hits) == coverage["clock"]+coverage["no_frame"]+coverage["valid"],
          "diagnostic slow accounting")
    return dict(**coverage, calls=calls, slow_per_10000=10_000*n/calls,
                valid_fraction=coverage["valid"]/n if n else None,
                trials_with_slow=len({h[0] for h in hits}), batches_with_slow=len(set(hits)))


def warnings(trial):
    """Preserve quality flags without turning them into decisions for M49."""
    flags = [k for k in ("errors", "dropped") if trial["observed"][k]]
    if trial["observer"]["max_clock_ns"] > replay.MS:
        flags.append("clock")
    for arm in replay.ARMS:
        stats = trial["resources"][arm]
        check(stats["bounded"] is (stats["growth"] < 1024), "resource accounting")
        if not stats["bounded"]:
            flags.append("resources/"+arm)
    if trial["load"] == "sync":
        sync = trial["sync"]
        check(sync["slots"] == 2560*SCALE, "diagnostic sync grid")
        if 100*sync["lost"] > sync["slots"]:
            flags.append("sync")
    return flags


def report(root, reference):
    raw = root/"raw"
    check(not raw.samefile(reference/"raw"), "diagnostic must be separate")
    plan = inventory(raw)
    formal, digest, servers, previous, pairs = baseline(reference)
    inputs = s.sources()
    groups = {mode: [] for mode in s.LOADS}
    hashes, totals = {}, Counter()
    for mode, name in plan:
        path = raw/mode/name
        current = s.deployment([path/(a+".json") for a in replay.ARMS], False)
        check(current == formal["build"], "diagnostic application drift")
        run = replay.load(path/"run.json")
        start, end = (datetime.fromisoformat(run[k]) for k in ("started", "finished"))
        check(previous < start < end and all(end < a or start > b for a, b in pairs),
              "reordered or overlapping diagnostic")
        previous = end
        hardware = formal["hardware"]
        check(all(run[k] == hardware[k] for k in replay.old["CONFIG"]), "diagnostic environment drift")
        snapshots = [w["before"] for w in run["windows"]]
        check(len(snapshots) == 4 and all(v and v["redis_version"] == hardware["redis_version"]
                                         and v["run_id"] not in servers for v in snapshots),
              "reused or changed Redis")
        servers.update(v["run_id"] for v in snapshots)
        controls = defaultdict(list)
        trial, files = replay.measurement(path, False, formal["go"], controls, run, inputs,
                                          study=s, reader=s.observer, scale=SCALE)
        check(trial["profile"] == "C" and trial["total"]["seconds"] == 512, "diagnostic treatment")
        reconcile(trial, controls, reference/"raw"/mode/name)
        trial["warnings"] = warnings(trial)
        groups[mode].append(trial)
        hashes.update(files)
        totals.update(trial["total"])
    check(totals == dict(http=270336, committed=67584, rejected=0, seconds=3072, bursts=6144),
          "diagnostic totals")
    coverage = {mode: {a: summarize(group, a) for a in replay.ARMS} for mode, group in groups.items()}
    return dict(diagnostic_only=True, scale=SCALE, base=s.BASE, protocol=s.PROTOCOL, go=formal["go"],
                reference_sha256=digest, build=formal["build"], hardware=formal["hardware"],
                order=plan, groups=groups, total=dict(totals), coverage=coverage, sha256=hashes)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("folder", type=Path)
    p.add_argument("--reference", required=True, type=Path)
    p.add_argument("--write", action="store_true", help="create a new diagnostic summary after verification")
    args = p.parse_args()
    result = report(args.folder, args.reference)
    summary = args.folder/"summary.json"
    encoded = encode(result)
    if args.write:
        with summary.open("xb") as stream:
            stream.write(encoded)
    check(not summary.is_symlink() and summary.read_bytes() == encoded, "diagnostic summary mismatch")
    print("M53 diagnostic only", result["go"], result["total"])
    for mode, arms in result["coverage"].items():
        for arm, values in arms.items():
            print(mode, arm, json.dumps(values, sort_keys=True))
        for trial in result["groups"][mode]:
            if trial["warnings"]:
                print(mode, trial["name"], trial["warnings"])


if __name__ == "__main__":
    main()
