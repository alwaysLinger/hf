"""Replay raw application records and decide whether each toolchain may proceed."""
import argparse
from collections import Counter, defaultdict
import csv
from datetime import datetime
import json
from pathlib import Path
import re
import runpy
import tempfile

import m51_observer
import m51_study as study
from m51_study import check, MS

old = runpy.run_path(str(Path(__file__).with_name("m49-report.py")))
ARMS = old["ARMS"]
load = old["load"]


def observe(path, anchors, slow, meta):
    trace, lives, stats = m51_observer.read(path)
    for stamps in anchors.values():
        check(trace[0][1] < stamps[0][1] < stamps[1][1] < trace[-1][0], "observer did not span window")
    check({k[0] for k in lives} == set(ARMS) and all(
        item["pid"] == meta["pids"][arm] and item["peer"] == meta["peer"]
        for (arm, _), item in lives.items()), "foreign socket")
    stats["connections"] = {arm: sum(a == arm for a, _ in lives) for arm in ARMS}
    stats["span_ns"] = trace[-1][0]-trace[0][0]
    by_id = {call["id"]: call for call in slow}
    with (path/"events.csv").open(newline="") as events, (path/"bindings.csv").open(newline="") as bindings:
        rows = csv.reader(bindings)
        check(next(rows, None) == ["id", "gen"], "binding header")
        for event, (mid, gen) in zip(csv.DictReader(events), rows, strict=True):
            arm = mid.split("-")[1]
            key = arm, int(gen)
            check(mid == event["id"] and key in lives, "unbound ID")
            life = lives[key]
            a, b = int(event["start_ns"]), int(event["end_ns"])
            margin = abs(b-a-int(event["finish_ns"]))+2000
            # A dial can occur during the call. Bind the actual socket operation.
            check(life["port"] == int(event["port"]) and life["open_ns"] <= a+int(event["write_start_ns"])+margin
                  and life["close_ns"]+margin >= a+int(event["read_end_ns"]), "wrong generation or port")
            if mid not in by_id:
                continue
            call = by_id.pop(mid)
            call.update(gen=key[1], quality="clock")
            if call["queues"] is None or stats["max_clock_ns"] > MS:
                continue
            frames = m51_observer.inside(trace, a, b, *key)
            # The pool may reuse this generation for a neighbouring ID while the
            # hook waits. Attribute direction only during this ID's own socket I/O.
            left = a + int(event["write_start_ns"]) + margin
            right = a + int(event["read_end_ns"]) - margin
            owned = [f for f in frames if left <= f[0] and f[1] <= right]
            call["frames"] = dict(n=len(frames), owned=len(owned),
                                  tx=max((f[2] for f in owned), default=None),
                                  rx=max((f[3] for f in owned), default=None))
            call["quality"] = "valid" if frames else "no_frame"
    check(not by_id, "missing slow call binding")
    return stats


def measurement(path, smoke, version, controls, run, sources):
    mode = path.parent.name
    profile = old["layout"](version, path.name, smoke)[0]
    meta = load(path/"m51.json")
    windows = meta["windows"]
    pids, peer = meta["pids"], meta["peer"]
    check(meta == dict(base=study.BASE, trial=path.name, load=mode, smoke=smoke, profile=profile,
                       protocol=study.PROTOCOL, sources=sources, windows=windows, pids=pids, peer=peer) and
          meta["smoke"] is smoke and pids.keys() == set(ARMS) and len(set(pids.values())) == 2 and
          all(type(v) is int and v > 0 for v in [peer, *pids.values()]) and peer <= 65535, "trial inputs")
    zero = windows[0]["zero"]
    check(type(zero) is int and zero > 0, "invalid clock origin")
    for item, recorded in zip(windows, run["windows"], strict=True):
        check(item == dict(cycle=recorded["cycle"], phase=recorded["window"], zero=zero,
                           duration_ms=recorded["seconds"]*1000, start_ns=zero+recorded["start_ms"]*MS,
                           sync_count=item["sync_count"] if mode == "sync" else 0), "window mismatch")
    files = {"m51.json"}
    extra = dict(load=mode, peer=peer, pids=pids)
    if mode == "sync":
        files.add("sync.csv")
        extra["sync"] = study.sync_file(path/"sync.csv", windows)
    if profile == "C":
        files.update(("bindings.csv", "lifecycle.csv", "observer.csv"))

    def independent(folder, anchors, probes, slow):
        extra["observer"] = observe(folder, anchors, slow, meta)

    data, hashes = old["measure"](path, smoke, version, controls, observer=independent, extra_files=files)
    for stats in data["resources"].values():
        stats["net"] = {k: v-stats["first"][k] for k, v in stats["last"].items()}
    return data | extra, {mode+"/"+k: v for k, v in hashes.items()}


def quality(trials, arm):
    calls = [c for t in trials for c in t["stalls"] if c["arm"] == arm]
    counts = Counter(c["quality"] for c in calls)
    valid = [c["frames"] for c in calls if c["quality"] == "valid"]
    owned = [f for f in valid if f["owned"]]
    n = len(calls)
    return dict(n=n, valid=len(valid), no_frame=counts["no_frame"], clock=counts["clock"],
                owned=len(owned), tx=sum(f["tx"] > 0 for f in owned), rx=sum(f["rx"] > 0 for f in owned),
                target=5*len(valid) >= 4*n if n else None)


