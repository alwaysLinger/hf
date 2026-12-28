"""Pack or unpack one M49 toolchain's raw trial directories.

Each trial has a core volume, three independent CSV volumes and one volume
per cycle. The core's clock records bind sibling volumes to the same run.
Only known metric files are accepted, with the M48 column and frame limits.
"""
import argparse
from hashlib import sha256
import json
from pathlib import Path
import re

import m47_archive as codec
from m47_archive import check

TRIAL = r"k[0-8]|r[0-5]"
MAX_TRIALS = 15
MAX_CYCLES = 6
VOLUME_LIMIT = 49 << 20
RUN_LIMIT = 4 << 20
CORE = set(codec.KEYS) | {"samples.csv", "bursts.csv"}
METRICS = {part: {part + ".csv"} for part in ("events", "latency", "timeline")}
ROOT = CORE.union(*METRICS.values())
CELL = re.compile(codec.CELL.pattern.replace(rb"c[0-9]+", rb"c[0-9]{3}"))
VOLUME = re.compile(rf"({TRIAL})-(core|{'|'.join(METRICS)}|c[0-9]{{3}}){re.escape(codec.SUFFIX)}")


class Layout(codec.Layout):
    run_limit = RUN_LIMIT

    def __init__(self, trial, part="core", names=CORE, clock_id=""):
        super().__init__(m48=True)
        self.version = f"M49/1/{trial}/{part}/{clock_id}"
        self.files = names
        self.cell = CELL
        self.volume = VOLUME_LIMIT


def members(folder, expected):
    check(folder.is_dir() and not folder.is_symlink(), "invalid trial or cycle directory")
    actual = {p.name for p in codec.children(folder, len(expected))}
    check(actual == expected, "missing or unexpected entries in " + folder.name)


def cycles(trial):
    run = codec.read(trial / "run.json", RUN_LIMIT)
    clocks = codec.read(trial / "clocks.json", 1 << 20)
    codec.validate("run.json", run, run_limit=RUN_LIMIT)
    codec.validate("clocks.json", clocks)
    mode = json.loads(run).get("mode")
    check(mode in ("smoke", "full"), "unknown run mode")
    calibration = trial.name.startswith("k")
    count = 1 if calibration else 2 if mode == "smoke" else MAX_CYCLES
    clock = json.loads(clocks)
    first, anchors = clock.get("reference"), clock.get("anchors")
    check(type(first) is int and 100 <= first <= 1000-count, "invalid cycle reference")
    expected = [f"c{i}" for i in range(first, first+count)]
    check(isinstance(anchors, dict) and anchors.keys() == set(expected)
          and all(isinstance(p, dict) for p in anchors.values()), "invalid cycle set")
    suffixes = [".csv", "-queues.csv"]
    if not calibration or trial.name in ("k2", "k4", "k6"):
        suffixes.append("-watch.csv")
    phases = set(codec.PHASES)
    if not calibration and "online" not in anchors[expected[0]]:
        phases.remove("online")
    check(all(p.keys() == phases for p in anchors.values()), "invalid phase set")
    names = {phase + suffix for phase in phases for suffix in suffixes}
    return dict.fromkeys(expected, names), sha256(clocks).hexdigest()


def pack(source: Path, dest: Path):
    with codec.staging(source, dest) as (source, stage):
        for trial in codec.children(source, MAX_TRIALS):
            check(re.fullmatch(TRIAL, trial.name) and trial.is_dir() and not trial.is_symlink(),
                  "invalid trial directory")
            groups, clock_id = cycles(trial)
            members(trial, ROOT | groups.keys())
            for part, names in groups.items():
                members(trial / part, names)
            prefix = trial.name + "-"
            codec.encode(trial, stage / (prefix + "core" + codec.SUFFIX), Layout(trial.name), selected=True)
            for part, names in (METRICS | groups).items():
                folder = trial / part if part in groups else trial
                layout = Layout(trial.name, part, names, clock_id)
                codec.encode(folder, stage / (prefix + part + codec.SUFFIX), layout, selected=True)


def unpack(source: Path, dest: Path):
    with codec.staging(source, dest) as (source, stage):
        volumes = {}
        for path in codec.children(source, MAX_TRIALS * (1 + len(METRICS) + MAX_CYCLES)):
            match = VOLUME.fullmatch(path.name)
            check(match, "invalid M49 volume name")
            name, part = match.groups()
            volumes.setdefault(name, {})[part] = path
        for name, parts in volumes.items():
            trial = stage / name
            check("core" in parts, "missing core volume")
            codec.decode(parts.pop("core"), trial, Layout(name))
            members(trial, CORE)
            groups, clock_id = cycles(trial)
            expected = METRICS | groups
            check(parts.keys() == expected.keys(), "missing or unexpected volumes")
            for part, names in expected.items():
                folder = trial / part if part in groups else trial
                layout = Layout(name, part, names, clock_id)
                codec.decode(parts[part], folder, layout, merge=part in METRICS)
                if part in groups:
                    members(folder, names)
            members(trial, ROOT | groups.keys())


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("pack", "unpack"))
    parser.add_argument("source", type=Path)
    parser.add_argument("dest", type=Path)
    args = parser.parse_args()
    (pack if args.mode == "pack" else unpack)(args.source, args.dest)
