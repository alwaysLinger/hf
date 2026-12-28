"""Replay the M46 isolated SQL connection and Redis transport measurements."""
import argparse
from collections import Counter, defaultdict
import csv
from datetime import datetime
import json
from pathlib import Path
import re
import runpy

import m46_queues as queues

ROOT = Path(__file__).resolve().parents[1]
old = runpy.run_path(str(ROOT/"scripts/m45-report.py"))
paired = old["paired"]
load, digest, quantiles, MS = (old[k] for k in ("load", "digest", "quantiles", "MS"))
BASE = "64343d42ab6d39fda28ddfbb2ad718ade1e48906"
PLAN = "d27c9cb75cd1c669e6951e0843e466425c3e8895ff7ab773729a6987a43cbfa0"
LIMITS = {"stock": 2, "keep": 12}
ARMS = tuple(LIMITS)
STAGES = ("tcp", "greeting", "auth", "session", "driver")
COLUMNS = old["COLUMNS"] + ["connect_count", "tcp_ns", "greeting_ns", "auth_ns",
                            "session_ns", "session_writes", "driver_ns"]


def check(ok, message):
    if not ok:
        raise ValueError("M46: "+message)


def deployment(path, smoke):
    stock, keep = [load(path/(arm+".json")) for arm in ARMS]
    ref = load(ROOT/"plans/m45/evidence/go1.26.12/r0/plain.json")
    versions = (*paired["STABLE"], "go1.28rc1") if smoke else paired["STABLE"]
    check(stock == keep and stock["go"] in versions and stock["candidate"] == BASE
          and stock["version"] == "v0.1.0-m46.0" and re.fullmatch("[0-9a-f]{64}", stock["app_sha256"])
          and all(stock[k] == ref[k] for k in ("module", "redis", "config_sha256")), "deployment")
    sources = dict(ref["sources"])
    sources.update({"entry.go.tmpl": "11087e6cb90c9ff05fba3d853633419201da9f05095a5bcddb60003d27f30947",
                    "measure.go.tmpl": "200ed8e41a7dabf2ce74c69eb3865b410ee9f2f2a3974b1e3528ec60d8413184"})
    for name in ("connect.go.tmpl", "connect.patch"):
        sources[name] = digest(ROOT/"src/fixtures/m46"/name)
    check(stock["sources"] == sources, "instrumented sources")
    return stock


def ordering(version, n, tick):
    first = (n+tick+int(version == "go1.27.0")) % 2
    return [(ARMS[first], 0), (ARMS[1-first], 0)]


def connection(row, event):
    parts = {k: event[k+"_ns"] for k in STAGES}
    count = event["connect_count"]
    check(count in (0, 1) and count == int(event["connect_ns"] > 0)
          and count + int(event["reset_ns"] > 0) == 1, "open or reset")
    check(parts["session"] == event["session_writes"] == 0, "unexpected initialization SQL")
    check(sum(parts.values()) == event["connect_ns"] and
          all((v > 0) == bool(count) for k, v in parts.items() if k != "session"), "connection split")
    row["parts"].update(parts)
    return count


