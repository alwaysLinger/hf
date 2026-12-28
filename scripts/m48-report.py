"""Independent M48 schedule, accounting, calibration and cold/warm contrasts."""
import argparse
from collections import Counter, defaultdict
import csv
from datetime import datetime
import json
from pathlib import Path
import re
import runpy
import tempfile

from m47_archive import unpack
import m48_watch

ROOT = Path(__file__).resolve().parents[1]
prior = runpy.run_path(str(ROOT/"scripts/m47-report.py"))
paired, old = prior["paired"], prior["old"]
load, digest, quantiles, MS = (prior[k] for k in ("load", "digest", "quantiles", "MS"))
BASE = "9145c0dbd9424ee285bd251b8c8c71e1839eff68"
PLAN = "e8d9d4499abcf0203f4edf4017e9dc6f672d60d4e602a96ccff887b42f598c9e"
ARMS = ("detail", "stock")
PHASES = ("pre12", "post12")


def check(ok, msg):
    if not ok:
        raise ValueError("M48: "+msg)


def deployment(folder, smoke):
    a, b = [load(folder/(arm+".json")) for arm in ARMS]
    versions = (*paired["STABLE"], "go1.28rc1") if smoke else paired["STABLE"]
    ref = load(ROOT/"plans/m46/evidence/go1.26.12/r0/stock.json")
    sources = dict(ref["sources"])
    sources.update({"entry.go.tmpl": "21f17762192d070a20b5a25aa751eb0f1feeda3702b1173cae59199c852338b4",
                    "probe.go.tmpl": "8cd7a5561bf030974ec5d1315bcc86f0d38f737a261b34c1da0dcd6f056b388f",
                    "measure.go.tmpl": "0dd79fb9af14581e75e1d494b8b0822b40030c4f3bd1f6075aff91045b441c1e"})
    for name in ("profile.patch", "socket.patch", "socket.go.tmpl"):
        sources[name] = digest(ROOT/"src/fixtures/m47"/name)
    check(a == b and a["module"] == "github.com/hyperf/hf" and a["candidate"] == BASE and
          a["version"] == "v0.1.0-m48.0" and a["go"] in versions and a["redis"] == "v9.17.3" and
          a["config_sha256"] == ref["config_sha256"] and re.fullmatch("[0-9a-f]{64}", a["app_sha256"]),
          "deployment")
    check(a["sources"] == sources, "fixture identity")
    return a


