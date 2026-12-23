"""Exercise the real loopback /submit and /consume APIs using separate clients.
Run from the module directory with bin/server built and the PHP app installed:
HYPERF_PHP_HOME=/tmp/hfphp-repro taskset -c 3,4 python3 -B tools/poll.py
No direct database writes by the clients. The worker stops at an ACK boundary.
"""
import contextlib
import json
import os
from pathlib import Path
import shutil
import sqlite3
import statistics
import subprocess
import sys
import tempfile
import time

from lab import CPUS, RESULTS, request, server

BEFORE, OFFLINE, AFTER = 40, 120, 40
RATE = 200
TOTAL = BEFORE + OFFLINE + AFTER
clock = time.monotonic_ns


def consume(base, target):
    # A worker has no access to the producer, its response bodies, or the DB.
    # Only the number of successful acknowledgements controls its lifetime.
    print("ready", flush=True)
    first = clock()
    successes, empty = [], 0
    while len(successes) < target:
        if clock() - first > 15_000_000_000:
            raise TimeoutError("outbox did not drain")
        status, body = request(base, "/consume", {})
        if status != 200 or body not in ({"handled": True}, {"handled": False}):
            raise RuntimeError((status, body))
        if body["handled"]:
            successes.append(clock())
        else:
            empty += 1
            time.sleep(.003)
    print(json.dumps({"empty": empty, "first": first, "acks": successes}))


