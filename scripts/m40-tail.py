"""Compare matched M39 and M40 job windows, retaining all observations."""
import argparse
from collections import defaultdict
import csv
from datetime import datetime, timedelta
from io import StringIO
import json
from pathlib import Path

PLANS = Path(__file__).resolve().parents[1] / "plans"
STABLE = ("go1.26.12", "go1.27.0")
PHASES = ("base4", "restart4", "recover4", "base12", "restart12", "recover12")


def read(path):
    start = datetime.fromisoformat(json.loads((path / "run.json").read_text())["started_utc"])
    rounds = {name: defaultdict(list) for name in PHASES}
    with (path / "latency.csv").open(newline="") as f:
        for r in csv.DictReader(f):
            name = r["phase"]
            if name in rounds:
                if r["job_code"] != "200":
                    raise ValueError(f"{path}/{name}: non-successful online job")
                rounds[name][int(r["tick"])].append((int(r["start_ms"]), int(r["job_us"])))
    values, slow = {}, {}
    for name, ticks in rounds.items():
        workers = 12 if name.endswith("12") else 4
        if set(ticks) != set(range(610)) or any(len(t) != workers for t in ticks.values()):
            raise ValueError(f"{path}/{name}: incomplete window")
        values[name] = [v for i in range(610) for _, v in ticks[i]]
        # Use the earliest actual worker start of each round. Tick numbers
        # alone cannot align M39's independently started processes.
        slow[name] = [start + timedelta(milliseconds=min(t for t, _ in tick))
                      for tick in ticks.values() if any(v > 400000 for _, v in tick)]
    return values, slow


def rank(data, p=99):
    return sorted(data)[(len(data) * p - 1) // 100]


def compare(stage, versions):
    folder = PLANS / ("m40" if stage == "control" else stage) / "evidence"
    suffix = "-control" if stage == "control" else ""
    runs = {v: read(folder / (v + suffix)) for v in versions}
    for version, (values, slow) in runs.items():
        for name in PHASES:
            workers = 12 if name.endswith("12") else 4
            data = values[name]
            base = values[f"base{workers}"]
            restart = values[f"restart{workers}"]
            p99 = rank(data)
            # Sensitivity, not a confidence interval. Omit the same contiguous
            # 61 ticks from both windows, keeping all workers in a tick together.
            block = 61 * workers
            deltas = [rank(data[:i] + data[i+block:]) - rank(base[:i] + base[i+block:])
                      for i in range(0, len(data), block)]
            row = dict(stage=stage, go=version, phase=name, requests=len(data),
                       p50_us=rank(data, 50), p95_us=rank(data, 95), p99_us=p99,
                       minus_base_us=p99-rank(base), minus_restart_us=p99-rank(restart),
                       omit_block_min_us=min(deltas), omit_block_max_us=max(deltas),
                       first_60s_p99_us=rank(data[:60*workers]), last_60s_p99_us=rank(data[-60*workers:]),
                       over_400ms=sum(v > 400000 for v in data), slow_ticks=len(slow[name]))
            for peer in (*STABLE, "go1.28rc1"):
                overlap = ""
                if stage == "m39" and peer != version:
                    other = runs[peer][1][name]
                    overlap = sum(any(abs(a-b) < timedelta(milliseconds=500) for b in other)
                                  for a in slow[name])
                row["also_slow_" + peer] = overlap
            yield row


def render():
    rows = [*compare("m39", (*STABLE, "go1.28rc1")), *compare("m40", STABLE),
            *compare("control", ("go1.27.0",))]
    buf = StringIO()
    out = csv.DictWriter(buf, fieldnames=list(rows[0]), lineterminator="\n")
    out.writeheader()
    out.writerows(rows)
    return buf.getvalue().encode()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true", help="rebuild the comparison from the raw rows")
    args = parser.parse_args()
    target = PLANS / "m40/job-tail.csv"
    expected = render()
    if args.write:
        target.write_bytes(expected)
    elif target.read_bytes() != expected:
        raise SystemExit("M40: job-tail.csv differs from raw rounds")
    print("M40: 36 matched job windows verified")
