"""Additional capture integrity checks for new runs. No phase or timing exclusions."""
from collections import Counter
import json
from pathlib import Path
import sys

from verify import MS, UNSENT, ids


def check(root):
    def read(name):
        return [json.loads(line) for line in (root / (name + ".jsonl")).read_text().splitlines()]

    def require(ok, msg):
        if not ok:
            raise ValueError(f"{root.name} incomplete trace: {msg}")

    samples = read("samples")
    sent = [s for s in samples if s["Error"] not in UNSENT]
    receipts = read("receipts")
    gateway = read("gateway")
    require(ids(gateway) == Counter({s["ID"]: 2 for s in sent}), "gateway")
    peer = ids(read("peer-wire"))
    require(Counter({key[:-7]: n for key, n in peer.items() if key.endswith(" finish")}) == ids(receipts),
            "handler completions")
    require(Counter({key[:-8]: n for key, n in peer.items() if key.endswith(" execute")}) == ids(read("executions")),
            "handler executions")
    http = Counter((s["ID"], f"00-{int(s['ID'][3:]):032x}-0000000000000001-01") for s in sent)
    rpc = Counter((r["ID"], r["Trace"]) for r in receipts if r["Mode"] != "drain")
    for name, expected in (("http-wire", http), ("rpc-wire", rpc)):
        rows = read(name)
        # WroteRequest may run asynchronously. Never infer transport order from file order.
        require(all(r["Deadline"] > 0 and r["At"] > 0 for r in rows), name + " clocks")
        for label, events in (("start", {"begin"}), ("write", {"write"}), ("end", {"headers", "error"})):
            actual = Counter((r["ID"], r["Trace"]) for r in rows if r["Event"].split()[0] in events)
            require(actual == expected, name + " " + label)
    print(root.name, "HTTP", sum(http.values()), "RPC", sum(rpc.values()), "peer cancellations",
          sum(n for k, n in peer.items() if k.endswith(" cancel")))
    phases = read("phases")
    for before, after in zip(phases, phases[1:]):
        if after["Name"].endswith("resume") and before["Fault"]:
            failures = [s for s in sent if s["Phase"] == before["Name"] and s["Body"]["Class"] == before["Fault"]]
            if failures:
                last = max(s["Plan"] + s["Elapsed"] for s in failures)
                print(after["Name"], "end_to_trigger_ms", round((after["Trigger"] - before["End"]) / MS, 3),
                      "last_error_to_start_ms", round((after["Start"] - last) / MS, 3))


if __name__ == "__main__":
    for arm in ("control", "fault"):
        check(Path(sys.argv[1]) / arm)
