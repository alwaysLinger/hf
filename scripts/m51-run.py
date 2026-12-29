"""M51: run the frozen calibration, or a separately gated continuous pair."""
import argparse
from contextlib import contextmanager, nullcontext
import csv
from functools import partial
import json
from pathlib import Path
import runpy
import shutil
import tempfile

import m50_load
import m51_observer
import m51_study as study
from m51_study import check

old = runpy.run_path(str(Path(__file__).with_name("m49-run.py")))
driver = old["driver"]


class Client(old["prior"]["Client"]):
    def getresponse(self):
        response = super().getresponse()
        self.generation = response.getheader("X-M51")
        return response


class Trial(old["Continuous"]):
    client = Client

    def __init__(self, output, number, version, idle, stream, *, meta, monitor):
        super().__init__(output, number, version, idle, stream, name=meta["trial"], version=version,
                         profile=meta["profile"], smoke=meta["smoke"], initial=False)
        self.external = False  # The observer now spans the entire run, including reconnects.
        self.meta, self.monitor = meta, monitor
        if monitor:
            self.bindings = csv.writer(stream("bindings.csv"), lineterminator="\n")
            self.bindings.writerow(["id", "gen"])
        if meta["load"] == "sync":
            self.sync = stream("sync.csv")
            self.sync.write(",".join(study.SYNC)+"\n")

    def environment(self, arm):
        env = super().environment(arm)
        if self.monitor:
            env["M51_SOCKET"] = self.monitor.path
        return env

    def capture(self, arm, offline, clients, rows):
        super().capture(arm, offline, clients, rows)
        if self.monitor:
            self.monitor.check()
        for client, (mid, _) in zip(clients, rows, strict=True):
            gen = client.generation
            check((gen is not None) == (self.monitor is not None and not offline), "unexpected generation")
            if gen is not None:
                check(int(gen) > 0, "failed registration")
                self.bindings.writerow([mid, int(gen)])

    def plan(self, phases):
        for item in super().plan(phases):
            self.duration = item[2]*1000
            yield item

    @contextmanager
    def watch(self, phase, busy, zero, broker):
        check(self.meta.setdefault("peer", int(busy)) == int(busy), "Redis port changed")
        window = dict(cycle=self.number, phase=phase, zero=zero, duration_ms=self.duration, sync_count=0)
        self.meta["windows"].append(window)
        with super().watch(phase, busy, zero, broker):
            if self.meta["load"] == "quiet":
                self.worker = None
                yield
                return
            with tempfile.TemporaryDirectory(dir="/dev/shm") as tmp:
                path = Path(tmp)/"sync.csv"
                try:
                    with m50_load.worker(path, busy, self.duration, window) as self.worker:
                        yield
                except BaseException:
                    if path.exists():
                        shutil.copyfile(path, self.output/(phase+"-sync.partial.csv"))
                    raise
                with path.open() as source:
                    check(source.readline().strip().split(",") == study.SYNC, "sync header")
                    shutil.copyfileobj(source, self.sync)

    def align(self, start_ns, procs):
        super().align(start_ns, procs)
        self.meta["pids"] = {arm: p.pid for arm, p in procs.items()}
        self.meta["windows"][-1]["start_ns"] = start_ns
        if self.worker:
            self.worker.stdin.write(f"{start_ns}\n".encode())
            self.worker.stdin.flush()


def run(dist, output, smoke, load, name, build, sources):
    check(study.sources() == sources and study.deployment(
        [dist/arm/"build.json" for arm in ("detail", "stock")], smoke) == build, "changed inputs")
    version = build["go"]
    profile = "ABCBCACAB"[int(name[1:])] if name.startswith("k") else "C"
    path = output/load/name
    path.parent.mkdir(exist_ok=True)
    check(not path.exists(), "trial already exists")
    number = next(old["windows"](version, name, smoke))[0]
    meta = dict(base=study.BASE, protocol=study.PROTOCOL, sources=sources, trial=name, load=load,
                profile=profile, smoke=smoke, windows=[])
    print(version, load, name, profile, number, flush=True)
    with tempfile.TemporaryDirectory(dir="/dev/shm") as tmp:
        try:
            with (m51_observer.watch(tmp) if profile == "C" else nullcontext()) as monitor:
                driver["trial"](dist, path, smoke, number, version, partial(Trial, meta=meta, monitor=monitor))
                if monitor:
                    monitor.check()
        finally:
            # Preserve incomplete traces for diagnosis. Only completed trials get m51.json.
            for file in ("observer.csv", "lifecycle.csv"):
                if path.is_dir() and (Path(tmp)/file).is_file():
                    shutil.copyfile(Path(tmp)/file, path/file)
    check(sources == study.sources(), "changed collection code")
    (path/"m51.json").write_text(json.dumps(meta, indent=2, sort_keys=True)+"\n")


def collect(dist, output, smoke, step):
    sources = study.sources()
    build = study.deployment([dist/arm/"build.json" for arm in ("detail", "stock")], smoke)
    if not smoke:
        disk = driver["paired"]["hardware"]()
        check(disk and disk["queue/logical_block_size"] == disk["queue/physical_block_size"] == "4096",
              "full run requires 4K storage")
    if step == "calibration":
        output.mkdir(parents=True)
        trials = study.order(smoke)
    else:
        from m51_report import report
        result = report(output, smoke, stage="screen" if step == "repeat" else "calibration")
        check(build == result["build"] and (smoke or result["eligible"]), "ineligible formal trial")
        if step == "repeat":
            check(not smoke and result["repeat"], "unplanned repeat")
        trials = (("quiet", f"r{i}") for i in (range(2, 6) if step == "repeat" else range(2)))
    for load, name in trials:
        run(dist, output, smoke, load, name, build, sources)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("full", "smoke"))
    parser.add_argument("dist", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("step", choices=("calibration", "pair", "repeat"))
    args = parser.parse_args()
    collect(args.dist.resolve(), args.output.resolve(), args.mode == "smoke", args.step)
