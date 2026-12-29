"""Recompute M51's stopped calibration and expose M53's per-arm decision.

No network or running services. Use a full Git checkout after archival, or
the original local evidence when it is still present in a shallow checkout.
"""
import argparse
from collections import Counter, defaultdict
from hashlib import sha256
from pathlib import Path
import csv
import json
import runpy
import subprocess
import sys
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
BASE = "7357e902725c60623302f331572db853fcec63f7"
ARM_NAMES = ("detail", "stock")
MS = 1_000_000
ORDER = "ABCBCACAB"
# Pinned summary and manifest digests also cover local replay without Git.
HISTORICAL = {
    "go1.26.12": ("3e76698e08aec951c7ab7b18345da7526bc8f4a160afb47252b035556141f030",
                  "ebced74e6c7032ba9368c1f825c623f2b478821e2ab59ff494b5bcd075dad61c"),
    "go1.27.0": ("686ad299c94b07e5843e845abe6184e2e14cdb895a9a83cdfa8d06b1cea657c8",
                 "4cfd07f1dae800c69f95ec8244c9436ae09b0216e1d224b43ff6a0983f295d56"),
}
EXCEEDED_US = {
    ("go1.26.12", "quiet", "stock", "AB"): 32096,
    ("go1.27.0", "quiet", "stock", "BC"): 20762,
    ("go1.27.0", "quiet", "stock", "AC"): 22585,
    ("go1.27.0", "sync", "detail", "AB"): 30897,
}


def check(ok, reason):
    if not ok:
        raise ValueError("M53: "+reason)


def compare(before, after):
    delta = after-before
    return dict(delta=delta, exceeded=delta > 10_000 and 10*delta > before)


