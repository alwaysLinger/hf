"""Check order, isolated IDs and durable lifetime independently of live services."""
from pathlib import Path
import runpy

run = runpy.run_path(str(Path(__file__).with_name("m49-run.py")))
ids = set()
for j, version in enumerate(("go1.26.12", "go1.27.0")):
    for i in range(6):
        windows = list(run["windows"](version, "r"+str(i), False))
        assert len(windows) == 24 and sum(w[2] for w in windows) == 3648
        assert [w[1] for w in windows[1::4]] == ["offline" if (i+i//2+j)%2 else "online"]*6
        seq = [w[0] for w in windows[::4]]
        assert len(set(seq)) == 6 and not ids.intersection(seq)
        ids.update(seq)
    for i in range(9):
        windows = list(run["windows"](version, "k"+str(i), False))
        assert [w[2] for w in windows] == [48, 16, 16, 48] and windows[1][1] == "online"
        assert windows[0][0] not in ids
        ids.add(windows[0][0])
        windows = list(run["windows"](version, "k"+str(i), False, initial=True))
        assert [w[2] for w in windows] == [24, 8, 8, 24] and windows[1][1] == "online"
        assert windows[0][0] not in ids
        ids.add(windows[0][0])
assert len(ids) == 108
print("M49: 108 disjoint cycle IDs and schedules checked")

import json
import shutil
import sys
import tempfile

report = runpy.run_path(str(Path(__file__).with_name("m49-report.py")))
for version in ("go1.26.12", "go1.27.0", "go1.28rc1"):
    for i in range(9):
        key = "k"+str(i)
        assert report["layout"](version, key, False, initial=True)[2] == list(
            run["windows"](version, key, False, initial=True))
    for smoke in (True, False):
        for name in [*(f"k{i}" for i in range(9)), *(f"r{i}" for i in range(6))]:
            assert report["layout"](version, name, smoke)[2] == list(run["windows"](version, name, smoke))
assert report["coverage"]([])["target"] is None
# Empty or smoke-only observations cannot establish sustained resource bounds.
for v in ("go1.26.12", "go1.27.0"):
    base = Path(__file__).resolve().parents[1]/"plans/m49/evidence"/v
    for folder in (base/"initial", base):
        summary = json.loads((folder/"summary.json").read_text())
        if not summary["trials"]:
            assert summary["bounded"] is None, "resource result without a formal trial"
for n, match in ((5, True), (6, False)):
    quality = report["coverage"]([dict(stalls=[dict(quality=x) for x in ["valid"]*4+["ambiguous"]*(n-4)],
                                       observed=dict(errors=0, dropped=0))])
    assert quality["target"] is match and quality["valid"] == 4
threshold = report["paired"]["exceeds"]
for percent in (10, 20):
    assert not threshold(dict(before=100000, delta=percent*1000), percent)
    assert not threshold(dict(before=200000, delta=percent*1000+1), percent)
    assert threshold(dict(before=100000, delta=percent*1000+1), percent)


def corrupt(root, rel, change):
    file = root/rel
    saved = file.read_bytes()
    try:
        bad = change(saved)
        assert bad != saved, rel
        file.write_bytes(bad)
        try:
            report["report"](root, True)
        except ValueError:
            return
        raise ValueError("unexpected acceptance: "+str(file))
    finally:
        file.write_bytes(saved)


def run_data(raw, change):
    obj = json.loads(raw)
    change(obj)
    return json.dumps(obj).encode()


if len(sys.argv) == 2:
    with tempfile.TemporaryDirectory() as scratch:
        folder = Path(scratch)/"copy"
        shutil.copytree(sys.argv[1], folder)
        valid = report["report"](folder, True)
        assert valid["bounded"] is None, "short cycles cannot determine sustained resource bounds"
        total = valid["total"]
        assert (total["http"], total["committed"], total["rejected"]) == (5120, 1088, 384)
        corrupt(folder, "r0/run.json", lambda b: run_data(b, lambda r: r["ledger"][-1].update(receipts=0)))
        corrupt(folder, "r1/run.json", lambda b: run_data(b, lambda r: r["windows"][4].update(cycle=0)))
        corrupt(folder, "r1/run.json", lambda b: run_data(b, lambda r: r["drains"]["detail"].update(active=1)))
        corrupt(folder, "r0/latency.csv", lambda b: b.replace(b"detail-0", b"detail-1", 1))
        corrupt(folder, "r0/samples.csv", lambda b: b+b"extra\n")
        corrupt(folder, "r1/clocks.json", lambda b: run_data(b, lambda r: r.update(anchors={})))
        corrupt(folder, "r1/events.csv", lambda b: b[:b.rfind(b"\n", 0, -1)+1])
        print("M49: empty coverage, threshold, ledger, identity, drain, clocks and trailing rows checked")
