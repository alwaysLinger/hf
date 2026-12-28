"""Interleave the two default-pool profiles. Calibrate socket sampling first."""
import argparse
import csv
from functools import partial
import json
from pathlib import Path
import runpy

last = runpy.run_path(str(Path(__file__).with_name("m46-run.py")))
previous, require = last["previous"], last["require"]
SOCKET = ("port write_start_ns write_end_ns read_start_ns read_end_ns samples "
          "errors dropped first_tx first_rx").split()


class Client(last["Client"]):
    def getresponse(self):
        response = super().getresponse()
        self.socket_info = response.getheader("X-M47")
        self.series = response.getheader("X-M47-Q")
        return response


class Crossover(last["PoolTrial"]):
    client = Client
    names = ("detail", "stock")
    timeline = True
    fields = last["PoolTrial"].fields + SOCKET

    def __init__(self, output, number, version, idle, stream, *, calibration, enabled, smoke):
        super().__init__(output, number, version, idle, stream)
        self.calibration, self.enabled, self.smoke = calibration, enabled, smoke
        self.samples = csv.writer(stream("samples.csv"), lineterminator="\n")
        self.samples.writerow(["id", "begin_ns", "end_ns", "tx", "rx"])

    def plan(self, phases):
        for n, phase, seconds, workers in super().plan(phases):
            if self.calibration:
                require(phase != "offline", "outage during calibration")
                if not self.smoke and phase in ("pre12", "post12", "post4"):
                    seconds = 8 if workers == 4 else 12
            yield n, phase, seconds, workers

    def environment(self, arm):
        return dict(M47_PROFILE=arm, M47_PROBE=str(int(self.enabled)),
                    M44_TRACE="headers" if arm == "detail" else "")

    def capture(self, arm, offline, clients, rows):
        for client, (mid, _) in zip(clients, rows, strict=True):
            require((client.opening is not None) == (arm == "stock" and not offline), "wrong dial profile")
            require((client.socket_info is not None) == (self.enabled and not offline), "wrong probe mode")
            slow = self.enabled and not offline and int(client.observation.split(",")[2]) >= 15_000_000
            require((client.series is not None) == slow, "socket series mismatch")
            if slow:
                for sample in client.series.split(";"):
                    values = list(map(int, sample.split(",")))
                    require(len(values) == 4 and min(values) >= 0, "invalid socket sample")
                    self.samples.writerow([mid, *values])
        # M44's plain arm denotes a disabled timeline. Its ID comes from the actual row.
        previous["Repeat"].capture(self, "plain" if arm == "stock" else arm, offline, clients, rows)

    def extra(self, client):
        split = super().extra(client) if client.opening else [0]*7
        values = list(map(int, client.socket_info.split(","))) if self.enabled else [0]*len(SOCKET)
        require(len(values) == len(SOCKET) and min(values) >= 0, "invalid socket record")
        return [*split, *values]


def run(dist, output, smoke):
    version = json.loads((dist/"detail/build.json").read_bytes())["go"]
    require(smoke or version in ("go1.26.12", "go1.27.0"), "full test requires stable Go")
    if not smoke:
        disk = previous["paired"]["hardware"]()
        require(disk and disk["queue/logical_block_size"] == disk["queue/physical_block_size"] == "4096",
                "M47 requires 4K logical and physical blocks")
    output.mkdir(parents=True)
    for calibration, prefix, n in ((True, "k", 4), (False, "r", 6)):
        for i in range(2 if smoke else n):
            enabled = not calibration or i in (1, 2)
            number = int(version != "go1.27.0") if calibration else i
            kind = partial(Crossover, calibration=calibration, enabled=enabled, smoke=smoke)
            print(version, prefix+str(i), "socket sampling", enabled, flush=True)
            previous["trial"](dist, output/(prefix+str(i)), smoke, number, version, kind)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("full", "smoke"))
    parser.add_argument("dist", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    run(args.dist.resolve(), args.output.resolve(), args.mode == "smoke")
