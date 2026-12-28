"""Cold/warmed pairs with a separate socket queue observer. See plans/m48/protocol.md."""
import argparse
from contextlib import contextmanager, nullcontext
from functools import partial
import json
from pathlib import Path
import runpy

import m48_watch

previous = runpy.run_path(str(Path(__file__).with_name("m47-run.py")))
driver = previous["previous"]
require = previous["require"]
BASE = "9145c0dbd9424ee285bd251b8c8c71e1839eff68"


class Startup(previous["Crossover"]):
    def __init__(self, *args, profile, warm, **kwargs):
        super().__init__(*args, enabled=profile != "A", **kwargs)
        self.external = profile == "C"
        self.warm = warm

    def plan(self, phases):
        if self.warm:
            yield self.number, "warm", 4 if self.smoke else 180, 12
        for cycle, phase, seconds, workers in super().plan(phases):
            if self.calibration and not self.smoke and phase in ("pre12", "post12"):
                seconds = 24
            yield cycle, phase, seconds, workers

    @contextmanager
    def watch(self, phase, busy, zero, broker):
        observer = (m48_watch.watch(self.output/(phase+"-watch.csv"), int(busy))
                    if self.external and phase != "offline" else nullcontext())
        with observer, super().watch(phase, busy, zero, broker):
            yield


def schedule(version, smoke):
    reverse = version == "go1.27.0"
    for i, profile in enumerate("ABC" if smoke else "ABCBCACAB"):
        yield f"k{i}", int(not reverse), profile, False
    for pair in range(2 if smoke else 6):
        for offset in range(2):
            warm = bool((pair+offset+reverse) % 2)
            yield f"r{2*pair+offset}", pair, "C", warm


def run(dist, output, smoke):
    build = json.loads((dist/"detail/build.json").read_bytes())
    version = build["go"]
    require(build["candidate"] == BASE and build["module"] == "github.com/hyperf/hf", "wrong deployment")
    if not smoke:
        disk = driver["paired"]["hardware"]()
        require(version in ("go1.26.12", "go1.27.0") and disk and
                disk["queue/logical_block_size"] == disk["queue/physical_block_size"] == "4096",
                "full run requires a pinned stable toolchain and 4K storage")
    output.mkdir(parents=True)
    for name, cycle, profile, warm in schedule(version, smoke):
        print(version, name, profile, "warm" if warm else "cold", flush=True)
        kind = partial(Startup, profile=profile, warm=warm, calibration=name.startswith("k"), smoke=smoke)
        driver["trial"](dist, output/name, smoke, cycle, version, kind)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("full", "smoke"))
    parser.add_argument("dist", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    run(args.dist.resolve(), args.output.resolve(), args.mode == "smoke")
