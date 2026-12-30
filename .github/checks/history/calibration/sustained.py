"""Measure continuous application behaviour without the per-connection probes.

First restore prepare-calibration.py --build outside the checkout, then build
the isolated applications there with scripts/m53-build.sh. Set PYTHONPATH to
the restored scripts directory. Run smoke only for a short plumbing check.
For sustained measurements use pair, then repeat only if the screen asks for
two independent confirmations. Replay needs neither Docker nor the binaries.
"""
import argparse
from functools import partial
from hashlib import sha256
import json
from pathlib import Path

import m53_session as study

PROTOCOL = sha256(json.dumps({
    "input": study.PROTOCOL, "issue": 61, "profile": "A", "load": "quiet",
    "cycles": 6, "seconds": [270, 8, 60, 270], "workers": [12, 12, 4, 12],
    "first_outage": "go1.27.0", "repeat_order": ["reverse", "original"],
    "joint_thresholds_percent_ms": {"all": 10, "later": 10, "single": 20},
    "max_heap_object_increase_exclusive": 1024,
}, sort_keys=True).encode()).hexdigest()


def require(condition, reason):
    if not condition:
        raise ValueError("sustained: " + reason)


def digest(path):
    return sha256(path.read_bytes()).hexdigest()


def sources():
    return {**study.sources(), "sustained.py": digest(Path(__file__))}


def schedule(version, index, smoke):
    require(0 <= index < (2 if smoke else 6), "unexpected trial")
    name = f"r{index}"
    _, outage, plan, _ = study.replay.old["layout"](version, name, smoke)
    require(list(study.previous["old"]["windows"](version, name, smoke)) == plan,
            "driver and reader disagree")
    return outage, plan


def limit(screen, smoke):
    return 6 if not smoke and screen["safe"] and screen["repeat"] else 2


def deployment(dist, smoke):
    return study.deployment([dist/arm/"build.json" for arm in study.replay.ARMS], smoke)


def collect(dist, folder, smoke, index):
    path = folder/"quiet"/f"r{index}"
    if path.exists():
        raise FileExistsError(path)
    build, frozen = deployment(dist, smoke), sources()
    if not smoke:
        disk = study.driver["paired"]["hardware"]()
        require(disk and disk["queue/logical_block_size"] == disk["queue/physical_block_size"] == "4096",
                "4 KiB storage required")
    outage, plan = schedule(build["go"], index, smoke)
    meta = dict(base=study.BASE, protocol=PROTOCOL, sources=frozen, trial=path.name, load="quiet",
                profile="A", smoke=smoke, windows=[])
    kind = partial(study.Trial, meta=meta, monitor=None, scale=1)
    print(build["go"], path.name, "outage" if outage else "online", sum(s for _, _, s, _ in plan),
          PROTOCOL, frozen["sustained.py"], flush=True)
    path.parent.mkdir(parents=True, exist_ok=True)
    study.driver["trial"](dist, path, smoke, plan[0][0], build["go"], kind)
    require(frozen == sources() and deployment(dist, smoke) == build, "changed inputs")
    with (path/"m51.json").open("x") as out:
        json.dump(meta, out, indent=2, sort_keys=True)
        out.write("\n")


def run(step, folder, smoke, dist=None):
    from sustained_report import report

    summary = folder.parent/"summary.json"
    if step in ("pair", "repeat"):
        if step == "pair":
            folder.mkdir(parents=True)
            start, end = 0, 2
        else:
            require(not smoke, "short checks never repeat")
            prior = report(folder, False, "progress")
            start, end = len(prior["trials"]), limit(prior, False)
            require(start == 2 and end == 6, "unplanned repeat")
            require(prior["build"] == deployment(dist, False), "changed application")
        for index in range(start, end):
            collect(dist, folder, smoke, index)
            result = report(folder, smoke, "progress")
            require(smoke or result["safe"], "resource or observation boundary")
        if end == 2 and limit(result, smoke) == 6:
            print("repeat required", result["checks"], flush=True)
            return
    result = report(folder, smoke)
    encoded = (json.dumps(result, sort_keys=True, indent=2)+"\n").encode()
    if step != "replay":
        with summary.open("xb") as out:
            out.write(encoded)
    require(summary.read_bytes() == encoded, "replay mismatch")
    print(result["go"], result["total"], result["checks"], result["bounded"], digest(summary))


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("step", choices=("pair", "repeat", "replay"))
    p.add_argument("directory", type=Path)
    p.add_argument("--dist", type=Path)
    p.add_argument("--smoke", action="store_true")
    args = p.parse_args()
    if args.step != "replay" and not args.dist:
        p.error("collection requires --dist")
    run(args.step, args.directory.resolve()/"raw", args.smoke, args.dist and args.dist.resolve())


if __name__ == "__main__":
    main()
