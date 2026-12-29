"""Replay a complete sequence of single-process comparisons, independent of the driver."""
import argparse
from collections import Counter, defaultdict
from datetime import datetime
import json
from pathlib import Path
import re
import runpy
import tempfile

import m49_watch

ROOT = Path(__file__).resolve().parents[1]
BASE = "09b2d8b8db6828e401c9d750ca99815506fd19df"
PLAN = "ddb8a9650e5f97f5810788e1694aec3f0018a73ebf332cbbc39f352c2c999173"
RECHECK = "2b46df72bd2de04c085a683438a61a98e8b68cc4c73e43bf46ff9481045b142d"
last = runpy.run_path(str(ROOT/"scripts/m48-report.py"))
prior, paired, old = [last[k] for k in ("prior", "paired", "old")]
load, digest, quantiles, ARMS = [last[k] for k in ("load", "digest", "quantiles", "ARMS")]
FILES = {"detail.json", "stock.json", "clocks.json", "run.json", "latency.csv",
         "events.csv", "bursts.csv", "samples.csv", "timeline.csv"}
CONFIG = ("disk", "limits", "images", "mysql", "clock_ticks", "platform", "gomaxprocs")


def check(ok, detail):
    if not ok:
        raise ValueError("M49: "+detail)


def layout(version, name, smoke, *, initial=False):
    i = int(name[1:])
    v27 = version == "go1.27.0"
    calibration = name.startswith("k")
    profile = ("ABC", "BCA", "CAB")[i//3][i%3] if calibration else "C"
    outage = not calibration and ((i in (1, 2, 5)) != v27)
    count = 1 if calibration else 2 if smoke else 6
    start = ((400 if v27 else 300)+i) if calibration else ((200 if v27 else 100)+10*i)
    lengths = (270, 8, 60, 270)
    if calibration:
        lengths = (24, 8, 8, 24) if initial else (48, 16, 16, 48)
        if not initial:
            start += 200
    if smoke:
        lengths = (4, 4, 4, 4)
    phases = ("pre12", "offline" if outage else "online", "post4", "post12")
    plan = [(n, p, sec, workers) for n in range(start, start+count)
            for p, sec, workers in zip(phases, lengths, (12, 12, 4, 12), strict=True)]
    http, jobs, reject = (54528, 13632, 384)
    if calibration:
        http, jobs, reject = (5632, 1408, 0) if initial else (11264, 2816, 0)
    if smoke:
        http, jobs, reject = (1280, 320, 192)
    expected = (http, jobs-outage*reject//2, outage*reject, sum(lengths), 2*sum(lengths))
    return profile, outage, plan, tuple(n*count for n in expected)


def deployment(folder, smoke):
    a, b = [load(folder/(arm+".json")) for arm in ARMS]
    versions = (*paired["STABLE"], "go1.28rc1") if smoke else paired["STABLE"]
    original = load(ROOT/"plans/m48/evidence/go1.26.12/summary.json")["build"]
    check(a == b and a == dict(original, go=a["go"], version="v0.1.0-m49.0", candidate=BASE,
                                app_sha256=a["app_sha256"]) and a["go"] in versions and
          re.fullmatch("[0-9a-f]{64}", a["app_sha256"]), "binary or fixture identity")
    return a


def independent(path, stamps, probes, slow):
    for key, (first, end) in stamps.items():
        trace, stats = m49_watch.read(path/(key+"-watch.csv"), first[1], end[1])
        probes[key]["observer"] = stats
        for call in slow:
            if call["id"].split("-")[0]+"/"+call["phase"] != key:
                continue
            call["quality"] = "clock"
            if call["queues"] is None:
                continue
            args = (trace, *call["interval"], call["socket"]["port"])
            frames = m49_watch.coverage(*args)
            call["frames"], call["observer"] = frames, m49_watch.overlap(*args)
            check(call["observer"]["inside"] == frames["valid"], "frame accounting")
            call["quality"] = next((k for k in ("valid", "ambiguous", "missing") if frames[k]), "no_frame")


def coverage(trials):
    calls = [c for t in trials for c in t["stalls"]]
    counts = Counter(c["quality"] for c in calls)
    n, valid = len(calls), counts["valid"]
    errors = sum(t["observed"][k] for t in trials for k in ("errors", "dropped"))
    return dict(n=n, valid=valid, ambiguous=counts["ambiguous"], missing=counts["missing"],
                no_frame=counts["no_frame"], clock=counts["clock"], errors=errors,
                target=(5*valid >= 4*n and not errors) if n else None)


def resources(windows, arm):
    stats = prior["resources"](windows, arm)
    samples = [s for w in windows for s in w["samples"] if s["arm"] == arm]
    for key, s in (("first", samples[0]), ("last", samples[-1])):
        stats[key] = {k: s[k] for k in paired["prior"]["RESOURCES"]}
    stats["peak_open"] = max(s["pools"]["0"]["OpenConnections"] for s in samples)
    return stats


def latency(batches, seconds):
    rows = [r for b in batches for r in b["rows"]]
    kinds = ("echo", "db", "cache", "job")
    times = {k: quantiles([r[k+"_us"] for r in rows]) for k in kinds}
    times["all"] = quantiles([r[k+"_us"] for r in rows for k in kinds])
    n = 4*len(rows)
    rejected = sum(r[k+"_code"] == 503 for r in rows for k in kinds)
    return dict(n=n, rejected=rejected, http_us=times, seconds=seconds, http_per_s=n/seconds,
                success_per_s=(n-rejected)/seconds)


def aggregate(arms, plan, arm, subset, threshold):
    phases = {}
    for phase in ("pre12", "post12"):
        phases[phase] = [b for n in subset for b in arms[n, phase, arm, 0]]
    comparison = old["compare"](phases["pre12"], phases["post12"], threshold)
    windows = {}
    for phase in dict.fromkeys(w[1] for w in plan):
        seconds = sum(s for n, p, s, _ in plan if p == phase and n in subset)
        batches = [b for n in subset for b in arms[n, phase, arm, 0]]
        windows[phase] = latency(batches, seconds)
        if phase in phases:
            windows[phase]["timing"] = last["summarize"](batches)
    return dict(change=comparison, windows=windows)


def measure(path, smoke, version, controls, *, initial=False, observer=independent, extra_files=()):
    name = path.name
    profile, outage, plan, expected = layout(version, name, smoke, initial=initial)
    run, clocks = load(path/"run.json"), load(path/"clocks.json")
    labels = list(dict.fromkeys(n for n, *_ in plan))
    check(clocks["reference"] == labels[0] and clocks["idle_image"] == run["images"][1] and
          list(clocks["anchors"]) == [f"c{n}" for n in labels], "wrong clock set")
    anchors = {c+"/"+p: t for c, phases in clocks["anchors"].items() for p, t in phases.items()}
    suffixes = [".csv", "-queues.csv"] + (["-watch.csv"] if profile == "C" and observer is independent else [])
    files = FILES | set(extra_files) | {p+s for p in anchors for s in suffixes}
    check({str(p.relative_to(path)) for p in path.rglob("*") if not p.is_dir()} == files, "missing or extra record")
    windows, arms, total, _, delays = paired["read_run"](path, smoke, version, ARMS, plan, prior["ordering"], expected)
    enabled = profile != "A"
    observed, probes, slow, common = prior["collect"](path, windows, arms, anchors, enabled, per_cycle=True)
    check(total["committed"] == observed["finish"] == observed["connected"]+observed["reset"]
          == 2*observed["timeline"] and observed["socket"] == total["committed"]*enabled, "coverage")
    if profile == "C":
        observer(path, anchors, probes, slow)
    usage = {a: resources(windows, a) for a in ARMS}
    cases = {}
    for arm in ARMS:
        if name.startswith("k"):
            batches = [b for (n, p, a, _), bs in arms.items() if a == arm for b in bs]
            controls[profile, arm].extend(batches)
            cases[arm] = prior["costs"](batches, sum(usage[arm]["ticks"].values()), run["clock_ticks"])
            continue
        cycles = [aggregate(arms, plan, arm, [n], 20) for n in labels]
        cases[arm] = dict(cycles=cycles, all=aggregate(arms, plan, arm, labels, 10),
                          later=aggregate(arms, plan, arm, labels[1:], 10))
    data = dict(name=name, group="outage" if outage else "control", profile=profile, started=run["started"],
                finished=run["finished"], resources=usage, total=total, cases=cases, observed=dict(observed),
                probes=probes, stalls=slow, common=common, peak_late_ms=max(delays),
                over_slot=sum(d >= 500 for d in delays))
    return data, {name+"/"+f: digest(path/f) for f in files}


def calibration_tail(batches):
    # Post-hoc concentration diagnostics only. No filtered quantile enters the gate.
    ranked = sorted(((row, index) for index, batch in enumerate(batches) for row in batch["rows"]),
                    key=lambda pair: (pair[0]["job_us"], pair[0]["id"]), reverse=True)
    slow = ranked[:(len(ranked)+99)//100]
    hits = Counter(index for _, index in slow)
    return dict(n=len(slow), batches=len(hits), top_three=sum(n for _, n in hits.most_common(3)),
                sync=sum(max(batches[i]["bin_max_ps"], batches[i]["redo_max_ps"]) >= 10**10 for _, i in slow),
                commit=sum(r["commit_ns"] >= 10**7 for r, _ in slow), wait=sum(r["wait_ns"] >= 10**7 for r, _ in slow),
                redis=sum(r["parts"]["finish"] > 20_000_000 for r, _ in slow))


def decisions(trials):
    # Repetition is per independent *pair*, never per window in the same process.
    hits = Counter()
    pairs = []
    for index in range(0, len(trials), 2):
        arms = {trial["group"]: trial for trial in trials[index:index+2]}
        check(set(arms) == {"control", "outage"}, "incomplete comparison")
        effects, alerts = {}, []
        for arm in ARMS:
            changes = {}
            for group, trial in arms.items():
                observations = trial["cases"][arm]
                changes[group] = {key: value["change"]["delta"] for key, value in (
                    ("first", observations["cycles"][0]), ("later", observations["later"]),
                    ("all", observations["all"]))}
                for period, flagged in (("all", observations["all"]["change"]["exceeded"]),
                                        ("later", observations["later"]["change"]["exceeded"]),
                                        ("single", any(c["change"]["exceeded"] for c in observations["cycles"]))):
                    if flagged:
                        alerts.append(f"{arm}/{group}/{period}")
            effects[arm] = {p: changes["outage"][p]-changes["control"][p] for p in changes["outage"]}
        hits.update(alerts)
        pairs.append(dict(outage=arms["outage"]["name"], control=arms["control"]["name"],
                          net_us=effects, alerts=sorted(alerts)))
    return dict(pairs=pairs, repeat_required=bool(pairs and pairs[0]["alerts"]),
                repeated=sorted(key for key, n in hits.items() if len(pairs) == 3 and n >= 2))


def report(folder, smoke, *, calibration_only=False, screen=False, initial=False):
    check(not initial or (not smoke and calibration_only), "initial calibration only")
    check(digest(ROOT/"plans/m49/recheck.md") == RECHECK, "changed recheck")
    check(digest(ROOT/"plans/m49/protocol.md") == PLAN, "changed protocol")
    names = [f"k{i}" for i in range(3 if smoke else 9)]
    if not calibration_only:
        names += [f"r{i}" for i in range(6 if (folder/"r2").exists() else 2)]
    check({p.name for p in folder.iterdir()} == set(names), "trial inventory")
    build = deployment(folder/"k0", smoke)
    version = build["go"]
    hardware, previous = None, None
    servers = set()
    totals, costs = Counter(), Counter()
    controls = defaultdict(list)
    trials, calibrations, hashes = [], [], {}
    for name in names:
        path = folder/name
        check(deployment(path, smoke) == build, "changed binary")
        run = load(path/"run.json")
        config = {k: run[k] for k in CONFIG}
        snapshots = [w["before"] for w in run["windows"] if w["before"]]
        config["redis_version"] = snapshots[0]["redis_version"]
        check(re.fullmatch(r"8\.0\.\d+", config["redis_version"]) and all(
              s["run_id"] not in servers and s["redis_version"] == config["redis_version"]
              for s in snapshots), "reused Redis or version")
        servers.update(s["run_id"] for s in snapshots)
        check(not hardware or hardware == config, "hardware or service drift")
        hardware = config
        if not smoke:
            disk = config["disk"]
            check(disk["queue/logical_block_size"] == disk["queue/physical_block_size"] == "4096", "storage")
        start, end = (datetime.fromisoformat(run[k]) for k in ("started", "finished"))
        check(start < end and (previous is None or previous < start), "overlap")
        previous = end
        data, files = measure(path, smoke, version, controls, initial=initial)
        hashes.update(files)
        if name.startswith("k"):
            calibrations.append(data)
            tally = costs
        else:
            trials.append(data)
            tally = totals
        tally.update(data["total"])
        tally.update(data["observed"])
    calibration = last["calibration"](calibrations, controls, hardware["clock_ticks"])
    for arm, entry in calibration.items():
        entry["tail"] = {p: calibration_tail(controls[p, arm]) for p in "ABC"}
    interference = any(delta["exceeded"] for item in calibration.values() for delta in item["changes"].values())
    check(smoke or not trials or not interference, "formal timing with excessive calibration cost")
    result = decisions(trials)
    if trials and not smoke and not screen:
        check(len(trials) == (6 if result["repeat_required"] else 2), "incorrect number of repeats")
    bounded = None
    if trials and not smoke:
        bounded = all(trial["resources"][arm]["bounded"] for trial in trials for arm in ARMS)
    quality = {trial["name"]: coverage([trial]) for trial in trials}
    mode = "initial" if initial else "smoke" if smoke else "calibration" if calibration_only else "full"
    return dict(candidate=BASE, protocol=PLAN, recheck=None if initial else RECHECK, go=version, mode=mode,
                calibration_coverage=coverage([t for t in calibrations if t["profile"] == "C"]),
                build=build, hardware=hardware, calibration=calibration, interference=interference,
                calibration_total=dict(costs), calibrations=calibrations, trials=trials, total=dict(totals),
                checks=result, bounded=bounded, coverage=coverage(trials), by_trial=quality, sha256=hashes)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    parser.add_argument("--smoke", action="store_true")
    group = parser.add_mutually_exclusive_group()
    group.add_argument("--calibration", action="store_true", help="validate raw calibration and stop on interference")
    group.add_argument("--screen", action="store_true", help="screen a raw pair for independent repeats")
    group.add_argument("--write", action="store_true", help="create a replayed summary from archived inputs")
    source = parser.add_mutually_exclusive_group()
    source.add_argument("--initial", action="store_true", help="replay the first calibration, without formal trials")
    source.add_argument("--stopped", action="store_true", help="replay a blocked recheck, without formal trials")
    args = parser.parse_args()
    if (args.initial or args.stopped) and (args.screen or args.smoke or args.calibration and args.stopped):
        parser.error("invalid calibration mode")
    if args.calibration or args.screen:
        data = report(args.folder, args.smoke, calibration_only=args.calibration, screen=args.screen,
                      initial=args.initial)
        print(data["go"], "calibration changes (us)", {a: {k: v["delta"] for k, v in entry["changes"].items()}
              for a, entry in data["calibration"].items()})
        print("calibration coverage", data["calibration_coverage"])
        print(data["checks"])
        check(args.smoke or not data["interference"], "calibration threshold crossed")
        if args.screen and data["checks"]["repeat_required"]:
            print("M49: two additional independent pairs required")
    else:
        from m49_archive import unpack
        with tempfile.TemporaryDirectory() as tmp:
            unpack(args.folder/"data", Path(tmp))
            data = report(Path(tmp), args.smoke, calibration_only=args.initial or args.stopped, initial=args.initial)
            check(not args.stopped or data["interference"], "unjustified stop")
        target = args.folder/"summary.json"
        raw = json.dumps(data, indent=2, sort_keys=True)+"\n"
        if args.write:
            target.write_text(raw)
        check(raw == target.read_text(), "summary mismatch")
        print("M49", data["go"], data["mode"], data["total"] or data["calibration_total"], "verified")
