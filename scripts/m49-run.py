"""Calibrate first, then keep both observers' application processes alive for six cycles."""
import argparse
from contextlib import contextmanager, nullcontext
from functools import partial
import json
from pathlib import Path
import re
import runpy

import m49_watch

prior = runpy.run_path(str(Path(__file__).with_name("m47-run.py")))
driver, require = prior["previous"], prior["require"]
BASE = "09b2d8b8db6828e401c9d750ca99815506fd19df"


def windows(version, name, smoke, *, initial=False):
    reverse = int(version == "go1.27.0")
    i = int(name[1:])
    calibration = name.startswith("k")
    if calibration:
        start = (300 if initial else 500) + 100*reverse + i
    else:
        start = 100 + 100*reverse + 10*i
    outage = not calibration and (i+i//2+reverse) % 2
    for n in range(start, start+(1 if calibration else 2 if smoke else 6)):
        phases = ("pre12", "offline" if outage else "online", "post4", "post12")
        durations = (270, 8, 60, 270)
        if calibration:
            durations = (24, 8, 8, 24) if initial else (48, 16, 16, 48)
        for phase, seconds in zip(phases, durations, strict=True):
            yield n, phase, 4 if smoke else seconds, 4 if phase == "post4" else 12


class Continuous(prior["Crossover"]):
    def __init__(self, *args, name, version, profile, smoke, initial):
        super().__init__(*args, calibration=name.startswith("k"), enabled=profile != "A", smoke=smoke)
        self.external = profile == "C"
        self.initial = initial
        self.schedule = windows(version, name, smoke, initial=initial)
        self.root = self.output
        self.all_anchors = {}
        self.processes = None

    def plan(self, unused):
        for self.number, phase, seconds, workers in self.schedule:
            if phase == "pre12":
                label = f"c{self.number}"
                self.output = self.root/label
                self.output.mkdir()
                self.anchors = self.all_anchors[label] = {}
            yield self.number, phase, seconds, workers
        self.anchors = self.all_anchors

    @contextmanager
    def watch(self, phase, busy, zero, broker):
        collector = (m49_watch.watch(self.output/(phase+"-watch.csv"), int(busy), initial=self.initial)
                     if self.external and phase != "offline" else nullcontext())
        with collector as self.observer, super().watch(phase, busy, zero, broker):
            yield

    def align(self, start_ns, procs):
        if self.processes is None:
            self.processes = dict(procs)
        require(self.processes == procs and all(p.poll() is None for p in procs.values()), "changed process")
        if self.observer is not None:
            self.observer.align(start_ns)


def run(dist, output, smoke, name, *, initial=False):
    require(not initial or (not smoke and name.startswith("k")), "initial calibration only")
    require(re.fullmatch(r"k[0-2]|r[01]" if smoke else r"k[0-8]|r[0-5]", name), "invalid trial")
    build = json.loads((dist/"detail/build.json").read_bytes())
    version = build["go"]
    require(build["candidate"] == BASE and build["module"] == "github.com/hyperf/hf", "wrong deployment")
    if not smoke:
        disk = driver["paired"]["hardware"]()
        require(version in ("go1.26.12", "go1.27.0") and disk and
                disk["queue/logical_block_size"] == disk["queue/physical_block_size"] == "4096",
                "full run requires a pinned stable toolchain and 4K storage")
    output.mkdir(parents=True, exist_ok=True)
    profile = "ABCBCACAB"[int(name[1:])] if name.startswith("k") else "C"
    number = next(windows(version, name, smoke, initial=initial))[0]
    kind = partial(Continuous, name=name, version=version, profile=profile, smoke=smoke, initial=initial)
    print(version, name, profile, number, flush=True)
    driver["trial"](dist, output/name, smoke, number, version, kind)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("full", "smoke"))
    parser.add_argument("dist", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("trial", nargs="+")
    parser.add_argument("--initial", action="store_true", help="reproduce only the original nine calibrations")
    args = parser.parse_args()
    for name in args.trial:
        run(args.dist.resolve(), args.output.resolve(), args.mode == "smoke", name, initial=args.initial)
