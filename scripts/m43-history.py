"""Recompute the M42 recovery tail on the original default SQL pool, offline."""
import argparse
from collections import Counter, defaultdict
import csv
from hashlib import sha256
from itertools import islice
import json
from pathlib import Path
from statistics import median

ROOT = Path(__file__).resolve().parents[1]
OUTPUT = ROOT / "plans/m43/history/results.json"
# M42 2b3e2cd19e3fcaab91660e4b943ebb491d72ea48. Each summary pins the build, run and CSV.
SOURCES = {
    "go1.26.12": {
        "baseline": "320785d6278ac6d2b68e6cd03ac53dad2ff140a8258f25500ede9b374cafe863",
        "evidence": "e80e51d846e0c1d43e4ef598291ddd98aeb1dc2f2dcb38d3839d3ea0ac73fb1b",
    },
    "go1.27.0": {
        "baseline": "aff3e8a39d84e27b92b1e6dabcb4483de09675ba78546e7870ed35ad67af780a",
        "evidence": "86a04acd60cd137e9273bf0f74e2ab23aa4e45eb0a97b4b7c85a8861ade4a8d9",
    },
}
PHASES = ("pre12", "post12")


def check(value, detail):
    if not value:
        raise ValueError("M43 history: " + detail)


def p99(values):
    # Ascending rank ceil(99*n/100) corresponds to descending index floor(n/100).
    values = sorted(values, reverse=True)
    return values[len(values) // 100]


def load(go, stage, digest):
    root = ROOT / "plans/m42" / stage / go
    raw = (root / "summary.json").read_bytes()
    check(sha256(raw).hexdigest() == digest, f"changed summary in {root}")
    summary = json.loads(raw)
    check(summary["go"] == go and summary["mode"] == "full" and
          summary["sha256"] == {k: sha256((root / k).read_bytes()).hexdigest()
                                for k in ("build.json", "run.json", "latency.csv")}, f"changed source in {root}")
    run = json.loads((root / "run.json").read_bytes())
    rows = defaultdict(list)
    with (root / "latency.csv").open(newline="") as f:
        for r in csv.DictReader(f):
            if r["window"] not in PHASES or not r["mode"].startswith("16/0/"):
                continue
            check(r["job_code"] == "200", "unsuccessful job")
            wait, inbox, commit, ack = (int(r[k + "_ns"]) for k in ("wait", "inbox", "commit", "ack"))
            total = int(r["job_us"]) * 1000
            parts = dict(total=total, wait=wait, inbox_other=inbox - commit, commit=commit,
                         ack=ack, residual=total - wait - inbox - ack)
            check(min(parts.values()) >= 0, "overlapping spans")
            key = r["trial"], int(r["tick"]), int(r["worker"])
            rows[r["window"], key[0]].append((key, parts))
    windows, context = {}, {}
    for w, archived in zip(run["windows"], summary["windows"], strict=True):
        phase, cycle = w["window"], f'c{w["cycle"]}'
        if phase not in PHASES:
            continue
        cell = rows[phase, cycle]
        latency = p99(s["total"] for _, s in cell) // 1000
        check(len(cell) == archived["arms"]["0"]["n"] == 1080 and
              latency == archived["arms"]["0"]["job_us"]["p99"], "unexpected cycle")
        windows[phase, cycle] = w
        context.setdefault(cycle, {"condition": archived["condition"]})[phase] = latency
    for condition in ("outage", "control"):
        context[condition] = {}
        for phase in PHASES:
            merged = [s["total"] for (window, c), group in rows.items()
                      if window == phase and context[c]["condition"] == condition for _, s in group]
            latency = p99(merged) // 1000
            check(len(merged) == 2160 and latency == summary["combined"][f"{condition}/{phase}"]["0"]["job_us"]["p99"],
                  "unexpected pooled p99")
            context[condition][phase] = latency
    return rows, windows, context


def resources(windows, phase, cycles, counts):
    """Join by scheduled tick, between the samples taken before adjacent bursts."""
    blocks = []
    for c in cycles:
        w = windows[phase, c]
        samples = w["samples"]
        check([s["tick"] for s in samples] == list(range(0, 361, 20)), "missing cgroup samples")
        for a, b in zip(samples, samples[1:]):
            start = a["tick"]
            n = sum(counts[c, tick] for tick in range(start, b["tick"]))
            cpu = {k: b["cgroup"][k] - a["cgroup"][k] for k in ("usage_usec", "nr_throttled", "wbytes")}
            pool = {k: b["pools"]["0"][k] - a["pools"]["0"][k] for k in ("WaitCount", "MaxIdleClosed")}
            blocks.append(dict(cycle=c, tick=start, tail=n, **cpu, **pool))
    return dict(blocks=len(blocks), median_usage_usec=median(b["usage_usec"] for b in blocks),
                waits=sum(b["WaitCount"] for b in blocks), idle_closed=sum(b["MaxIdleClosed"] for b in blocks),
                throttles=sum(b["nr_throttled"] for b in blocks),
                top_two_cpu_blocks=[[b["cycle"], b["tick"]] for b in
                                    sorted(blocks, key=lambda b: -b["usage_usec"])[:2]],
                tail_blocks=[b for b in blocks if b["tail"]])


def describe(ordered, windows, phase, cycles):
    rank = len(ordered) // 100
    key, spans = ordered[rank]
    tail = ordered[:rank + 1]
    counts = Counter(k[:2] for k, _ in tail)
    # Removing durations is a numerical sensitivity test. Always re-rank the whole cell.
    without = {name: p99(s["total"] - sum(s[k] for k in fields) for _, s in ordered)
               for name, fields in (("wait", ["wait"]), ("commit", ["commit"]),
                                    ("inbox", ["inbox_other", "commit"]), ("ack", ["ack"]))}
    return dict(phase=phase, rank_key=key, rank_ns=spans, p99_without_ns=without,
                tail_mean_ns={k: round(sum(s[k] for _, s in tail) / len(tail)) for k in spans},
                tail_bursts=[[c, t, n] for (c, t), n in counts.most_common()],
                resources=resources(windows, phase, cycles, counts))


def drop_minute(left, right, cycles):
    # Each aligned four-second block contains exactly one default-pool burst.
    rank = (len(left) - 15 * 12) // 100
    changes = []
    for cycle in cycles:
        for start in range(90 - 15 + 1):
            def kept(rows):
                values = (s["total"] for (c, tick, _), s in rows
                          if not (c == cycle and start <= tick // 4 < start + 15))
                return next(islice(values, rank, None))

            changes.append((kept(right) - kept(left)) // 1000)
    return dict(positions=len(changes), positive=sum(x > 0 for x in changes),
                min_us=min(changes), max_us=max(changes))


def compare(cycles, source_a, phase_a, source_b, phase_b):
    def cell(source, phase):
        return [r for c in cycles for r in source[0][phase, c]]

    a, b = cell(source_a, phase_a), cell(source_b, phase_b)
    check([k for k, _ in a] == [k for k, _ in b] and
          Counter((c, t // 4, worker) for (c, t, worker), _ in a) ==
          Counter((c, block, worker) for c in cycles for block in range(90) for worker in range(12)),
          "unaligned bursts")
    diffs = [(y["total"] - x["total"]) // 1000 for (_, x), (_, y) in zip(a, b)]
    for group in (a, b):
        group.sort(key=lambda r: -r[1]["total"])
    rank = len(a) // 100
    return dict(n=len(a), slower=sum(d > 0 for d in diffs), median_paired_us=median(diffs),
                p99_delta_us=(b[rank][1]["total"] - a[rank][1]["total"]) // 1000,
                before=describe(a, source_a[1], phase_a, cycles), after=describe(b, source_b[1], phase_b, cycles),
                drop_minute=drop_minute(a, b, cycles))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true", help="regenerate results.json")
    args = parser.parse_args()
    sources = {(go, stage): load(go, stage, digest)
               for go, stages in SOURCES.items() for stage, digest in stages.items()}
    old, new = (sources["go1.26.12", stage] for stage in ("baseline", "evidence"))
    fixed = sources["go1.27.0", "evidence"]
    cases = {"go1.26.12_upgrade": compare(["c0", "c3"], old, "post12", new, "post12"),
             "go1.27.0_c1": compare(["c1"], fixed, "pre12", fixed, "post12"),
             "go1.27.0_c2": compare(["c2"], fixed, "pre12", fixed, "post12")}
    context = {go: {stage: sources[go, stage][2] for stage in stages} for go, stages in SOURCES.items()}
    data = (json.dumps(dict(p99_us=context, cases=cases), indent=2, sort_keys=True) + "\n").encode()
    if args.write:
        OUTPUT.parent.mkdir(parents=True, exist_ok=True)
        OUTPUT.write_bytes(data)
    check(OUTPUT.read_bytes() == data, "results.json differs from recomputation")
    for name, case in cases.items():
        print(f'M43 history: M42 {name} p99 change {case["p99_delta_us"]:+d} us, {case["n"]} pairs')


if __name__ == "__main__":
    main()