def produce(base, first_id, count):
    start = clock()
    sent = []
    for offset in range(count):
        delay = offset / RATE - (clock() - start) / 1e9
        if delay > 0:
            time.sleep(delay)
        index = first_id + offset
        data = {"tenant": f"tenant{index % 2}", "id": str(index // 2)}
        sent.append(clock())
        outcome = request(base, "/submit", data)
        if outcome != (200, {**data, "created": True}):
            raise RuntimeError(outcome)
    return sent


def concurrent_phase(base, first_id, count, target):
    launched = clock()
    cmd = [sys.executable, "-B", str(Path(__file__).resolve()), "--worker", base, str(target)]
    with subprocess.Popen(cmd, stdout=subprocess.PIPE, text=True) as p:
        try:
            if p.stdout.readline().strip() != "ready":
                raise RuntimeError("consumer startup failed")
            sends = produce(base, first_id, count)
            payload = p.communicate(timeout=20)[0]
            if p.returncode:
                raise RuntimeError("consumer returned %s" % p.returncode)
            result = json.loads(payload)
        finally:
            if p.poll() is None:
                p.kill()
    result.update(launched=launched, sends=sends, stopped=clock())
    return result


def snapshot(db):
    with contextlib.closing(sqlite3.connect(f"file:{db}?mode=ro", uri=True)) as conn:
        n, backlog, acknowledged, delivered, retried = conn.execute("""
        SELECT (SELECT count(*) FROM leads), (SELECT count(*) FROM outbox WHERE done=0),
        (SELECT count(*) FROM outbox WHERE done=1), (SELECT count(*) FROM notifications),
        (SELECT count(*) FROM outbox WHERE attempts>1)""").fetchone()
    return dict(leads=n, pending=backlog, acknowledged=acknowledged,
                notifications=delivered, retried=retried)


def check(db, expected, pending):
    row = snapshot(db)
    if row != dict(leads=expected, pending=pending, acknowledged=expected-pending,
                   notifications=expected-pending, retried=0):
        raise RuntimeError(f"unexpected snapshot {row}")
    return row


def ms(ns):
    return round(ns / 1_000_000, 3)


def run(mode, number):
    with tempfile.TemporaryDirectory(prefix="hf2-poll-") as folder:
        path = Path(folder)
        db = path / "poll.db"
        with server(mode, db, path / "server.log") as (base, _):
            warm = concurrent_phase(base, 0, BEFORE, BEFORE)
            online = check(db, BEFORE, 0)
            offline_sends = produce(base, BEFORE, OFFLINE)
            offline = check(db, BEFORE+OFFLINE, OFFLINE)
            recovery = concurrent_phase(base, BEFORE+OFFLINE, AFTER, OFFLINE+AFTER)
            final = check(db, TOTAL, 0)
            if request(base, "/consume", {}) != (200, {"handled": False}):
                raise RuntimeError("unexpected extra message")
            with contextlib.closing(sqlite3.connect(f"file:{db}?mode=ro", uri=True)) as conn:
                keys = set(conn.execute("""SELECT tenant,id FROM leads JOIN outbox USING(tenant,id)
                    JOIN notifications USING(tenant,id) WHERE done=1 AND attempts=1 AND lease_us=0"""))
                expected = {(f"tenant{i%2}", str(i//2)) for i in range(TOTAL)}
                if keys != expected or conn.execute("PRAGMA foreign_key_check").fetchall():
                    raise RuntimeError("record-level reconciliation failed")
                order = [2*int(i)+int(t[-1]) for t,i in conn.execute(
                    "SELECT tenant,id FROM notifications ORDER BY rowid")]
                if order != list(range(TOTAL)):
                    raise RuntimeError("delivery order changed, backlog timing is invalid")
            acks = recovery["acks"]
            start = recovery["first"]
            return dict(mode=mode, round=number, online=online, offline=offline, final=final,
                        matching_keys=len(keys), chronological_order=True,
                        worker_down_ms=ms(start-warm["stopped"]),
                        worker_startup_ms=ms(start-recovery["launched"]),
                        backlog_drain_ms=ms(acks[OFFLINE-1]-start),
                        all_acked_ms=ms(acks[-1]-start),
                        total_elapsed_ms=ms(acks[-1]-warm["sends"][0]),
                        empty_polls=[warm["empty"], recovery["empty"]],
                        # Monotonic microseconds relative to the recovery client's first poll.
                        submit_us=[(t-start)//1000 for t in warm["sends"]+offline_sends+recovery["sends"]],
                        ack_us=[(t-start)//1000 for t in warm["acks"]+acks])


def main():
    os.sched_setaffinity(0, {CPUS[-1]})
    if len(sys.argv) == 4 and sys.argv[1] == "--worker":
        return consume(sys.argv[2], int(sys.argv[3]))
    modes = ["php", "manual", "generated"]
    report = {
        "scope": "Independent HTTP consumer client exits after 40 ACKs and restarts in a new process. The HTTP app stays online. One local SQLite WAL file per arm per round. No Redis, broker, or external sender.",
        "method": "200 unique tenant/id keys per arm per round. Target 200 submissions/s within each phase. One producer and one independent polling client. A fresh HTTP connection per call. Empty polls sleep 3ms. Each recovery worker polls immediately while the final 40 submissions continue.",
        "timing": "Monotonic clock. From first recovery poll to the 120th handled response (backlog_drain_ms) and 160th (all_acked_ms). Excludes worker startup. FIFO checked from notification insertion order. Neither is a throughput ranking. Raw submit_us and ack_us use the same origin and index.",
        "boundaries": "Clean client stop between requests. SIGKILL mid-write and lease expiry are covered separately in the Go package. The database simulates an idempotent receiver. Acknowledgement is the /consume response.",
        "server_cpu": CPUS[0], "clients_cpu": CPUS[-1],
        "phase_sizes": [BEFORE, OFFLINE, AFTER], "rounds": 3, "runs": [], "median_ms": {}
    }
    home = Path(os.environ.get("HYPERF_PHP_HOME", "/tmp/hfphp-app")).resolve()
    # Isolate Hyperf runtime PID and class cache files from the original installation.
    with tempfile.TemporaryDirectory(prefix="hf2-poll-app-") as tmp:
        clone = Path(tmp)
        shutil.copytree(home/"root", clone/"root", symlinks=True,
                        ignore=lambda root,names: ["runtime"] if Path(root)==home/"root" else [])
        (clone/"root"/"runtime").mkdir()
        (clone/"bin").symlink_to(home/"bin", target_is_directory=True)
        (clone/"hyperf").symlink_to(home/"hyperf", target_is_directory=True)
        os.environ["HYPERF_PHP_HOME"] = str(clone)
        for r in range(3):
            for mode in modes[r:]+modes[:r]:
                result = run(mode,r+1)
                report["runs"].append(result)
                print(r+1,mode,result["backlog_drain_ms"],result["all_acked_ms"],flush=True)
    for mode in modes:
        rows = [row for row in report["runs"] if row["mode"]==mode]
        report["median_ms"][mode] = {key: statistics.median(r[key] for r in rows)
            for key in ["worker_down_ms","worker_startup_ms","backlog_drain_ms","all_acked_ms","total_elapsed_ms"]}
    print(report["median_ms"])
    (RESULTS/"poll.json").write_text(json.dumps(report, indent=2, ensure_ascii=False)+"\n")


if __name__ == "__main__":
    main()
