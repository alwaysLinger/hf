"""Check M48's predeclared decisions and reject corrupted raw measurements."""
import argparse
import csv
import json
from pathlib import Path
import runpy
import shutil
import tempfile

here = Path(__file__).resolve().parent
lib = runpy.run_path(str(here/"m48-report.py"))


def require(value, reason):
    if not value:
        raise AssertionError(reason)


def bounds():
    # Verify the schedule independently of the measurement script.
    for v in ("go1.26.12", "go1.27.0", "go1.28rc1"):
        for smoke in (True, False):
            if not smoke and v == "go1.28rc1":
                continue
            k = [lib["layout"](v, smoke, f"k{i}") for i in range(3 if smoke else 9)]
            require(all(not t[2] and not t[3] for t in k), "calibration isolation")
            for i in range(0, len(k), 3):
                require({r[1] for r in k[i:i+3]} == set("ABC"), "calibration balance")
            rows = [lib["layout"](v, smoke, f"r{i}") for i in range(4 if smoke else 12)]
            for first, second in zip(rows[::2], rows[1::2], strict=True):
                require(first[2] != second[2] and first[4][-4:] == second[4][-4:], "unpaired")
            totals = tuple(map(sum, zip(*(t[-1] for t in rows), strict=True)))
            require(totals == ((5888, 1280, 384, 72, 144) if smoke else
                               (758016, 188352, 2304, 8376, 16752)), totals)
    def bucket(ticks):
        batches = [dict(tick=tick, rows=[dict(job_us=50, id=str(i))]+
                        [dict(job_us=1, id=str(j)) for j in range(99)]) for i, tick in enumerate(ticks)]
        return lib["concentration"](batches)
    tie = [dict(tick=0, rows=[dict(job_us=10, id="a")]), dict(tick=90, rows=[dict(job_us=10, id="b")])]
    require(lib["concentration"](tie)["inside"] == 1 and
            lib["slowest_percent"](tie)[0][0]["id"] == "b", "tail tie order")
    at = bucket([89, 90, 90, 149, 149, 150, 150, 150, 150])
    below = bucket([89, 90, 90, 149, 150, 150, 150, 150, 150])
    require(at["inside"] == 4 and at["clustered"] and not below["clustered"], "4/9 threshold")
    for base, delta, flag in ((100000, 10000, False), (100000, 10001, True), (150000, 14000, False),
                              (50000, 9000, False), (200000, -20000, False)):
        require(lib["paired"]["exceeds"](dict(before=base, delta=delta), 10) == flag, "p99 cutoff")
    require(lib["coverage"]([])["measured"]["all"]["independent_target"] is None, "missing samples")


def corrupted(folder):
    replay = lib["report"]
    result = replay(folder, True)
    require(result["review"] == "smoke only" and result["total"]["http"] == 5888
            and result["warmup"]["http"] == 768 and result["calibration_total"]["http"] == 3840,
            "traffic isolation")
    require(len(result["combined"]) == 8 and len(result["effects_us"]) == 2, "missing contrasts")
    hot = next(t["name"] for t in result["trials"] if t["startup"] == "warm")
    def damaged(file, change, reason):
        path = folder/file
        raw = path.read_bytes()
        if file.endswith(".json"):
            data = json.loads(raw)
            change(data)
            path.write_text(json.dumps(data))
        elif change:
            rows = list(csv.reader(raw.decode().splitlines()))
            change(rows)
            with path.open("w", newline="") as f:
                csv.writer(f, lineterminator="\n").writerows(rows)
        else:
            path.unlink()
        try:
            replay(folder, True)
        except ValueError as err:
            require(reason in str(err), (file, reason, str(err)))
        else:
            raise AssertionError("accepted corrupted "+file)
        finally:
            path.write_bytes(raw)

    tests = [
        ("k0/stock.json", lambda d: d.update(candidate="0"*40), "deployment"),
        ("k0/run.json", lambda d: d["windows"][0].update(seconds=24), "schedule"),
        ("k0/run.json", lambda d: d["ledger"][0].update(receipts=0), "ledger"),
        ("k0/run.json", lambda d: d["drains"]["stock"].update(active=1), "drain"),
        ("k0/run.json", lambda d: d["windows"][0]["samples"][0]["pools"]["0"].update(Idle=4), "SQL resource"),
        ("k0/bursts.csv", lambda r: r[1].__setitem__(3, "1"), "burst order"),
        ("k0/latency.csv", lambda r: r[1].__setitem__(13, "503"), "status"),
        ("k1/events.csv", lambda r: r[1].__setitem__(r[0].index("port"), "0"), "socket timing"),
        ("k1/events.csv", lambda r: r[1].__setitem__(r[0].index("connect_ns"), str(10**13)), "connection callbacks"),
        ("k1/clocks.json", lambda d: d.update(reference=5), "control"),
        ("k2/pre12-watch.csv", None, "inventory"),
        ("k2/post12-watch.csv", lambda r: r[1].__setitem__(0, "1"), "order"),
        ("k2/post4-watch.csv", lambda r: r[1].__setitem__(6, "999999"), "inventory"),
        (hot+"/run.json", lambda d: d["windows"].pop(0), "missing windows"),
        (hot+"/warm-watch.csv", None, "inventory"),
        (hot+"/warm.csv", lambda r: r[0].reverse(), "probe columns"),
        (hot+"/latency.csv", lambda r: r[1].__setitem__(1, "pre12"), "request"),
    ]
    for args in tests:
        damaged(*args)
    require(replay(folder, True) == result, "non-reproducible replay")
    print(f"M48: rejected {len(tests)} corrupt inputs, including warm windows and observer records")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path, nargs="?")
    args = parser.parse_args()
    bounds()
    if args.folder:
        with tempfile.TemporaryDirectory() as temp:
            folder = Path(temp)/"smoke"
            shutil.copytree(args.folder, folder)
            corrupted(folder)
    print("M48: plan, preheat, control, ranking and missing-sample boundaries verified")
