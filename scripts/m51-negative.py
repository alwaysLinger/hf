"""Reject damaged application records using a disposable copy of the live smoke."""
import json
from pathlib import Path
import shutil
import sys
import tempfile

from m51_report import check, report


def corrupt(root, name, change):
    path = root/name
    original = path.read_text()
    bad = change(original)
    check(bad != original, "inactive mutation "+name)
    path.write_text(bad)
    try:
        report(root, True)
    except ValueError:
        return
    finally:
        path.write_text(original)
    raise ValueError("unexpected acceptance: "+name)


def mutate(fn):
    def change(raw):
        obj = json.loads(raw)
        fn(obj)
        return json.dumps(obj)
    return change


def swap(text):
    lines = text.splitlines()
    lines[1], lines[2] = lines[2], lines[1]
    return "\n".join(lines)+"\n"


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)/"raw"
        shutil.copytree(sys.argv[1], root)
        valid = report(root, True)
        check(not valid["eligible"] and valid["calibration_total"]["http"] == 7680, "short calibration")
        check([valid["total"][k] for k in ("http", "committed", "rejected")] == [5120, 1088, 384], "smoke totals")
        corrupt(root, "quiet/k0/m51.json", mutate(lambda r: r.update(sources={})))
        corrupt(root, "quiet/k2/m51.json", mutate(lambda r: r["pids"].update(stock=0)))
        corrupt(root, "quiet/k2/m51.json", mutate(lambda r: r.update(peer=1)))
        corrupt(root, "quiet/k2/bindings.csv", swap)
        corrupt(root, "quiet/k2/bindings.csv", lambda t: t[:t.rfind(",", 0, -1)]+",9999999\n")
        corrupt(root, "quiet/k2/observer.csv", lambda t: t[:t.rfind("\n", 0, -1)+1])
        corrupt(root, "sync/k0/sync.csv", swap)
        corrupt(root, "sync/k1/m51.json", mutate(lambda r: r["windows"][0].update(sync_count=0)))
        corrupt(root, "quiet/r0/run.json", mutate(lambda r: r["ledger"][-1].update(receipts=0)))
        corrupt(root, "quiet/r1/run.json", mutate(lambda r: r["drains"]["detail"].update(active=1)))
        print("M51: 10 invalid inputs rejected, including wrong generations, missing frames, ledger and drain")
