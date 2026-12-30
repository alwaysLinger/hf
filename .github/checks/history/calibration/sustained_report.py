"""Replay the quiet, probe-disabled application comparison independently of collection.

Use the frozen window, ledger and nearest-rank readers. Their historical
formal runs always required a per-connection observer, so verify the A-only
record inventory and treatment separately, without changing those readers.
"""
from collections import Counter
from datetime import datetime
from pathlib import Path
import re

import m53_session as session
import sustained


old = session.replay.old
ARMS, load = old["ARMS"], old["load"]
# Formal binaries registered before collection in hyperf/hf#61.
APPLICATIONS = {
    "go1.26.12": "c8c9d33c8202c83474b32b3a8495453e14f885999f545fda15fc7c7e57997cad",
    "go1.27.0": "2a78dd943f9d459382a5eeb5b70f6d8ef5cb4a0d1d36334ac4ee6df08a413ce5",
}


def check(ok, message):
    if not ok:
        raise ValueError("sustained replay: " + message)


def inventory(folder, smoke, stage):
    check(stage in ("progress", "screen", "final"), "unknown verification stage")
    check(folder.is_dir() and not folder.is_symlink() and all(
        not p.is_symlink() and (p.is_file() or p.is_dir()) for p in folder.rglob("*")), "linked or invalid input")
    quiet = folder/"quiet"
    check(quiet.is_dir() and set(folder.iterdir()) == {quiet}, "expected only quiet load")
    paths = sorted(quiet.iterdir())
    n = len(paths)
    check(1 <= n <= (2 if smoke else 6) and all(
        p.is_dir() and p.name == f"r{i}" for i, p in enumerate(paths)), "expected consecutive trials from r0")
    if stage == "screen":
        check(n == 2, "screen requires the first pair")
    if stage == "final":
        check(n in (2, 6), "incomplete final comparison")
    return paths


def metadata(meta, name, smoke, inputs, windows):
    pids, peer = meta["pids"], meta["peer"]
    check(meta == dict(base=session.BASE, protocol=sustained.PROTOCOL, sources=inputs, trial=name,
                       load="quiet", profile="A", smoke=smoke, windows=meta["windows"], pids=pids, peer=peer)
          and meta["smoke"] is smoke and pids.keys() == set(ARMS) and len(set(pids.values())) == len(ARMS)
          and all(type(v) is int and v > 0 for v in (peer, *pids.values())) and peer <= 65535,
          "wrong profile, inputs or processes")
    check(len(meta["windows"]) == len(windows) > 0, "wrong window count")
    zero = meta["windows"][0]["zero"]
    check(type(zero) is int and zero > 0, "missing monotonic clock origin")
    for m, w in zip(meta["windows"], windows, strict=True):
        check(m == dict(cycle=w["cycle"], phase=w["window"], zero=zero, duration_ms=1000*w["seconds"],
                        start_ns=zero+w["start_ms"]*session.replay.MS, sync_count=0), "window mismatch")


def environment(run, smoke, servers, previous):
    start, end = (datetime.fromisoformat(run[k]) for k in ("started", "finished"))
    check(start < end and (previous is None or previous < start), "overlapping or reordered trials")
    config = {k: run[k] for k in old["CONFIG"]}
    snapshots = [w["before"] for w in run["windows"] if w["before"]]
    check(snapshots, "missing Redis snapshots")
    version = config["redis_version"] = snapshots[0]["redis_version"]
    check(re.fullmatch(r"8\.0\.\d+", version) and all(
        s["run_id"] not in servers and s["redis_version"] == version for s in snapshots),
        "reused or changed Redis server")
    servers.update(s["run_id"] for s in snapshots)
    if not smoke:
        disk = config["disk"]
        check(disk and disk["queue/logical_block_size"] == disk["queue/physical_block_size"] == "4096",
              "storage block size")
    return config, end


def resources(windows, arm):
    stats = old["resources"](windows, arm)
    stats["net"] = {k: v-stats["first"][k] for k, v in stats["last"].items()}
    # The threshold uses the end of the first pre12 window (after warm-up).
    # The cold-start delta is reported separately and cannot replace it.
    check(stats["bounded"] == (stats["growth"] < 1024), "resource threshold mismatch")
    return stats


def period(windows, arms):
    """Separate ID sets and end-of-window resources for each process age."""
    cycles = {w["cycle"] for w in windows}
    rows = [row for (n, *_), batches in arms.items() if n in cycles
            for burst in batches for row in burst["rows"]]
    ids = [row["id"] for row in rows if row["slot"] >= 0]
    ledger = old["paired"]["account"](ids, {row["slot"] for row in rows if row["slot"] >= 0})
    fields = old["paired"]["prior"]["RESOURCES"]
    usage = {}
    for arm in ARMS:
        def endpoint(window):
            s = next(s for s in reversed(window["samples"]) if s["arm"] == arm)
            return {k: s[k] for k in fields} | {"open": s["pools"]["0"]["OpenConnections"]}
        before, after = endpoint(windows[0]), endpoint(windows[-1])
        usage[arm] = dict(pre12=before, post12=after, delta={k: after[k]-before[k] for k in before})
    return dict(cycles=sorted(cycles), http=4*len(rows), rejected=2*(len(rows)-len(ids)), ledger=ledger,
                resources=usage)