def evaluate(trials, controls, hz):
    result = old["last"]["calibration"](trials, controls, hz)
    observed = Counter()
    for trial in trials:
        observed.update(trial["observed"])
    # Losing slots in one trial cannot be hidden by pooling with other trials.
    worst = max((t["sync"] for t in trials if "sync" in t), key=lambda x: x["lost"],
                default={"lost": 0, "slots": 0})
    for arm, entry in result.items():
        entry["tail"] = {p: old["calibration_tail"](controls[p, arm]) for p in "ABC"}
        cov = entry["coverage"] = quality([t for t in trials if t["profile"] == "C"], arm)
        entry["blocked"] = study.reasons(
            exceeded=any(d["exceeded"] for d in entry["changes"].values()),
            lost=worst["lost"], slots=worst["slots"], bounded=all(t["resources"][arm]["bounded"] for t in trials),
            target=cov["target"], errors=observed["errors"], dropped=observed["dropped"])
    return result


def report(folder, smoke, stage="final"):
    sources = study.sources()
    extended = 0
    if stage == "screen" or stage == "final" and (folder/"quiet/r0").exists():
        extended = 6 if stage == "final" and not smoke and (folder/"quiet/r2").exists() else 2
    plan = list(study.order(smoke))+[("quiet", f"r{i}") for i in range(extended)]
    check({p.name for p in folder.iterdir()} == set(study.LOADS), "storage groups")
    for mode in study.LOADS:
        check({p.name for p in (folder/mode).iterdir()} == {n for m, n in plan if m == mode}, "trial inventory")
    previous = hardware = build = None
    servers, hashes, trials = set(), {}, []
    groups, controls = defaultdict(list), defaultdict(lambda: defaultdict(list))
    totals, formal = Counter(), Counter()
    for mode, name in plan:
        path = folder/mode/name
        current = study.deployment([path/(a+".json") for a in ARMS], smoke)
        check(not build or build == current, "changed application")
        build = current
        run = load(path/"run.json")
        config = {k: run[k] for k in old["CONFIG"]}
        snapshots = [w["before"] for w in run["windows"] if w["before"]]
        config["redis_version"] = snapshots[0]["redis_version"]
        check(re.fullmatch(r"8\.0\.\d+", config["redis_version"]) and all(
            s["run_id"] not in servers and s["redis_version"] == config["redis_version"] for s in snapshots),
            "reused server or changed Redis")
        servers.update(s["run_id"] for s in snapshots)
        check(not hardware or hardware == config, "environment drift")
        hardware = config
        if not smoke:
            disk = config["disk"]
            check(disk["queue/logical_block_size"] == disk["queue/physical_block_size"] == "4096", "storage")
        start, end = (datetime.fromisoformat(run[k]) for k in ("started", "finished"))
        check(start < end and (previous is None or previous < start), "overlapping or reordered trials")
        previous = end
        trial, files = measurement(path, smoke, build["go"], controls[mode], run, sources)
        hashes.update(files)
        if name.startswith("k"):
            groups[mode].append(trial)
            totals.update(trial["total"])
        else:
            trials.append(trial)
            formal.update(trial["total"])
    groups = dict(groups)
    calibration = {k: evaluate(group, controls[k], hardware["clock_ticks"]) for k, group in groups.items()}
    blocked = {f"{k}/{arm}": v["blocked"] for k, group in calibration.items()
               for arm, v in group.items() if v["blocked"]}
    eligible = not smoke and not blocked
    check(not trials or smoke or eligible, "formal run without qualification")
    decisions = old["decisions"](trials)
    def safe(group):
        return all(not (t["observed"]["errors"] or t["observed"]["dropped"]) and
                   all(s["bounded"] for s in t["resources"].values()) for t in group)

    repeat = eligible and decisions["repeat_required"] and safe(trials[:2])
    if stage == "final":
        required = 6 if repeat else 2 if smoke or eligible else 0
        check(len(trials) == required, "missing or extra formal runs")
    return dict(base=study.BASE, protocol=study.PROTOCOL, go=build["go"], smoke=smoke, build=build,
                hardware=hardware, calibration=calibration, blocked=blocked, eligible=eligible, groups=groups,
                calibration_total=dict(totals), trials=trials, total=dict(formal), checks=decisions,
                repeat=repeat, safe=safe(trials) if trials and not smoke else None,
                coverage={t["name"]: {a: quality([t], a) for a in ARMS} for t in trials},
                bounded=all(r["bounded"] for t in trials for r in t["resources"].values()) if trials and not smoke else None,
                sha256=hashes)


def replay(folder, smoke=False, write=False):
    from m51_archive import unpack
    with tempfile.TemporaryDirectory() as tmp:
        unpack(folder/"data", Path(tmp))
        result = report(Path(tmp), smoke)
    summary = folder/"summary.json"
    encoded = (json.dumps(result, sort_keys=True, indent=2)+"\n").encode()
    if write:
        with summary.open("xb") as stream:
            stream.write(encoded)
    check(summary.read_bytes() == encoded, "summary mismatch")
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    parser.add_argument("--smoke", action="store_true")
    group = parser.add_mutually_exclusive_group()
    group.add_argument("--stage", choices=("calibration", "screen", "final"), help="raw input")
    group.add_argument("--write", action="store_true", help="create summary from verified archive")
    args = parser.parse_args()
    result = report(args.folder, args.smoke, args.stage) if args.stage else replay(args.folder, args.smoke, args.write)
    print("M51", result["go"], "smoke" if args.smoke else "full", result["calibration_total"], result["total"])
    if not args.smoke:
        print("eligible", result["eligible"], result["blocked"], result["checks"])
        if args.stage == "calibration" and result["eligible"]:
            print("M51 pair required")
        if args.stage == "screen" and result["repeat"]:
            print("M51 repeat required")