def collect(path, windows, arms, anchors):
    phases = [w["window"] for w in windows if w["window"] != "offline"]
    check(list(anchors) == phases, "online clock inventory")
    counts, metrics, traces = Counter(), {}, {}
    with (path/"events.csv").open(newline="") as stream:
        reader = csv.reader(stream, strict=True)
        check(next(reader, None) == ["id", *COLUMNS], "event columns")
        for w in windows:
            n, phase = w["cycle"], w["window"]
            if phase == "offline":
                continue
            stamps = anchors[phase]
            origins, series, stats = old["probes"](path/(phase+".csv"), w, stamps)
            traces[phase], q = queues.read(path/(phase+"-queues.csv"), stamps[0][1], stamps[1][1])
            # A completely missing trace or slow sampler cannot establish coverage.
            check(all(s["n"] >= w["seconds"]*10 for s in stats.values()) and q["inside"] >= w["seconds"]*4,
                  "insufficient sampling")
            metrics[phase] = dict(pulses=stats, queues=q, clock_width_ns=origins[1]-origins[0],
                                  signed_residuals={}, drift={})
            groups = [(b, a) for a in ARMS for b in arms[n, phase, a, 0]]
            for burst, arm in sorted(groups, key=lambda x: (x[0]["tick"], x[0]["position"])):
                for i, row in enumerate(burst["rows"]):
                    mid = f"c{n}-{arm}-0-{phase}-{burst['tick']:06d}-{i:02d}"
                    row["id"] = mid
                    event = old["read_record"](reader, COLUMNS, mid)
                    old["observe"](row, event, burst, origins, series)
                    counts["connected"] += connection(row, event)
                    counts["reset"] += int(event["reset_ns"] > 0)
                    counts["finish"] += 1
                    if row["uncertain"]:
                        metrics[phase]["signed_residuals"][mid] = row["parts"]["remainder"]
                    if abs(row["skew"])+2000 > MS:
                        metrics[phase]["drift"][mid] = row["skew"]
        check(next(reader, None) is None, "extra events")

    slow, common = old["stalls"](arms)
    for call in slow:
        trace = traces[call["phase"]]
        start, end = call["interval"]
        aligned = abs(end-start-call["finish_ns"])+2000 <= MS
        call["queues"] = queues.overlap(trace if aligned else [], start, end)
        # Restrict positive evidence to observations wholly inside the
        # conservative lower bound of the relevant side of execution.
        side = call["largest"]
        call["contained"] = None
        if side in ("before", "after"):
            length = call["bounds"][side][0]
            a, b = (start, start+length) if side == "before" else (end-length, end)
            inside = [r for r in trace if a <= r[0] and r[1] <= b]
            call["contained"] = queues.overlap(inside, a, b)
    return counts, metrics, slow, common


def window(batches):
    stats = old["window"](batches)
    parts = [r["parts"] for b in batches for r in b["rows"]]
    dials = [p for p in parts if p["connect"]]
    stats["connected"] = len(dials)
    stats["dial_mean_ns"] = old["means"]([{k: p[k] for k in ("connect", *STAGES)} for p in dials]) if dials else None
    stats["dial_p99_ns"] = quantiles([p["connect"] for p in dials])["p99"] if dials else None
    stats["without_ns"] = quantiles([p["job"]-p["connect"] for p in parts])
    stats["idle_closed"] = sum(b["idle_closed"] for b in batches)
    return stats


def resources(windows, arm):
    stats = old["resources"](windows, arm)
    pools = [s["pools"]["0"] for w in windows for s in w["samples"] if s["arm"] == arm]
    closed = pools[-1]["MaxIdleClosed"]-pools[0]["MaxIdleClosed"]
    # The DB request also uses this pool. Its opens are not job opens.
    stats.update(idle_peak=max(p["Idle"] for p in pools), idle_final=pools[-1]["Idle"],
                 closed=closed, net_added=pools[-1]["Idle"]-pools[0]["Idle"])
    check(all(p["MaxLifetimeClosed"] == p["MaxIdleTimeClosed"] == 0 for p in pools), "unexpected expiry")
    check((arm == "stock" and closed > 0) or (arm == "keep" and closed == 0 and stats["idle_peak"] > 2),
          "idle policy witness")
    return stats


def pooled(batches):
    rows = [r for b in batches for r in b["rows"]]
    return dict(n=len(rows), connected=sum(r["connect"] > 0 for r in rows),
                job_us=quantiles([r["job_us"] for r in rows]),
                without_ns=quantiles([r["job_us"]*1000-r["connect"] for r in rows]))


def combine(trials, groups):
    result = []
    for group in ("outage", "control"):
        for arm in ARMS:
            pair = [groups[group, arm, phase] for phase in ("pre12", "post12")]
            alerts = [t["number"] for t in trials if t["group"] == group and t["cases"][arm]["exceeded"]]
            result.append(dict(group=group, arm=arm, alerts=alerts, repeated=len(alerts) >= 2,
                               pre=pooled(pair[0]), post=pooled(pair[1]), **old["compare"](*pair, 10)))
    return result


