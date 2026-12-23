"""Verify preserved observations, including intentionally reproduced differences."""
import csv, json, subprocess, sys
from pathlib import Path

if not __debug__:
    raise RuntimeError("Run without -O")
lab = Path(__file__).resolve().parents[1]
base = lab.parents[1] / "plans" / "m4"
def read(path):
    return json.loads((base / path).read_text(encoding="utf-8"))

for ver, name, other, jobs in [
    ("go1.26.12", "primary", "evidence", "126"),
    ("go1.27.0", "go127", "evidence-go127", "127"),
]:
    root = base / "evidence" / name
    for db in ("mysql", "tidb"):
        d = root / db
        assert read(d/"environment.json")["go"] == ver
        assert read(d/"server-exits.json") == [0,0]
        s = read(d/"summary.json")
        arr = read(d/"orders.json")
        rows = {v["case"]:v for v in arr}
        assert s["cases"] == len(rows) == len(arr) == 26
        assert s["events"] == s["receipts"] == 27
        assert s["orders"] == s["effects"] == 25
        assert sum(v.get("kill",{}).get("exit")==-9 for v in arr) == s["kill_count"] == 11
        assert sum(s["pending"].values()) == 0
        for side in ["php","go"]:
            assert sum(rows[side+"_rollback"]["db"].values()) == 0
            assert rows[side+"_after_push"]["outcomes"] == ["applied","duplicate"]
            assert rows[side+"_before_ack"]["recovered"] == "duplicate"
            assert rows[side+"_after_inbox"]["before"]["inbox"] == 0
            assert rows[side+"_retry"]["observations"][-1]["queue"]["failed"] == 1
        gap = rows["php_pop_gap"]
        assert gap["before"]["published"] == 1 and gap["before"]["inbox"] == gap["all_queues"] == 0
        assert gap["db"]["effects"] == 1 and gap["repair"] == "operator replay"
        assert rows["go_late_ack"]["rejected"]
        assert rows["out_of_order"]["results"] == ["applied","stale","stale"]
        assert rows["sigterm"]["remaining"] == 1
        assert sorted(rows["concurrent"]["outcomes"]) == ["applied"] + ["duplicate"]*11
        assert rows["unknown_version"]["failed"] == 1
        native = read(d/"native.json")
        assert not native["json"] and native["same_payload"]["acks"] == [True,False]
        assert native["return_modes"]["requeue"]["results"][0]["job"] == "failed:TypeError"
        assert native["return_modes"]["fail"]["results"][-1]["info"]["failed"] == 1
        assert sum(native["return_modes"]["retry"]["results"][-1]["info"].values()) == 0
    assert read(root/"regression/summary.json")["http_pairs"] == 10
    for broker in ("rabbit","kafka"):
        pairs = read(root / "brokers" / broker / "cases.json")
        assert len(pairs) == 2 and {r["producer"] for r in pairs} == {"go","php"}
        for row in pairs:
            a,b = row["first"],row["again"]
            assert a["side"] != b["side"] == row["producer"]
            assert (a["exit"],b["exit"],a["result"],b["result"]) == (-9,0,"applied","duplicate")
            assert a["db"] == b["db"] and a["db"]["effects"] == a["db"]["inbox"] == 1
            if broker == "rabbit":
                assert b["record"]["redelivered"] and row["after"]["ready"] == 0
            else:
                assert row["after"]["committed"] == 1
    rabbit = base/"rabbit/evidence"
    if jobs == "127":
        rabbit /= "go127"
    assert read(rabbit/"summary.json")["passed"] == len(read(rabbit/"cases.json")) == 15
    for mod in ("kafka","scheduler"):
        subprocess.run([sys.executable,lab/mod/"audit.py",base/mod/other],check=True)
    for mod in ("nats","nsq"):
        assert len(read(base/mod/other/"cases.json")) == read(base/mod/other/"summary.json")["checks"] == 12
    assert read(base/"nsq"/other/"summary.json")["callback_exception"] == "logged, then FIN"
    p = read(base/"process"/other/"summary.json")
    assert p["fork_shared"] == p["go_shared"] == p["ipc_sum"] == [2000,2000]
    assert p["go_parent_after_exec"] == [0,0]
    j = read(base/"jobs/evidence"/jobs/"summary.json")
    assert j["observations_verified"] and j["worker613"] == "pass" and j["dag_failure"] == "deadlock, exit 0"
    print(ver, "recorded migration checks passed")

with (base/"fixtures/sources.csv").open(encoding="utf-8-sig") as f:
    sources = list(csv.DictReader(f))
assert len(sources) == 257 and sum(x["结果"]=="一致" for x in sources) == 10
print("247 source files and 10 matching online documents indexed")
