"""Offline negative controls. Mutations exist only in memory."""
from collections import Counter
import copy
from pathlib import Path
import sys

from verify import MS, SEC, check, load


def exercise(root, profile):
    original = load(root / "fault")

    def detect(data):
        return Counter(check(data, profile, True, lambda *args: None))

    before = detect(original)
    if before:
        print("Original evidence has blockers", dict(Counter(k for k, _ in before)))

    def test(name, category, mutate):
        # A previously failing run is not proof that the mutation was caught.
        data = copy.deepcopy(original)
        mutate(data)
        extra = detect(data) - before
        if not any(k == category for k, _ in extra):
            raise RuntimeError(f"{name} was not independently detected as {category}")
        print("DETECTED", name, category)

    def row(data, kind):
        return next(v for v in data["samples"] if v["Body"]["Class"] == kind)

    def forget(data, name, kind):
        key = row(data, kind)["ID"]
        data[name].remove(next(r for r in data[name] if r["ID"] == key))

    def slow(data):
        for v in data["samples"]:
            if v["Phase"] == "r1-resume":
                v["Elapsed"] = 600 * MS

    def late_http(data):
        v = row(data, "timeout")
        v["Elapsed"] = v["Lag"] + SEC + 1

    def drop_tick(data):
        ticks = [r for r in data["front-resources"] if r["Label"] == "tick"]
        for r in ticks[1:3]:
            data["front-resources"].remove(r)

    test("omitted_slot", "coverage", lambda d: d["samples"].pop())
    test("duplicate_remote_request", "receipts", lambda d: d["receipts"].append(d["receipts"][0]))
    test("lost_server_effect", "business", lambda d: forget(d, "executions", "ok"))
    test("wrong_price", "business", lambda d: row(d, "ok")["Body"]["Result"].update(Quote=0))
    test("wrong_timeout_status", "classification", lambda d: next(
        v for v in d["samples"] if v["Phase"] == "r2-fault" and v["Body"]["Class"] == "timeout"
    ).update(Status=502))
    test("empty_pool_sent", "receipts", lambda d: d["receipts"].append(
        dict(ID=row(d, "empty")["ID"], Mode="empty", Trace="", PID=0, At=0)))
    test("dropped_observation", "observation", lambda d: d["phases"][-1]["Stats"]["Drops"].update(QueueFull=1))
    test("lost_metric", "observation", lambda d: d["envelopes"].pop())
    test("lost_job", "queue", lambda d: d["audit"].pop())
    test("backlog_not_cleared", "queue", lambda d: d["phases"][-1]["Stats"]["Jobs"].update(outstanding=1))
    test("no_retention", "retention",
         lambda d: next(e for e in d["events"] if e["Kind"] == "lookup").update(Value="missing"))
    test("goroutine_growth", "resource", lambda d: d["front-resources"][-1].update(Goroutines=1024))
    test("stale_owner", "directory", lambda d: next(e for e in d["events"] if e["Kind"] == "join").update(Value=""))
    test("omitted_drain_probe", "drain",
         lambda d: d["events"].remove(next(e for e in d["events"] if e["Kind"] == "drain503")))
    test("missing_drop_counts", "observation", lambda d: d["phases"][-1]["Stats"].update(Drops={}))
    test("missing_span", "observation", lambda d: d["spans"].pop())
    test("missing_fault_report", "classification", lambda d: forget(d, "reports", "503"))
    test("slow_recovery", "latency", slow)
    test("http_over_1s", "load", late_http)
    test("timer_hole", "resource", drop_tick)
    test("impossible_rss", "resource", lambda d: d["peer-resources"][0].update(HWMKiB=1))
    test("late_lookup", "retention",
         lambda d: next(e for e in d["events"] if e["Kind"] == "lookup").update(Elapsed=4 * SEC))
    test("stale_attempt_parent", "observation",
         lambda d: next(s for s in d["spans"] if s["role"] == "attempt").update(parent=""))
    test("receipt_before_slot", "receipts", lambda d: d["receipts"][0].update(At=0))
    test("wrong_span", "observation",
         lambda d: d["receipts"][0].update(Trace=d["receipts"][0]["Trace"][:36] + "0000000000000001-01"))
    print("Synthetic mutations detected. These are not score samples.")


if __name__ == "__main__":
    exercise(Path(sys.argv[1]), sys.argv[2])
