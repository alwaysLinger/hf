"""Mutate disposable copies of smoke records and check semantic rejection."""
import csv
import json
from pathlib import Path
import runpy
import shutil
import sys
import tempfile

verify = runpy.run_path(str(Path(__file__).with_name("m43-report.py")))
report = verify["report"]


def reject(source, filename, edit, expected):
    with tempfile.TemporaryDirectory() as tmp:
        target = Path(tmp)
        for item in ("old.json", "new.json", "run.json", "latency.csv", "bursts.csv"):
            shutil.copyfile(source/item, target/item)
        path = target/filename
        if path.suffix == ".csv":
            with path.open(newline="") as f:
                rows = list(csv.DictReader(f))
            edit(rows)
            with path.open("w", newline="") as f:
                writer = csv.DictWriter(f, fieldnames=list(rows[0]), lineterminator="\n")
                writer.writeheader()
                writer.writerows(rows)
        else:
            payload = json.loads(path.read_bytes())
            edit(payload)
            path.write_text(json.dumps(payload))
        try:
            report(target, True)
        except ValueError as exc:
            if str(exc).startswith("M43: "+expected):
                return
            raise
        raise AssertionError(f"accepted invalid {filename}: {expected}")


def main(source):
    report(source, True)
    cases = [
        ("old.json", lambda b: b.update(redis="v9.17.3"), "wrong build"),
        ("latency.csv", lambda rows: rows.pop(), "request"),
        ("latency.csv", lambda rows: rows[0].update(commit_ns="0"), "invalid spans"),
        ("latency.csv", lambda rows: next(r for r in rows if r["window"] == "offline").update(job_code="200"), "status"),
        ("latency.csv", lambda rows: next(r for r in rows if r["mode"].startswith("16/9/")).update(prepares="4"), "parameter mode"),
        ("bursts.csv", lambda rows: rows[0].update(events="4096"), "MySQL trace overflow"),
        ("bursts.csv", lambda rows: rows[1].update(start_ms="0"), "counter or timing"),
        ("bursts.csv", lambda rows: next(r for r in rows if r["profile"] == "8").update(pool_waits="9999"),
         "unaccounted pool counter"),
        ("run.json", lambda r: r["windows"].pop(), "missing windows"),
        ("run.json", lambda r: r["windows"][0]["samples"].pop(), "resource sample schedule"),
        ("run.json", lambda r: r["ledger"][-1].update(writes=0), "ledger or Redis restart"),
        ("run.json", lambda r: r["drains"]["new"].update(active=1), "drain mismatch"),
    ]
    for case in cases:
        reject(source, *case)
    # Both limits must be exceeded. A result exactly on a limit is allowed.
    for pct in (10, 20):
        for start in (50_000, 150_000):
            bound = max(pct*1000, start*pct//100)
            for step in (0, 1):
                if verify["exceeds"](dict(before=start, delta=bound+step), pct) != bool(step):
                    raise AssertionError("performance decision boundary")
    print(f"M43: {len(cases)} invalid smoke records rejected, threshold boundaries checked")


if __name__ == "__main__":
    main(Path(sys.argv[1]))
