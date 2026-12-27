"""Check attribution using deliberately slow operations on a separate disposable service."""
from contextlib import ExitStack
import json
from pathlib import Path
import runpy
import sys
import tempfile
import time

workload = runpy.run_path(str(Path(__file__).with_name("m44-run.py")))
trial = workload["paired"]
base, require = trial["base"], workload["require"]


def calibrate(dist, target):
    build = json.loads((dist/"build.json").read_bytes())
    with ExitStack() as stack:
        tmp = Path(stack.enter_context(tempfile.TemporaryDirectory()))
        mysql, dbport = base["container"](stack, "mysql:8.4", 3306, (
            "-e", "MYSQL_RANDOM_ROOT_PASSWORD=yes", "-e", "MYSQL_DATABASE=m3test",
            "-e", "MYSQL_USER=m3", "-e", "MYSQL_PASSWORD=m3test"))
        broker, rport = base["container"](stack, "redis:8.0", 6379)
        base["wait_ready"](dbport, lambda: base["sql"](mysql, "SELECT 1", quiet=True) == "1")
        base["wait_ready"](rport, lambda: base["redis"](broker, "PING") == "PONG")
        env = dict(M39_MYSQL_PORT=dbport, M39_REDIS_PORT=rport, GOMAXPROCS="2",
                   M44_TRACE=str(tmp/"cal.trace"), M44_CALIBRATE="1")
        port = base["free_port"]()
        rows, ids, slots = [], [], set()
        with base["serve"](dist/"service", build, env, port) as process:
            client = workload["Client"]("127.0.0.1", port, timeout=12)
            stack.callback(client.close)
            for stage in workload["STAGES"]:
                mid = "cal-"+stage
                ids.append(mid)
                start = time.monotonic_ns()
                client.request("POST", "/mix/job/"+mid, b"", {"X-Mode": "16/8/calibration"})
                response = client.getresponse()
                require((response.status, response.read()) == (200, mid.encode()), "calibration "+mid)
                elapsed = time.monotonic_ns()-start
                slot, _, inbox, commit, ack = map(int, response.getheader("X-Timing").split(","))
                slots.add(slot)
                fields = dict(zip(workload["FIELDS"], map(int, client.detail.split(",")), strict=True))
                delta = fields[stage+"_end_ns"]-fields[stage+"_start_ns"]
                require(25_000_000 <= delta <= elapsed and 0 < commit < inbox and ack > 0, "missing "+stage)
                rows.append(dict(id=mid, elapsed_ns=elapsed, **fields))
            client.close()
        require(process.returncode == 0, "calibration process")
        drain = dist/"service/drain.json"
        require(json.loads(drain.read_bytes()) == dict(opened=16, closed=16, active=0, closed_resources=True),
                "calibration drain")
        drain.unlink()
        ledger = trial["last"]["reconcile"](mysql, broker, ids, slots)
        workload["schedule"]["record"](tmp/"cal.trace", tmp)
        workload["schedule"]["validate"](tmp, dict.fromkeys(ids, True))
        with target.open("x") as f:
            json.dump(dict(go=build["go"], app=build["app_sha256"], ledger=ledger, rows=rows),
                      f, indent=2, sort_keys=True)
            f.write("\n")
    print("M44 calibration:", build["go"], "16 single-stage delays verified, ledger empty of pending work")


if __name__ == "__main__":
    calibrate(Path(sys.argv[1]).resolve()/"detail", Path(sys.argv[2]))
