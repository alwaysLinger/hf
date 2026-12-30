"""Run one predeclared sampler experiment, or verify it offline.

Set PYTHONPATH to the scripts directory restored by prepare-calibration.py.
On an isolated Linux host, run taskset -c 0-3 python3 -B sampler.py
{pilot,abc,panel} NEW_DIRECTORY --dist BUILD --cpu 4. For abc and panel,
--shared keeps the observer on CPUs 0-3. The pin does not reserve a CPU or
change container scheduling. Each command uses new services and new records.
Use python3 -B sampler.py replay DIRECTORY to verify the saved result.
"""
import argparse
from collections import Counter, defaultdict
from contextlib import nullcontext
from datetime import datetime
from functools import partial
from hashlib import sha256
import json
import os
from pathlib import Path
import re
import shutil
import tempfile
import time

import m53_session as study
from m53_session import replay

import sampling
from sampling import HOST, check

HERE = Path(__file__).resolve().parent


def encoded(item):
    return (json.dumps(item, indent=2, sort_keys=True, allow_nan=False)+"\n").encode()


def save(path, item):
    with path.open("xb") as stream:
        stream.write(encoded(item))


def digest(path):
    return sha256(path.read_bytes()).hexdigest()


def plan(stage, version, cpu, shared):
    check(type(cpu) is int and cpu >= 0 and cpu not in HOST, "observer CPU overlaps the driver")
    items = sampling.schedule(stage, version, shared)
    check(study.observer.PERIOD == sampling.PERIOD and study.STABLE == sampling.STABLE, "protocol drift")
    if stage != "pilot":
        original = study.order(False) if stage == "abc" else study.diagnostic_order()
        check([(t["load"], t["name"]) for t in items] == list(original), "schedule drift")
    # Keep the historical source manifest intact. The new scheduling inputs
    # and treatment are committed separately, before the first trial starts.
    files = {p: digest(HERE/p) for p in ("sampler.py", "sampling.py", "frame_gaps.py", "inputs.sha256")}
    for line in (HERE/"inputs.sha256").read_text().splitlines():
        expected, name = line.split("  ")
        check(digest(study.ROOT/name) == expected, "frozen input changed: " + name)
    return dict(stage=stage, go=version, cpu=cpu, shared=shared, order=items, sources=files,
                host=HOST, base=study.BASE, protocol=study.PROTOCOL, period_ns=sampling.PERIOD)


def mask(item, cpu):
    if item["name"] not in ("k2", "k4", "k6"):
        return None
    return HOST if item["placement"] == "shared" else [cpu]


def location(config, item):
    key = Path(item["load"])/item["name"]
    return Path(item["placement"])/key if config["stage"] == "pilot" else key


def cpu_stats():
    return {key: int(value) for key, value in
            (line.split() for line in Path("/sys/fs/cgroup/cpu.stat").read_text().splitlines())}


def sample(mid, observer):
    # Read Linux's process scheduler, not a counter from the application.
    # Optional schedstat may be absent or masked. Never convert that to zero.
    cpu = cpu_stats()
    stats = [None]*3
    if observer:
        try:
            stats = list(map(int, Path(f"/proc/{observer}/schedstat").read_text().split()))
        except (FileNotFoundError, PermissionError):
            pass
    return dict(id=mid, mono_ns=time.monotonic_ns(), **{k: cpu[k] for k in sampling.CPU},
                **dict(zip(sampling.SCHED, stats, strict=True)))


class Scheduled(study.Trial):
    def __init__(self, *args, recording, **kwargs):
        super().__init__(*args, **kwargs)
        self.recording = recording
        self.pid = recording["pids"].get("observer")

    def align(self, start_ns, procs):
        super().align(start_ns, procs)
        pids = self.recording["pids"]
        pids.update(self.meta["pids"])
        masks = {k: sorted(os.sched_getaffinity(pid)) for k, pid in pids.items()}
        self.recording["masks"].append(masks)
        self.recording["samples"].append(sample(self.meta["windows"][-1]["phase"], self.pid))

    def capture(self, arm, offline, clients, rows):
        super().capture(arm, offline, clients, rows)
        self.recording["samples"].append(sample(rows[0][0], self.pid))


def deployment(dist):
    return study.deployment([dist/a/"build.json" for a in replay.ARMS], False)