def report(folder, smoke):
    check(digest(ROOT/"plans/m46/protocol.md") == PLAN, "protocol changed")
    size = 2 if smoke else 6
    check({p.name for p in folder.iterdir() if p.name != "summary.json"} ==
          {f"r{i}" for i in range(size)}, "trial inventory")
    build = deployment(folder/"r0", smoke)
    v = build["go"]
    phases = list(paired["plan"](v, smoke))
    trials, hashes, processes = [], {}, set()
    groups, totals = defaultdict(list), Counter()
    hardware, previous = None, None
    for n in range(size):
        path = folder/f"r{n}"
        check(deployment(path, smoke) == build, "different binaries")
        run, clocks = load(path/"run.json"), load(path/"clocks.json")
        check(clocks["reference"] == n and clocks["idle_image"] == run["images"][1], "control")
        config = {k: run[k] for k in ("disk", "limits", "images", "mysql", "clock_ticks", "platform", "gomaxprocs")}
        config["redis_version"] = run["windows"][0]["before"]["redis_version"]
        check(not hardware or config == hardware, "hardware or service drift")
        hardware = config
        start, end = [datetime.fromisoformat(run[k]) for k in ("started", "finished")]
        check(start < end and (previous is None or previous < start), "overlapping trials")
        previous = end
        plan = phases[4*n:4*n+4]
        offline = plan[1][1] == "offline"
        counts = ((1280, 320-96*offline, 192*offline, 16, 32) if smoke else
                  (54528, 13632-192*offline, 384*offline, 608, 1216))
        windows, arms, total, _, delays = paired["read_run"](path, smoke, v, ARMS, plan, ordering, counts,
                                                           idle_limits=LIMITS)
        servers = [w["before"] for w in windows if w["before"]]
        check(re.fullmatch(r"8\.0\.\d+", config["redis_version"]) and all(
              s["run_id"] not in processes and s["redis_version"] == config["redis_version"] for s in servers),
              "reused Redis or version")
        processes.update(s["run_id"] for s in servers)
        observed, probes, slow, common = collect(path, windows, arms, clocks["anchors"])
        check(total["committed"] == observed["finish"] == observed["connected"]+observed["reset"], "coverage")
        totals.update(total)
        totals.update(observed)
        group = "outage" if offline else "control"
        cases, usage = {}, {}
        for arm in ARMS:
            stages = {phase: bs for (_, phase, a, _), bs in arms.items() if a == arm and phase != "offline"}
            cases[arm] = dict(windows={k: window(bs) for k, bs in stages.items()},
                              **old["compare"](stages["pre12"], stages["post12"], 20))
            usage[arm] = resources(windows, arm)
            for phase in ("pre12", "post12"):
                for b in stages[phase]:
                    rows = [dict(job_us=r["job_us"], connect=r["parts"]["connect"]) for r in b["rows"]]
                    groups[group, arm, phase].append(dict(position=b["position"], rows=rows))
        trials.append(dict(number=n, group=group, started=run["started"], finished=run["finished"],
                           cases=cases, probes=probes, stalls=slow, common=common, resources=usage,
                           total=total, observed=dict(observed), lateness_ms=dict(**quantiles(delays),
                           peak=max(delays), over_slot=sum(x >= 500 for x in delays))))
        expected = {"stock.json", "keep.json", "run.json", "clocks.json", "events.csv", "latency.csv", "bursts.csv"}
        expected.update(phase+suffix for phase in probes for suffix in (".csv", "-queues.csv"))
        check({p.name for p in path.iterdir()} == expected, "file inventory")
        for name in sorted(expected):
            hashes[f"r{n}/{name}"] = digest(path/name)
    combined = combine(trials, groups)
    bounded = all(r["bounded"] for t in trials for r in t["resources"].values())
    hold = not bounded or any(c["group"] == "outage" and (c["exceeded"] or c["alerts"]) for c in combined)
    return dict(go=v, candidate=BASE, protocol=PLAN, mode="smoke" if smoke else "full", total=dict(totals),
                hardware=hardware, combined=combined, bounded=bounded, trials=trials, sha256=hashes,
                review="smoke only" if smoke else "hold" if hold else "within protocol")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    parser.add_argument("--smoke", action="store_true")
    parser.add_argument("--write", action="store_true")
    args = parser.parse_args()
    data = report(args.folder, args.smoke)
    target = args.folder/"summary.json"
    raw = json.dumps(data, indent=2)+"\n"
    if args.write:
        target.write_text(raw)
    check(raw == target.read_text(), "summary mismatch")
    print("M46", data["go"], data["mode"], data["total"], "verified", data["review"])