def measure(path, smoke, version, run, inputs):
    _, outage, plan, expected = old["layout"](version, path.name, smoke)
    labels = [n for n, phase, *_ in plan if phase == "pre12"]
    keys = [f"c{n}/{phase}" for n, phase, *_ in plan if phase != "offline"]
    files = old["FILES"] | {"m51.json"} | {k+s for k in keys for s in (".csv", "-queues.csv")}
    expected_paths = files | {f"c{n}" for n in labels}
    check({p.relative_to(path).as_posix() for p in path.rglob("*")} == expected_paths, "wrong A record inventory")
    clocks, meta = load(path/"clocks.json"), load(path/"m51.json")
    anchors = {c+"/"+p: t for c, phases in clocks["anchors"].items() for p, t in phases.items()}
    check(clocks["reference"] == labels[0] and clocks["idle_image"] == run["images"][1]
          and list(clocks["anchors"]) == [f"c{n}" for n in labels] and list(anchors) == keys, "wrong clocks")
    metadata(meta, path.name, smoke, inputs, run["windows"])
    prior = old["prior"]
    windows, arms, total, _, delays = old["paired"]["read_run"](
        path, smoke, version, ARMS, plan, prior["ordering"], expected)
    observed, probes, slow, common = prior["collect"](path, windows, arms, anchors, enabled=False, per_cycle=True)
    check(total["committed"] == observed["finish"] == observed["connected"]+observed["reset"]
          == 2*observed["timeline"] and not any(observed[k] for k in ("socket", "samples", "errors", "dropped")),
          "incomplete events or enabled socket probe")
    cases = {}
    for arm in ARMS:
        aggregate = old["aggregate"]
        cases[arm] = dict(cycles=[aggregate(arms, plan, arm, [n], 20) for n in labels],
                          later=aggregate(arms, plan, arm, labels[1:], 10), all=aggregate(arms, plan, arm, labels, 10))
    usage = {arm: resources(windows, arm) for arm in ARMS}
    periods = dict(first=period(windows[:4], arms), later=period(windows[4:], arms), all=period(windows, arms))
    check(periods["first"]["ledger"] == run["ledger"][3] and periods["all"]["ledger"] == run["ledger"][-1]
          and periods["first"]["ledger"]["committed"]+periods["later"]["ledger"]["committed"] == total["committed"],
          "period accounting")
    trial = dict(name=path.name, group="outage" if outage else "control", profile="A", load="quiet",
                 started=run["started"], finished=run["finished"], peer=meta["peer"], pids=meta["pids"],
                 resources=usage, periods=periods, total=total, cases=cases, observed=dict(observed), probes=probes, stalls=slow,
                 common=common, peak_late_ms=max(delays), over_slot=sum(d >= 500 for d in delays))
    return trial, {f"quiet/{path.name}/{f}": old["digest"](path/f) for f in files}


def decisions(trials, smoke, stage):
    # A partial last pair cannot contribute an alert or a net difference.
    checks = old["decisions"](trials[:len(trials)//2*2])
    bounds = [all(stats["bounded"] for stats in trial["resources"].values()) for trial in trials]
    check(smoke or all(bounds[:-1]), "continued after a resource violation")
    bounded = all(bounds)
    repeat = not smoke and checks["repeat_required"]
    check(len(trials) <= 2 or repeat, "unplanned extra trials")
    if stage == "final":
        check(smoke or bounded, "resource violation")
        check(len(trials) == (6 if repeat else 2), "missing repeats")
    return dict(checks=checks, repeat=repeat and bounded, safe=None if smoke else bounded,
                bounded=None if smoke else bounded)


def report(folder: Path, smoke: bool, stage="final"):
    paths = inventory(folder, smoke, stage)
    inputs = sustained.sources()
    previous = hardware = build = None
    trials, servers, hashes, total = [], set(), {}, Counter()
    for path in paths:
        current = session.deployment([path/(a+".json") for a in ARMS], smoke)
        check(smoke or current["app_sha256"] == APPLICATIONS[current["go"]], "unregistered binary")
        check(build is None or build == current, "application changed")
        build = current
        run = load(path/"run.json")
        config, previous = environment(run, smoke, servers, previous)
        check(hardware is None or hardware == config, "environment changed")
        hardware = config
        trial, files = measure(path, smoke, build["go"], run, inputs)
        trials.append(trial)
        hashes.update(files)
        total.update(trial["total"])
    return dict(base=session.BASE, protocol=sustained.PROTOCOL, go=build["go"], smoke=smoke, build=build,
                hardware=hardware, trials=trials, total=dict(total), sha256=hashes, **decisions(trials, smoke, stage))