def collect(dist, folder, config, build, item):
    key = location(config, item)
    path = folder/"raw"/key
    path.parent.mkdir(parents=True, exist_ok=True)
    check(not path.exists() and deployment(dist) == build, "changed deployment or occupied trial")
    version, name = config["go"], item["name"]
    profile, _, windows, expected = replay.old["layout"](version, name, False, scale=item["scale"])
    target = mask(item, config["cpu"])
    check(bool(target) == (profile == "C") and sorted(os.sched_getaffinity(0)) == HOST, "driver affinity")
    meta = dict(base=study.BASE, protocol=study.PROTOCOL, sources=study.sources(), trial=name, load=item["load"],
                profile=profile, smoke=False, windows=[])
    scheduling = dict(plan=digest(folder/"plan.json"), key=key.as_posix(), pids=dict(driver=os.getpid()),
                      masks=[], samples=[], before=cpu_stats())
    print(version, key, profile, expected[3], "observer CPUs", target, flush=True)
    with tempfile.TemporaryDirectory(dir="/dev/shm") as tmp:
        try:
            with (study.observer.watch(tmp) if target else nullcontext()) as monitor:
                if monitor:
                    pid = scheduling["pids"]["observer"] = monitor.proc.pid
                    os.sched_setaffinity(pid, target)
                    check(sorted(os.sched_getaffinity(pid)) == target, "observer affinity")
                kind = partial(Scheduled, meta=meta, monitor=monitor, scale=item["scale"], recording=scheduling)
                study.driver["trial"](dist, path, False, windows[0][0], version, kind)
                if monitor:
                    monitor.check()
        finally:
            for file in ("observer.csv", "lifecycle.csv"):
                if path.is_dir() and (Path(tmp)/file).is_file():
                    shutil.copyfile(Path(tmp)/file, path/file)
    scheduling.update(after=cpu_stats())
    sampling.check_affinity(scheduling, meta["pids"], target)
    save(folder/"timing"/("-".join(key.parts)+".json"), scheduling)
    save(path/"m51.json", meta)


def coverage(trials, arm):
    hits = [(t["name"], c["phase"], c["tick"]) for t in trials for c in t["stalls"] if c["arm"] == arm]
    counts = replay.quality(trials, arm)
    check(len(hits) == counts["n"] == counts["valid"]+counts["no_frame"]+counts["clock"], "slow accounting")
    return dict(**counts, calls=sum(t["cases"][arm]["n"] for t in trials),
                trials_with_slow=len({h[0] for h in hits}), batches_with_slow=len(set(hits)))


def verify_trial(trial, controls, scale):
    warnings = [k for k in ("errors", "dropped") if trial["observed"][k]]
    if trial.get("observer", {}).get("max_clock_ns", 0) > replay.MS:
        warnings.append("clock")
    if trial["load"] == "sync":
        sync = trial["sync"]
        check(sync["slots"] == 2560*scale, "sync grid")
        if 100*sync["lost"] > sync["slots"]:
            warnings.append("sync")
    for arm in replay.ARMS:
        stats = trial["resources"][arm]
        check(stats["bounded"] is (stats["growth"] < 1024), "resource accounting")
        if not stats["bounded"]:
            warnings.append("resources/"+arm)
        rows = [r for batch in controls[trial["profile"], arm] for r in batch["rows"]]
        check(len(rows) == len({r["id"] for r in rows}) == trial["cases"][arm]["n"] == 1408*scale,
              "incomplete application IDs")
        if trial["profile"] == "C":
            slow = {(trial["name"], r["id"]): r["parts"]["finish"] for r in rows
                    if r["parts"]["finish"] > sampling.SLOW}
            check(study.gate["coverage"]([trial], arm, slow) == replay.quality([trial], arm),
                  "slow calls or frame qualification disagree")
    return warnings


def read_timing(folder, config, item, trial):
    key = location(config, item)
    source = folder/"timing"/("-".join(key.parts)+".json")
    record = replay.load(source)
    check(record["plan"] == digest(folder/"plan.json") and record["key"] == key.as_posix(), "schedule binding")
    sampling.check_affinity(record, trial["pids"], mask(item, config["cpu"]))
    for counter in sampling.CPU:
        check(0 <= record["before"][counter] <= record["samples"][0][counter] <=
              record["samples"][-1][counter] <= record["after"][counter], "cgroup bounds")
    return source, sampling.inspect(folder/"raw"/key, trial, record)


