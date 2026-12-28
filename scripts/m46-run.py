"""Compare default and retained idle MySQL connections on independent Redis trials."""
import argparse
from contextlib import contextmanager
from pathlib import Path
import runpy

from m46_queues import watch

previous = runpy.run_path(str(Path(__file__).with_name("m45-run.py")))
require = previous["require"]


class Client(previous["Client"]):
    def getresponse(self):
        response = super().getresponse()
        self.opening = response.getheader("X-M46")
        return response


class PoolTrial(previous["Repeat"]):
    client = Client
    names = ("stock", "keep")
    timeline = False
    pulse_ns = 20_000_000
    fields = previous["FIELDS"] + ["connect_count", "tcp_ns", "greeting_ns", "auth_ns",
                                   "session_ns", "session_writes", "driver_ns"]

    def __init__(self, output, number, version, idle, stream):
        super().__init__(output, number, version, idle, stream)
        self.reference = number

    def environment(self, arm):
        return {"M46_IDLE": "12"} if arm == "keep" else {}

    def pair(self, tick, reverse):
        pair = [(arm, 0) for arm in previous["paired"]["ARMS"]]
        return pair[::-1] if (tick+self.number+reverse) % 2 else pair

    @contextmanager
    def watch(self, phase, busy, zero, broker):
        if phase == "offline":
            yield
            return
        with watch(self.output/(phase+"-queues.csv"), int(busy), broker):
            with super().watch(phase, busy, zero, broker):
                yield

    def capture(self, arm, offline, clients, rows):
        require(all((c.opening is None) == offline for c in clients), "connection header mismatch")
        super().capture(arm, offline, clients, rows)

    def extra(self, client):
        values = list(map(int, client.opening.split(",")))
        require(len(values) == 7 and min(values) >= 0, "invalid connection split")
        return values


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("full", "smoke"))
    parser.add_argument("dist", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    previous["run"](args.dist.resolve(), args.output.resolve(), args.mode == "smoke", PoolTrial)
