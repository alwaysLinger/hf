"""Offline sensitivity analysis of M41 partitioned job latency, using Python 3.10+."""
import argparse
from collections import Counter, defaultdict
import csv
from hashlib import sha256
from itertools import islice
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
OUTPUT = ROOT / "plans/m42/history/results.json"
# M41 commit 9408c9c7b08280c264d7ae1868792359a32c4dd1. Each summary pins latency.csv.
SUMMARIES = {
    "go1.26.12": "4f5cb8e7192c6d9014913b03af6e5f5c173fc798f5c82a27134e08a7afeffbe3",
    "go1.27.0": "b9470962b0c7e06c12f95d311c50c95e6a00d85713f56fd994e7b8ce43534abf",
}
PAIRS, WORKERS = 305, 12
WINDOWS = ("pre12", "post12")


def check(ok, detail):
    if not ok:
        raise ValueError(f"M42 history: {detail}")


def parts(row):
    total = row["job_us"] * 1000
    wait, inbox, commit, ack = (row[k + "_ns"] for k in ("wait", "inbox", "commit", "ack"))
    return dict(total_ns=total, wait_ns=wait, other_inbox_ns=inbox - commit,
                commit_ns=commit, ack_ns=ack, residual_ns=total - wait - inbox - ack)


def describe(ordered, archived):
    # Nearest rank ceil(.99*n) ascending is index n//100 descending, including ties.
    n = len(ordered)
    ticks = defaultdict(list)
    for r in ordered:
        ticks[r["tick"]].append(r)
    check(n == archived["n"] == PAIRS * WORKERS and len(ticks) == PAIRS and
          {t // 2 for t in ticks} == set(range(PAIRS)) and
          all(sorted(r["worker"] for r in rows) == list(range(WORKERS)) for rows in ticks.values()),
          "expected one complete partitioned round per pair")
    maxima = sorted((max(r["job_us"] for r in rows) for rows in ticks.values()), reverse=True)
    tail = ordered[:(n + 99) // 100]
    rank = ordered[n // 100]
    spans = [parts(r) for r in tail]
    totals = {k: sum(p[k] for p in spans) for k in spans[0]}
    check(rank["job_us"] == archived["job_us"]["p99"] and
          dict(n=len(tail), **{k: v for k, v in totals.items() if k != "residual_ns"}) == archived["tail"],
          "p99 or slowest 1% differs from M41")
    return dict(jobs=n, tail_jobs=len(tail), round_max_p99_us=maxima[len(maxima) // 100],
                p99_request=dict(tick=rank["tick"], worker=rank["worker"], **parts(rank)),
                tail_jobs_per_tick=dict(Counter(r["tick"] for r in tail)), tail_sum=totals)


def omit(ordered, width):
    # Each adjacent pair contains a single partitioned round. Delete whole rounds,
    # keeping the other requests in latency order so each scan can stop at p99.
    rank = (PAIRS - width) * WORKERS // 100
    for start in range(PAIRS - width + 1):
        kept = (r["job_us"] for r in ordered if not start <= r["tick"] // 2 < start + width)
        yield next(islice(kept, rank, rank + 1))


def sensitivity(pre, post, width):
    a, b = list(omit(pre, width)), list(omit(post, width))
    diffs = [y - x for x, y in zip(a, b)]
    return dict(positions=len(diffs), rank_from_slowest=(PAIRS - width) * WORKERS // 100 + 1,
                first_block_p99_us=[a[0], b[0]], same_position_us=[min(diffs), max(diffs)],
                negative=sum(d < 0 for d in diffs), positive=sum(d > 0 for d in diffs),
                independent_positions_us=[min(b) - max(a), max(b) - min(a)])


def analyze(version, digest):
    folder = ROOT / "plans/m41/evidence" / version
    raw = (folder / "summary.json").read_bytes()
    check(sha256(raw).hexdigest() == digest, f"{version} summary changed")
    summary = json.loads(raw)
    path = folder / "latency.csv"
    check(sha256(path.read_bytes()).hexdigest() == summary["sha256"]["latency.csv"],
          f"{version} latency.csv changed")
    cells = defaultdict(list)
    with path.open(encoding="utf-8", newline="") as f:
        for row in csv.DictReader(f):
            if row["mode"] == "partitioned" and row["window"] in WINDOWS:
                check(row["job_code"] == "200", "unexpected job status")
                cells[row["trial"], row["window"]].append({
                    k: int(row[k]) for k in ("tick", "worker", "job_us", "wait_ns", "inbox_ns", "commit_ns", "ack_ns")
                })
    result = {}
    for trial in ("outage", "control"):
        pre, post = [sorted(cells[trial, w], key=lambda r: -r["job_us"]) for w in WINDOWS]
        before, after = [describe(rows, summary[trial]["windows"][w]["partitioned"])
                         for w, rows in zip(WINDOWS, (pre, post))]
        result[trial] = dict(
            pre12=before, post12=after,
            p99_delta_us=(after["p99_request"]["total_ns"] - before["p99_request"]["total_ns"]) // 1000,
            tail_mean_delta_ns={k: round((v - before["tail_sum"][k]) / after["tail_jobs"])
                                for k, v in after["tail_sum"].items()},
            drop_pairs={w: sensitivity(pre, post, w) for w in (1, 30)},
        )
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true", help="regenerate results.json")
    args = parser.parse_args()
    results = {version: analyze(version, digest) for version, digest in SUMMARIES.items()}
    data = (json.dumps(results, indent=2, sort_keys=True) + "\n").encode()
    if args.write:
        OUTPUT.parent.mkdir(parents=True, exist_ok=True)
        OUTPUT.write_bytes(data)
    else:
        check(OUTPUT.read_bytes() == data, "results.json differs from recomputation")
    for version, trials in results.items():
        for trial, result in trials.items():
            print(f"M41 {version} {trial} partitioned job p99 change {result['p99_delta_us']:+d} us")


if __name__ == "__main__":
    main()
