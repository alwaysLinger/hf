"""Run the M43 paired load on two copies of the same client, one with tracing."""
import argparse
import csv
from pathlib import Path
import runpy
import tempfile

paired = runpy.run_path(str(Path(__file__).with_name("m43-run.py")))
schedule = runpy.run_path(str(Path(__file__).with_name("m44-schedule.py")))
require = paired["require"]
STAGES = ("dispatch due claim xadd published group autoclaim read renew begin "
          "inbox finish ack lookup info remove").split()
FIELDS = ["entered_ns", "lock_ns", "ended_ns", "loads",
          *(s+"_"+p+"_ns" for s in STAGES for p in ("start", "end")), "hellos", "hello_ns", "handler_ns"]


class Client(paired["Client"]):
    def getresponse(self):
        response = super().getresponse()
        self.detail = response.getheader("X-M44")
        return response


class Timeline:
    names = ("plain", "detail")
    client = Client

    def __init__(self, trace, stream):
        self.trace = trace
        self.writer = csv.writer(stream, lineterminator="\n")
        self.writer.writerow(["id", *FIELDS])

    def environment(self, arm):
        return {"M44_TRACE": str(self.trace)} if arm == "detail" else {}

    def capture(self, arm, offline, clients, rows):
        for client, (mid, _) in zip(clients, rows, strict=True):
            if offline or arm == "plain":
                require(client.detail is None, (mid, "unexpected detail"))
                continue
            values = list(map(int, client.detail.split(",")))
            require(len(values) == len(FIELDS), (mid, "incomplete detail"))
            self.writer.writerow([mid, *values])


def execute(dist, folder, smoke, trace):
    folder.mkdir(parents=True)
    with (folder/"timeline.csv").open("x", newline="", buffering=1) as stream:
        paired["execute"](dist, folder, smoke, timeline=Timeline(trace, stream))
    schedule["record"](trace, folder)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=["full", "smoke"])
    parser.add_argument("dist", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as tmp:
        execute(args.dist.resolve(), args.output.resolve(), args.mode == "smoke", Path(tmp)/"app.trace")