def p99(values):
    ordered = sorted(values)
    check(ordered and ordered[0] > 0, "empty or invalid job sample")
    return ordered[(99*len(ordered)-1)//100]


def coverage(trials, arm, slow):
    """Reconcile every slow C call against the raw records, including misses."""
    counts, seen = Counter(), set()
    for trial in trials:
        if trial["profile"] != "C":
            continue
        spread = trial.get("observer", {}).get("max_clock_ns")
        check(type(spread) is int and spread >= 0, "missing observer or invalid clock")
        for call in trial["stalls"]:
            if call["arm"] != arm:
                continue
            key = trial["name"], call["id"]
            check(key not in seen and slow.get(key) == call["finish_ns"], "wrong trial or duplicate slow ID")
            seen.add(key)
            start, end = call["interval"]
            check(start < end, "reversed call")
            # Keep the original whole-trial veto even with per-frame estimates.
            if spread > MS or abs(end-start-call["finish_ns"])+2000 > MS:
                counts["clock"] += 1
                continue
            status = call["quality"]
            check(status in ("clock", "no_frame", "valid", "ambiguous", "missing"), "unknown quality")
            counts[status] += 1
            if status == "valid":
                frames = call["frames"]
                check(frames["n"] > 0 and 0 <= frames["owned"] <= frames["n"], "invalid frame counts")
                if frames["owned"]:
                    counts["owned"] += 1
                    for key in ("tx", "rx"):
                        check(frames[key] >= 0, "invalid queue length")
                        counts[key] += frames[key] > 0
    check(seen == slow.keys(), "missing slow ID")
    n = len(slow)
    return dict(n=n, target=5*counts["valid"] >= 4*n if n else None,
                **{k: counts[k] for k in ("valid", "no_frame", "clock", "owned", "tx", "rx")},
                **{k: counts[k] for k in ("ambiguous", "missing") if counts[k]})


def evaluate(trials, controls, arm):
    """One storage group, one stable Go, one arm. Input follows m51_report.

    The caller verifies provenance, lifecycle, ID bindings, full frame inclusion
    and ledger before this gate. Never pass smoke or extended diagnostic data.
    """
    check(arm in ARM_NAMES and len(trials) == len(ORDER), "arm or trial count")
    mode = trials[0]["load"]
    check(mode in ("quiet", "sync"), "storage group")
    blocked = set()
    for i, trial in enumerate(trials):
        check((trial["load"], trial["name"], trial["profile"]) == (mode, f"k{i}", ORDER[i]),
              "trial order or storage drift")
        check(("sync" in trial) == (mode == "sync"), "missing or unexpected sync data")
        if mode == "sync":
            sync = trial["sync"]
            check(sync["slots"] == 2560 and 0 <= sync["lost"] <= sync["slots"], "wrong sync grid")
            if 100*sync["lost"] > sync["slots"]:
                blocked.add("sync")
        resources = trial["resources"][arm]
        if not resources["bounded"] or resources["growth"] >= 1024:
            blocked.add("resources")
        for key in ("errors", "dropped"):
            if trial["observed"][key]:
                blocked.add(key)
    values, slow = {}, {}
    for profile in "ABC":
        rows = [r for b in controls[profile, arm] for r in b["rows"]]
        check(len(rows) == 3*1408 and len({r["id"] for r in rows}) == len(rows), "incomplete or duplicate records")
        values[profile] = p99(r["job_us"] for r in rows)
        if profile == "C":
            # The three C trials may have different clock vetoes. Keep the
            # original trial with each ID so a move cannot launder coverage.
            names = [t["name"] for t in trials if t["profile"] == "C"]
            slow = {(names[i//1408], r["id"]): r["parts"]["finish"]
                    for i, r in enumerate(rows) if r["parts"]["finish"] > 20*MS}
    changes = {a+b: compare(values[a], values[b]) for a, b in ("AB", "BC", "AC")}
    if any(change["exceeded"] for change in changes.values()):
        blocked.add("p99")
    cov = coverage(trials, arm, slow)
    if cov["target"] is not True:
        blocked.add("no_slow_calls" if not cov["n"] else "coverage")
    order = ("p99", "sync", "resources", "no_slow_calls", "coverage", "errors", "dropped")
    return dict(p99_us=values, changes=changes, coverage=cov, blocked=[k for k in order if k in blocked])


def baseline(tmp, force_git):
    evidence = "plans/m51/evidence"
    scripts = [f"scripts/{name}.py" for name in ("m47_archive", "m49_archive", "m51_archive", "m51_observer")]
    if not force_git and all((ROOT/p).exists() for p in (evidence, *scripts)):
        return ROOT
    archive = tmp/"baseline.zip"
    subprocess.run(["git", "archive", "--format=zip", "-0", "-o", archive, BASE, evidence, *scripts],
                   cwd=ROOT, check=True)
    with zipfile.ZipFile(archive) as source:
        source.extractall(tmp)
    return tmp


def read_trial(path, trial, controls, observer):
    name = trial["name"]
    if trial["profile"] == "C":
        _, _, stats = observer["read"](path)
        check(stats["max_clock_ns"] == trial["observer"]["max_clock_ns"], "clock spread "+name)
    rows = {arm: [] for arm in ARM_NAMES}
    with (path/"latency.csv").open(newline="") as latency, (path/"events.csv").open(newline="") as events:
        for request, event in zip(csv.DictReader(latency), csv.DictReader(events), strict=True):
            mid = f'{request["trial"]}-{request["window"]}-{int(request["tick"]):06d}-{int(request["worker"]):02d}'
            check(event["id"] == mid, "reordered event "+name)
            rows[mid.split("-")[1]].append(dict(id=mid, job_us=int(request["job_us"]),
                                                 parts={"finish": int(event["finish_ns"])}))
    for arm in ARM_NAMES:
        check(len(rows[arm]) == 1408, "trial size "+name)
        controls[trial["profile"], arm].append(dict(rows=rows[arm]))


def replay(root, version, raw):
    evidence = root/"plans/m51/evidence"/version
    files = (evidence/"summary.json", evidence/"data/manifest.json")
    check(tuple(sha256(p.read_bytes()).hexdigest() for p in files) == HISTORICAL[version], "baseline identity")
    result = json.loads(files[0].read_bytes())
    check(result["go"] == version and not result["eligible"] and not result["trials"], "historical decision")
    subprocess.run([sys.executable, "-B", root/"scripts/m51_archive.py", "unpack", evidence/"data", raw], check=True)
    observer = runpy.run_path(str(root/"scripts/m51_observer.py"))
    exceeded = {}
    clocks = {}
    for mode in ("quiet", "sync"):
        trials = result["groups"][mode]
        controls = defaultdict(list)
        for t in trials:
            read_trial(raw/mode/t["name"], t, controls, observer)
            if t["profile"] == "C":
                clocks[mode, t["name"]] = t["observer"]["max_clock_ns"]
        for arm in ARM_NAMES:
            g = evaluate(trials, controls, arm)
            recorded = result["calibration"][mode][arm]
            check(g["p99_us"] == {p: recorded["costs"][p]["job_us"]["p99"] for p in "ABC"}
                  and g["coverage"] == recorded["coverage"] and g["blocked"] == recorded["blocked"],
                  f"{version}/{mode}/{arm} changed")
            expected = 3 if (version, mode, arm) == ("go1.26.12", "sync", "stock") else 0
            c = g["coverage"]
            check(c["n"] == c["clock"] == expected and c["valid"] == 0, "historical slow denominator")
            for key, v in g["changes"].items():
                if v["exceeded"]:
                    exceeded[version, mode, arm, key] = v["delta"]
            print("M51", version, mode, arm, json.dumps(g, sort_keys=True))
    check(len(clocks) == 6 and sum(width > MS for width in clocks.values()) == 4, "historical clock veto")
    if version == "go1.26.12":
        check(clocks["sync", "k4"] == 2_836_168, "slow trial clock")
    print("M51", version, "clock spread ns", clocks)
    return exceeded


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--git", action="store_true", help="force replay from the pinned M51 Git snapshot")
    args = parser.parse_args()
    exceeded = {}
    with tempfile.TemporaryDirectory() as tmp:
        root = baseline(Path(tmp), args.git)
        for version in HISTORICAL:
            with tempfile.TemporaryDirectory() as work:
                exceeded.update(replay(root, version, Path(work)/"raw"))
    check(exceeded == EXCEEDED_US, "historical p99 decision")
    print("M51 reproduced 4 exceeded contrasts, 7 unknown denominators, 0/3 valid, neither Go eligible")


if __name__ == "__main__":
    main()