def report(folder):
    check(not folder.is_symlink() and all(not p.is_symlink() for p in folder.rglob("*")), "linked input")
    config = replay.load(folder/"plan.json")
    stage, version = config["stage"], config["go"]
    check(config == plan(stage, version, config["cpu"], config["shared"]), "changed experiment plan")
    hashes = {"plan.json": digest(folder/"plan.json")}
    sources = study.sources()
    totals, servers = Counter(), set()
    previous = hardware = build = None
    groups = {m: [] for m in study.LOADS}
    controls = {m: defaultdict(list) for m in study.LOADS}
    flags = {}
    for item in config["order"]:
        mode = item["load"]
        key = location(config, item)
        path = folder/"raw"/key
        current = study.deployment([path/(a+".json") for a in replay.ARMS], False)
        check(current["go"] == version and (not build or current == build), "changed deployment")
        build = current
        run = replay.load(path/"run.json")
        start, end = (datetime.fromisoformat(run[k]) for k in ("started", "finished"))
        check((not previous or previous < start) and start < end, "reordered or overlapping trials")
        previous = end
        snapshots = [w["before"] for w in run["windows"]]
        settings = {k: run[k] for k in replay.old["CONFIG"]}
        settings["redis_version"] = snapshots[0]["redis_version"]
        server = snapshots[0]["run_id"]
        check(server not in servers and re.fullmatch(r"8\.0\.\d+", settings["redis_version"]) and
              all(w["run_id"] == server and w["redis_version"] == settings["redis_version"] for w in snapshots),
              "reused or changed Redis")
        servers.add(server)
        check(all(settings["disk"]["queue/"+k+"_block_size"] == "4096" for k in ("logical", "physical"))
              and (not hardware or hardware == settings), "hardware drift")
        hardware = settings
        own = defaultdict(list)
        trial, files = replay.measurement(path, False, version, own, run, sources,
                                          study=study, reader=study.observer, scale=item["scale"])
        check(trial["total"]["seconds"] == 128*item["scale"], "unexpected duration")
        warnings = verify_trial(trial, own, item["scale"])
        if warnings:
            flags[key.as_posix()] = warnings
        source, timing = read_timing(folder, config, item, trial)
        trial.update(placement=item["placement"], scheduling=timing, warnings=warnings)
        groups[mode].append(trial)
        totals.update(trial["total"])
        if stage == "abc":
            for pair, rows in own.items():
                controls[mode][pair].extend(rows)
        hashes[source.relative_to(folder).as_posix()] = digest(source)
        for name, checksum in files.items():
            check(name.startswith(f"{mode}/{path.name}/"), "unexpected record path")
            relative = Path(name).relative_to(Path(mode)/path.name)
            hashes["raw/"+(key/relative).as_posix()] = checksum

    check(set(hashes) == {p.relative_to(folder).as_posix() for p in folder.rglob("*")
                          if p.is_file() and p != folder/"summary.json"}, "unexpected record inventory")
    result = dict(**config, build=build, hardware=hardware, total=dict(totals), groups=groups, warnings=flags,
                  servers=sorted(servers), sha256=hashes, coverage={})
    if stage == "pilot":
        changes = result["changes"] = {}
        for mode, trials in groups.items():
            indexed = {t["placement"]: t for t in trials}
            result["coverage"][mode] = {k: {a: coverage([t], a) for a in replay.ARMS}
                                        for k, t in indexed.items()}
            changes[mode] = {}
            for arm in replay.ARMS:
                values = {k: t["cases"][arm]["job_us"]["p99"] for k, t in indexed.items()}
                changes[mode][arm] = dict(p99_us=values, **study.gate["compare"](values["shared"], values["pinned"]))
        return result

    for mode, trials in groups.items():
        independent = [t for t in trials if t["profile"] == "C"]
        result["coverage"][mode] = {a: coverage(independent, a) for a in replay.ARMS}
    if stage == "abc":
        # Preserve the original joint decision for comparison. Only timing and
        # resource checks enter the separate overhead gate. Panel calls are
        # never pooled with this experiment.
        calibration = {m: replay.evaluate(group, controls[m], hardware["clock_ticks"]) for m, group in groups.items()}
        study.validate(groups, controls, calibration)
        result["calibration"] = calibration
        result["p99_exceeded"] = [f"{m}/{a}/{k}" for m, arms in calibration.items() for a, entry in arms.items()
                                  for k, change in entry["changes"].items() if change["exceeded"]]
    return result


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("stage", choices=("pilot", "abc", "panel", "replay"))
    p.add_argument("directory", type=Path)
    p.add_argument("--dist", type=Path)
    p.add_argument("--cpu", type=int, default=4)
    p.add_argument("--shared", action="store_true")
    args = p.parse_args()
    folder = args.directory.resolve()
    if args.stage != "replay":
        if not args.dist:
            p.error("collection needs --dist")
        dist = args.dist.resolve()
        build = deployment(dist)
        config = plan(args.stage, build["go"], args.cpu, args.shared)
        disk = study.driver["paired"]["hardware"]()
        check(disk and disk["queue/logical_block_size"] == disk["queue/physical_block_size"] == "4096",
              "4 KiB storage required")
        folder.mkdir(parents=True)
        (folder/"timing").mkdir()
        save(folder/"plan.json", config)
        print("sampler", args.stage, digest(folder/"plan.json"), flush=True)
        for item in config["order"]:
            check(plan(args.stage, build["go"], args.cpu, args.shared) == config, "sources changed")
            collect(dist, folder, config, build, item)
    summary = folder/"summary.json"
    result = report(folder)
    data = encoded(result)
    if args.stage != "replay":
        save(summary, result)
    check(summary.read_bytes() == data, "changed summary")
    print(result["stage"], result["go"], result["total"], result["warnings"], digest(summary))


if __name__ == "__main__":
    main()
