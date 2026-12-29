"""Run the external application with a pinned profile. Reuse the audited M49/M51 wire format."""
import argparse
from collections import defaultdict
from contextlib import nullcontext
from functools import partial
from hashlib import sha256
import json
from pathlib import Path
import re
import runpy
import shutil
import sys
import tempfile

import m51_archive
import m51_report as replay
from m51_study import ROOT, LOADS, STABLE, order, sync_file
import m53_observer as observer

FIXTURE = ROOT/"src/fixtures/m53"
gate = runpy.run_path(str(ROOT/"scripts/m53-check.py"))
BASE, check = gate["BASE"], gate["check"]
previous = runpy.run_path(str(ROOT/"scripts/m51-run.py"))
driver = previous["driver"]
PROTOCOL = sha256((FIXTURE/"protocol.json").read_bytes()).hexdigest()


def sources():
    # Include shared measurement and replay code, not generated results or version-specific paths.
    files = [ROOT/"scripts"/f"m{n}-run.py" for n in (39, 41, 42, 43, 44, 45, 46, 47, 49, 51)]
    files += [ROOT/"scripts"/f"m{n}-report.py" for n in (39, 41, 42, 43, 44, 45, 46, 47, 48, 49)]
    files += [ROOT/"scripts"/name for name in (
        "m41_persistence.py", "m44-schedule.py", "m45-pulse.py", "m45_redis.py", "m46_queues.py",
        "m48_watch.py", "m49_watch.py", "m50_load.py", "m50_study.py", "m51_study.py",
        "m51_observer.py", "m51_report.py", "m53_observer.py", "m53_session.py", "m53-check.py",
        "m53-build.sh")]
    files += [FIXTURE/name for name in ("probe.patch", "probe53.go.tmpl", "protocol.json", "fixture.json")]
    files.append(ROOT/"src/queue/reliable/transition.lua")
    return {p.relative_to(ROOT).as_posix(): sha256(p.read_bytes()).hexdigest() for p in files}


def deployment(paths, smoke):
    a, b = [json.loads(p.read_bytes()) for p in paths]
    expected = json.loads((FIXTURE/"fixture.json").read_bytes())
    check(a == b == dict(expected, go=a["go"], app_sha256=a["app_sha256"]) and
          a["candidate"] == BASE and a["version"] == "v0.1.0-m53.0" and
          re.fullmatch("[a-f0-9]{64}", a["app_sha256"]) and
          a["go"] in (STABLE+("go1.28rc1",) if smoke else STABLE), "deployment")
    return a


def diagnostic_order():
    for mode, name in order(False):
        if name in ("k2", "k4", "k6"):
            yield mode, name


class Client(previous["Client"]):
    def getresponse(self):
        response = super().getresponse()
        self.treatment = response.getheader("X-M53")
        return response


class Trial(previous["Trial"]):
    client = Client

    def __init__(self, *args, scale, **kwargs):
        super().__init__(*args, **kwargs)
        if scale != 1:
            self.schedule = ((i, phase, seconds*scale, workers) for i, phase, seconds, workers in self.schedule)

    def environment(self, arm):
        return dict(super().environment(arm), M53_PROBE_MODE="candidate")

    def capture(self, arm, offline, clients, rows):
        super().capture(arm, offline, clients, rows)
        check(all(c.treatment == (None if offline else "candidate") for c in clients), "wrong probe treatment")


def validate(groups, controls, calibration):
    for mode in LOADS:
        for arm in replay.ARMS:
            actual = gate["evaluate"](groups[mode], controls[mode], arm)
            prior = calibration[mode][arm]
            check(actual["p99_us"] == {p: prior["costs"][p]["job_us"]["p99"] for p in "ABC"}
                  and all(actual[k] == prior[k] for k in ("coverage", "blocked")),
                  f"gate disagreement {mode}/{arm}")