def layout(version, smoke, name):
    i = int(name[1:])
    calibrating = name.startswith("k")
    v27 = version == "go1.27.0"
    n = int(not v27) if calibrating else i//2
    warm = not calibrating and ((i % 4 in (1, 2)) != v27)
    profile = ("ABC", "BCA", "CAB")[i//3][i % 3] if calibrating else "C"
    plan = list(paired["plan"](version, smoke))[4*n:4*n+4]
    if calibrating and not smoke:
        plan = [(n, phase, sec, w) for (_, phase, _, w), sec in zip(plan, (24, 8, 8, 24), strict=True)]
    offline = plan[1][1] == "offline"
    if warm:
        plan.insert(0, (n, "warm", 4 if smoke else 180, 12))
    if smoke:
        counts = (1280+384*warm, 320-96*offline+96*warm, 192*offline, 16+4*warm, 32+8*warm)
    elif calibrating:
        counts = (5632, 1408, 0, 64, 128)
    else:
        counts = (54528+17280*warm, 13632-192*offline+4320*warm, 384*offline, 608+180*warm, 1216+360*warm)
    return n, profile, warm, offline, plan, counts


def independent(folder, anchors, probes, stalls):
    # M47 has already checked every sample against its own message and monotonic clock.
    samples = defaultdict(list)
    with (folder/"samples.csv").open(newline="") as stream:
        for row in csv.DictReader(stream):
            samples[row["id"]].append((int(row["begin_ns"]), int(row["end_ns"])))
    for phase, stamps in anchors.items():
        trace, stats = m48_watch.read(folder/(phase+"-watch.csv"), stamps[0][1], stamps[1][1])
        probes[phase]["observer"] = stats
        for s in stalls:
            if s["phase"] != phase:
                continue
            s["observer"] = s["gap_observer"] = None
            if s["queues"] is None:  # M47 clock uncertainty over 1 ms
                continue
            sock, (start, end) = s["socket"], s["interval"]
            port = sock["port"]
            s["observer"] = m48_watch.overlap(trace, start, end, port)
            edges = [(0, 0), *samples[s["id"]], (s["finish_ns"], s["finish_ns"])]
            a, b = max(((x[1], y[0]) for x, y in zip(edges, edges[1:])), key=lambda v: v[1]-v[0])
            check(b-a == sock["max_gap_ns"], "socket gap")
            # Allow for the wall/monotonic discrepancy at either end before counting
            # an independent observation as fully inside the missing interval.
            margin = abs(end-start-s["finish_ns"])+2000
            if b-a > 2*margin:
                s["gap_observer"] = m48_watch.overlap(trace, start+a+margin, start+b-margin, port)


def slowest_percent(batches):
    # Use the same IDs for both the time buckets and the per-stage averages.
    jobs = [(row, b["tick"]) for b in batches for row in b["rows"]]
    jobs.sort(key=lambda item: (item[0]["job_us"], item[0]["id"]), reverse=True)
    return jobs[:(len(jobs)+99)//100]


def concentration(batches):
    tail = slowest_percent(batches)
    buckets = Counter(t//30 for _, t in tail)
    inside = buckets[3]+buckets[4]
    return dict(n=len(tail), inside=inside, clustered=9*inside >= 4*len(tail),
                buckets=[buckets[i] for i in range(1+max(b["tick"] for b in batches)//30)])


def summarize(batches):
    parts = [r["parts"] for b in batches for r in b["rows"]]
    def counts(bs):
        sync = [max(b["bin_max_ps"], b["redo_max_ps"]) > 20*10**9 for b in bs]
        slow = [max(r["job_us"] for r in b["rows"]) > 50_000 for b in bs]
        return dict(n=len(bs), slow=sum(slow), sync=sum(sync),
                    both=sum(a and b for a, b in zip(sync, slow, strict=True)),
                    throttled=sum(b["throttled_us"] > 0 for b in bs), gc=sum(b["gc"] > 0 for b in bs))
    return dict(n=len(parts), job_us=quantiles([p["job"]//1000 for p in parts]),
                tail=concentration(batches), without_ns=prior["without"](parts),
                mean_tail_ns=old["means"]([r["parts"] for r, _ in slowest_percent(batches)]),
                middle=counts([b for b in batches if 90 <= b["tick"] < 150]),
                other=counts([b for b in batches if not 90 <= b["tick"] < 150]))


def calibration(trials, controls, hz):
    out = {}
    for arm in ARMS:
        costs = {}
        for p in "ABC":
            ticks = sum(t["cases"][arm]["ticks"] for t in trials if t["profile"] == p)
            costs[p] = prior["costs"](controls[p, arm], ticks, hz)
        contrasts = {}
        for a, b in ("AB", "BC", "AC"):
            difference = old["compare"](controls[a, arm], controls[b, arm], 10)
            directions = []
            for i in range(0, len(trials), 3):
                group = {t["profile"]: t for t in trials[i:i+3]}
                x, y = (group[p]["cases"][arm]["job_us"]["p99"] for p in (a, b))
                directions.append(dict(before=group[a]["name"], after=group[b]["name"], delta_us=y-x))
            contrasts[a+b] = dict(**difference, directions=directions)
        out[arm] = dict(costs=costs, changes=contrasts)
    return out


def combine(trials, groups):
    result, effects = [], {}
    for arm in ARMS:
        adjustment = {}
        for startup in ("cold", "warm"):
            change = {}
            for group in ("outage", "control"):
                key = (startup, group, arm)
                subset = [t for t in trials if (t["startup"], t["group"]) == key[:2]]
                alerts = [t["number"] for t in subset if t["cases"][arm]["exceeded"]]
                pair = [groups[*key, p] for p in PHASES]
                change[group] = old["compare"](*pair, 10)
                phases = {}
                for p in (("warm", *PHASES) if startup == "warm" else PHASES):
                    data = phases[p] = summarize(groups[*key, p])
                    clusters = [t["number"] for t in subset if t["cases"][arm]["windows"][p]["tail"]["clustered"]]
                    data["cluster_rounds"] = clusters
                    data["repeated_cluster"] = data["tail"]["clustered"] and len(clusters) >= 2
                result.append(dict(arm=arm, startup=startup, group=group, windows=phases, alerts=alerts,
                                   repeated=len(alerts) >= 2, **change[group]))
            adjustment[startup] = change["outage"]["delta"]-change["control"]["delta"]
        effects[arm] = dict(**adjustment, warm_minus_cold=adjustment["warm"]-adjustment["cold"])
    return result, effects


def coverage(trials):
    # Separate the preheat observations so they cannot improve the primary rate.
    out = {}
    for warm in (False, True):
        selected = [dict(t, stalls=[s for s in t["stalls"] if (s["phase"] == "warm") == warm])
                    for t in trials]
        groups = prior["coverage"](selected)
        for key, stats in groups.items():
            rows = [s for t in selected for s in t["stalls"]
                    if key == "all" or (s["finish_ns"] <= 30*MS) == (key == "to30")]
            observations = [s["observer"] for s in rows if s["observer"]]
            matched = sum(o["inside"] > 0 for o in observations)
            stats.update(independent=matched, independent_target=10*matched >= 9*len(rows) if rows else None,
                         gap_matches=sum(bool(s["gap_observer"] and s["gap_observer"]["inside"]) for s in rows),
                         blind_ns=max((o["max_blind_ns"] for o in observations), default=None))
        out["warmup" if warm else "measured"] = groups
    return out


def report(folder, smoke):
    check(digest(ROOT/"plans/m48/protocol.md") == PLAN, "protocol changed")
    names = [f"k{i}" for i in range(3 if smoke else 9)]+[f"r{i}" for i in range(4 if smoke else 12)]
    check({p.name for p in folder.iterdir()} == set(names), "trial inventory")
    build = deployment(folder/"k0", smoke)
    version = build["go"]
    trials, calibration_runs, hashes, servers = [], [], {}, set()
    groups, controls = defaultdict(list), defaultdict(list)
    totals, calibration_total, warmup = Counter(), Counter(), Counter()
    hardware, previous = None, None
    for name in names:
        path = folder/name
        check(deployment(path, smoke) == build, "different binaries")
        n, profile, warm, offline, plan, counts = layout(version, smoke, name)
        run, clocks = load(path/"run.json"), load(path/"clocks.json")
        check(clocks["reference"] == n and clocks["idle_image"] == run["images"][1], "control")
        config = {k: run[k] for k in ("disk", "limits", "images", "mysql", "clock_ticks", "platform", "gomaxprocs")}
        config["redis_version"] = run["windows"][0]["before"]["redis_version"]
        check(not hardware or config == hardware, "hardware or service drift")
        hardware = config
        if not smoke:
            disk = config["disk"]
            check(disk["queue/logical_block_size"] == disk["queue/physical_block_size"] == "4096", "storage")
        start, end = [datetime.fromisoformat(run[k]) for k in ("started", "finished")]
        check(start < end and (previous is None or previous < start), "overlapping trials")
        previous = end
        windows, arms, total, _, delays = paired["read_run"](path, smoke, version, ARMS, plan, prior["ordering"], counts)
        snapshots = [w["before"] for w in windows if w["before"]]
        check(re.fullmatch(r"8\.0\.\d+", config["redis_version"]) and all(
              s["run_id"] not in servers and s["redis_version"] == config["redis_version"] for s in snapshots),
              "reused Redis or version")
        servers.update(s["run_id"] for s in snapshots)
        enabled = profile != "A"
        observed, probes, slow, common = prior["collect"](path, windows, arms, clocks["anchors"], enabled)
        check(total["committed"] == observed["finish"] == observed["connected"]+observed["reset"]
              == 2*observed["timeline"] and observed["socket"] == total["committed"]*enabled, "coverage")
        expected = {"detail.json", "stock.json", "run.json", "clocks.json", "events.csv", "latency.csv",
                    "bursts.csv", "timeline.csv", "samples.csv"}
        suffixes = [".csv", "-queues.csv"]
        if profile == "C":
            suffixes.append("-watch.csv")
        expected.update(p+suffix for p in probes for suffix in suffixes)
        check({p.name for p in path.iterdir()} == expected, "file inventory")
        if profile == "C":
            independent(path, clocks["anchors"], probes, slow)
        for filename in sorted(expected):
            hashes[f"{name}/{filename}"] = digest(path/filename)
        usage = {arm: prior["resources"](windows[int(warm):], arm) for arm in ARMS}
        if warm:
            seconds = windows[0]["seconds"]
            warmup.update(http=seconds*96, committed=seconds*24, rejected=0, seconds=seconds, bursts=seconds*2)
        group = "outage" if offline else "control"
        startup = "warm" if warm else "cold"
        trial = dict(name=name, number=n, profile=profile, started=run["started"], finished=run["finished"],
                     probes=probes, stalls=slow, common=common, resources=usage, total=total, observed=dict(observed),
                     lateness_ms=dict(**quantiles(delays), peak=max(delays), over_slot=sum(d >= 500 for d in delays)))
        calibrating = name.startswith("k")
        sums = calibration_total if calibrating else totals
        sums.update(total)
        sums.update(observed)
        cases = {}
        for arm in ARMS:
            stages = {phase: bs for (_, phase, a, _), bs in arms.items() if a == arm and phase != "offline"}
            if calibrating:
                batches = [b for bs in stages.values() for b in bs]
                controls[profile, arm].extend(batches)
                cases[arm] = prior["costs"](batches, sum(usage[arm]["ticks"].values()), config["clock_ticks"])
                cases[arm]["tail"] = prior["tail_batches"](stages)
            else:
                windows_by_name = {}
                for phase in (*PHASES, "warm") if warm else PHASES:
                    batches = stages[phase]
                    groups[startup, group, arm, phase].extend(batches)
                    windows_by_name[phase] = dict(tail=concentration(batches),
                                                  job_us=quantiles([r["job_us"] for b in batches for r in b["rows"]]))
                cases[arm] = dict(windows=windows_by_name, **old["compare"](stages["pre12"], stages["post12"], 20))
        if calibrating:
            calibration_runs.append(dict(**trial, cases=cases))
        else:
            trials.append(dict(**trial, startup=startup, group=group, cases=cases))
    combined, effects = combine(trials, groups)
    baseline = calibration(calibration_runs, controls, hardware["clock_ticks"])
    interference = any(d["exceeded"] for item in baseline.values() for d in item["changes"].values())
    bounded = all(r["bounded"] for t in trials for r in t["resources"].values())
    cov = coverage(trials)
    review = prior["review"](smoke, bounded, interference, cov["measured"]["all"]["target"], totals, combined)
    return dict(go=version, candidate=BASE, protocol=PLAN, mode="smoke" if smoke else "full",
                build=build, hardware=hardware, total=dict(totals), warmup=dict(warmup),
                calibration_total=dict(calibration_total), calibration=baseline, interference=interference,
                calibrations=calibration_runs, combined=combined, effects_us=effects, bounded=bounded,
                coverage=cov, trials=trials, sha256=hashes, review=review)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    parser.add_argument("--smoke", action="store_true")
    parser.add_argument("--write", action="store_true")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as work:
        unpack(args.folder/"data", Path(work), m48=True)
        data = report(Path(work), args.smoke)
    target = args.folder/"summary.json"
    raw = json.dumps(data, indent=2, sort_keys=True)+"\n"
    if args.write:
        target.write_text(raw)
    check(raw == target.read_text(), "summary mismatch")
    print("M48", data["go"], data["mode"], data["total"], "verified", data["review"])
