"""Independent repeats with fresh processes, servers, and ledger per attempt."""
import argparse
from contextlib import contextmanager, ExitStack
import csv
import json
from pathlib import Path
import runpy
import select
import subprocess
import sys
import time

from m45_redis import Recorder

here = Path(__file__).resolve().parent
timing = runpy.run_path(str(here/"m44-run.py"))
paired = timing["paired"]
base, require = paired["base"], paired["require"]
FIELDS = ("id,start_ns,end_ns,finish_ns,count,connect_ns,reset_ns,"
          "receipt_ns,receipt_prepare_ns,lock_ns,lock_prepare_ns,write_ns,write_prepare_ns,"
          "mark_ns,mark_prepare_ns,monitor_us,execute_us").split(",")


class Client(timing["Client"]):
    def getresponse(self):
        result = super().getresponse()
        self.observation = result.getheader("X-M45")
        return result


class Repeat(timing["Timeline"]):
    client = Client
    pulse_ns = 10_000_000
    fields = FIELDS
    timeline = True

    def __init__(self, output, number, version, idle, stream):
        if self.timeline:
            super().__init__("headers", stream("timeline.csv"))
        self.output, self.number, self.idle = output, number, idle
        self.reference = 5 if version == "go1.27.0" else 3
        self.csv = csv.writer(stream("events.csv"), lineterminator="\n")
        self.csv.writerow(self.fields)
        self.anchors = {}

    def plan(self, phases):
        return (phase for phase in phases if phase[0] == self.number)

    def pair(self, tick, reverse):
        return paired["batches"](self.reference, tick, reverse)

    @contextmanager
    def watch(self, phase, busy, zero, broker):
        if phase == "offline":
            yield
            return
        with Recorder(int(busy)) as self.recorder:
            cmd = [sys.executable, "-B", str(here/"m45-pulse.py"), str(busy), str(self.idle),
                   str(self.output/(phase+".csv")), str(self.pulse_ns)]
            with subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE) as process:
                try:
                    require(select.select([process.stdout], [], [], 20)[0] and
                            process.stdout.readline() == b"ready\n", "missing pulse samplers")
                    def anchor():
                        before = time.monotonic_ns()-zero
                        return [before, time.time_ns(), time.monotonic_ns()-zero]
                    self.anchors[phase] = [anchor()]
                    yield
                    self.anchors[phase].append(anchor())
                finally:
                    process.stdin.close()
                    try:
                        process.wait(timeout=15)
                    except subprocess.TimeoutExpired:
                        process.kill()
                        raise
                require(process.returncode == 0, "failed pulse sampler")

    def capture(self, arm, offline, clients, rows):
        if self.timeline:
            super().capture(arm, offline, clients, rows)
        else:
            require(all(c.detail is None for c in clients), "unexpected timeline")
        if offline:
            require(all(c.observation is None for c in clients), "completed transaction while offline")
            return
        matched = self.recorder.collect([mid for mid, _ in rows])
        for client, (mid, _) in zip(clients, rows, strict=True):
            values = list(map(int, client.observation.split(",")))
            require(len(values) == 14 and values[3] == 1, (mid, "invalid finish count"))
            self.csv.writerow([mid, *values, *matched[mid], *self.extra(client)])

    def extra(self, client):
        return ()


def trial(dist, path, smoke, number, version, kind=Repeat):
    path.mkdir()
    with ExitStack() as stack:
        idle, port = base["container"](stack, "redis:8.0", 6379, command=("redis-server", "--save", ""))
        base["wait_ready"](port, lambda: base["redis"](idle, "PING") == "PONG")
        image = base["docker"]("inspect", "-f", "{{.Image}}", idle)
        def stream(name):
            return stack.enter_context((path/name).open("x", newline="", buffering=1))
        experiment = kind(path, number, version, port, stream)
        paired["execute"](dist, path, smoke, experiment=experiment)
        info = dict(reference=experiment.reference, anchors=experiment.anchors, idle_image=image)
        (path/"clocks.json").write_text(json.dumps(info, indent=2)+"\n")


def run(dist, output, smoke, kind=Repeat):
    version = json.loads((dist/kind.names[0]/"build.json").read_bytes())["go"]
    require(smoke or version in ("go1.26.12", "go1.27.0"), "full test requires stable Go")
    output.mkdir(parents=True)
    for number in range(2 if smoke else 6):
        trial(dist, output/f"r{number}", smoke, number, version, kind)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("full", "smoke"))
    parser.add_argument("dist", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    run(args.dist.resolve(), args.output.resolve(), args.mode == "smoke")