def report(root, smoke, stage="final"):
    return replay.report(root, smoke, stage, study=sys.modules[__name__], reader=observer, validate=validate)


def run_trial(dist, root, smoke, load, name, build, frozen, scale=1):
    check(sources() == frozen and deployment([dist/a/"build.json" for a in replay.ARMS], smoke) == build,
          "source or deployment drift")
    profile, _, schedule, _ = replay.old["layout"](build["go"], name, smoke, scale=scale)
    path = root/load/name
    path.parent.mkdir(exist_ok=True)
    check(not path.exists(), "trial already exists")
    meta = dict(base=BASE, protocol=PROTOCOL, sources=frozen, trial=name, load=load,
                profile=profile, smoke=smoke, windows=[])
    print(build["go"], load, name, profile, sum(t[2] for t in schedule), flush=True)
    with tempfile.TemporaryDirectory(dir="/dev/shm") as tmp:
        try:
            with (observer.watch(tmp) if profile == "C" else nullcontext()) as monitor:
                kind = partial(Trial, meta=meta, monitor=monitor, scale=scale)
                driver["trial"](dist, path, smoke, schedule[0][0], build["go"], kind)
                if monitor:
                    monitor.check()
        finally:
            for filename in ("observer.csv", "lifecycle.csv"):
                if path.is_dir() and (Path(tmp)/filename).is_file():
                    shutil.copyfile(Path(tmp)/filename, path/filename)
    check(frozen == sources(), "collection inputs changed")
    # Keep the M51 envelope so that the same lossless codec verifies both generations.
    (path/"m51.json").write_text(json.dumps(meta, indent=2, sort_keys=True)+"\n")


def collect(dist, root, smoke, step):
    build = deployment([dist/a/"build.json" for a in replay.ARMS], smoke)
    frozen = sources()
    if not smoke:
        disk = driver["paired"]["hardware"]()
        check(disk and disk["queue/logical_block_size"] == disk["queue/physical_block_size"] == "4096",
              "4K storage required")
    scale = 1
    if step in ("calibration", "diagnostic"):
        root.mkdir(parents=True)
        if step == "diagnostic":
            check(not smoke, "diagnostic requires natural load")
            trials = diagnostic_order()
            scale = 4
        else:
            trials = order(smoke)
    else:
        result = report(root, smoke, "screen" if step == "repeat" else "calibration")
        check(build == result["build"] and (smoke or result["eligible"]), "ineligible formal run")
        if step == "repeat":
            check(not smoke and result["repeat"], "unplanned repeat")
        trials = [("quiet", f"r{i}") for i in (range(2, 6) if step == "repeat" else range(2))]
    for mode, name in trials:
        run_trial(dist, root, smoke, mode, name, build, frozen, scale)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("step", choices=("calibration", "pair", "repeat", "diagnostic", "screen", "gate", "pack", "replay"))
    p.add_argument("folder", type=Path)
    p.add_argument("--dist", type=Path)
    p.add_argument("--smoke", action="store_true")
    args = p.parse_args()
    root = args.folder.resolve()
    raw = root/"raw"
    if args.step in ("calibration", "pair", "repeat", "diagnostic"):
        if not args.dist:
            p.error("collection needs --dist")
        collect(args.dist.resolve(), raw, args.smoke, args.step)
        return
    if args.step in ("screen", "gate"):
        result = report(raw, args.smoke, "calibration" if args.step == "gate" else "screen")
    else:
        if args.step == "pack":
            report(raw, args.smoke)
            m51_archive.pack(raw, root/"data")
        result = replay.replay(root, args.smoke, args.step == "pack", analyze=report)
    print("M53", result["go"], result["calibration_total"], result["total"])
    print("eligible", result["eligible"], result["blocked"])
    if args.step == "gate" and result["eligible"]:
        print("M53 pair required")
    if args.step == "screen" and result["repeat"]:
        print("M53 repeat required")


if __name__ == "__main__":
    main()
