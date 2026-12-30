"""Recompute both loopback arms, without using the runner's summaries."""
from collections import Counter, defaultdict
import json
import math
from pathlib import Path
import re
import sys

MS = 1_000_000
SEC = 1000 * MS
COUNTS = {"ok": 1, "503": 2, "timeout": 1, "open": 0, "empty": 0}
STATUS = {"ok": 200, "503": 502, "timeout": 504, "open": 503, "empty": 503}
UNSENT = {"slot missed", "concurrency cap"}
SPAN_ID = re.compile(r"[0-9a-f]{16}-01")
FILES = ("events samples phases receipts executions envelopes audit confirmed "
         "spans reports front-resources peer-resources").split()


def load(root):
    return {k: [json.loads(line) for line in (root / (k + ".jsonl")).read_text().splitlines()]
            for k in FILES}


def quantile(values, p):
    return sorted(values)[(len(values) * p - 1) // 100] if values else math.inf


def ids(rows, key="ID"):
    return Counter(r[key] for r in rows)


def rid(i):
    return f"req{i:05d}"


def plan(profile, fault):
    if profile not in ("score", "rehearse"):
        raise ValueError("invalid profile")
    yield "warm", 125, ""
    for i in range(1, 4 if profile == "score" else 3):
        prefix = f"r{i}-"
        yield prefix + "healthy", 125, ""
        yield prefix + "fault", 50, ("timeout" if i == 2 else "503") if fault else ""
        yield prefix + "resume", 250, ""
        yield prefix + "drain", 50, "empty" if fault else ""
        yield prefix + "restart", 250, ""


def finish(event):
    return event["At"] + event["Elapsed"]


def processes(events, arm, profile, rounds, raw, test):
    done, = events["complete"]
    test(done["URL"] == arm and done["Value"] == profile and 0 < done["Elapsed"] <= 180 * SEC,
         "process", "completion or arm hard limit")
    starts = events["start"]
    front, = [r["PID"] for r in starts if r["Value"] == "front"]
    peers = [r for r in starts if r["Value"] == "peer"]
    joins, exits = events["join"], {r["PID"]: r for r in events["exit"]}
    n = rounds + 1 if arm == "fault" else 1
    test(len(peers) == len(joins) == len(events["withdraw"]) == n
         and len(starts) == len(exits) == n + 1 and ids(events["exit"], "PID") == ids(starts, "PID"),
         "process", "PID accounting")
    windows = {}
    for start in starts:
        pid = start["PID"]
        stop = exits[pid]
        test(pid > 0 and start["URL"] == stop["URL"]
             and done["At"] <= start["At"] < finish(start) < stop["At"] < finish(stop) <= finish(done),
             "process", f"lifetime {pid}")
        windows[pid] = start, stop
    for kind in ("start", "join", "withdraw", "exit"):
        test(all(0 <= r["Elapsed"] <= 5 * SEC for r in events[kind]), "process", kind + " exceeded 5s")
    test(len({r["Value"] for r in joins}) == n and all(r["Value"] for r in joins)
         and len({r["URL"] for r in joins}) == n, "directory", "new marker and listener")
    for join, peer, remove in zip(joins, peers, events["withdraw"]):
        test(join["PID"] == peer["PID"] == remove["PID"] and join["URL"] == peer["URL"] + "/rpc"
             and remove["URL"] == peer["URL"] and join["At"] <= peer["At"]
             and finish(peer) <= finish(join) < remove["At"] <= finish(remove) <= exits[peer["PID"]]["At"],
             "directory", "agent ID, address, withdrawal")
    probes = events["drain503"]
    test([r["PID"] for r in probes] == [p["PID"] for p in peers[:-1]], "drain", "direct drain probes")
    for probe in probes:
        pid = probe["PID"]
        rows = raw.pop(probe["Value"], [])
        test(probe["Value"] == f"drain-{pid}" and len(rows) == 1 and rows[0]["Mode"] == "drain"
             and rows[0]["PID"] == pid and probe["At"] <= rows[0]["At"] <= finish(probe),
             "drain", "probe misattributed")
    return front, windows


def resources(role, rows, windows, markers, test, emit):
    marks = Counter((x["Label"], x["PID"]) for x in rows if x["Label"] != "tick")
    test(marks == Counter(markers.items()), "resource", role + " marker ownership")
    for x in rows:
        start, stop = windows[x["PID"]]
        test(x["Role"] == role == start["Value"] and start["At"] <= x["At"] <= finish(stop)
             and 0 < x["RSSKiB"] <= x["HWMKiB"] and x["Goroutines"] > 0 and x["TCP"] >= 0,
             "resource", f"{role} invalid sample {x['At']}")
    for pid, (start, stop) in windows.items():
        if start["Value"] != role:
            continue
        ticks = [x["At"] for x in rows if x["PID"] == pid and x["Label"] == "tick"]
        ready, signal = finish(start), stop["At"]
        test(len(ticks) >= max(1, (signal - ready) // SEC)
             and ticks[0] - ready < 2 * SEC and signal - ticks[-1] < 2 * SEC
             and all(0 < b - a < 2 * SEC for a, b in zip(ticks, ticks[1:])),
             "resource", f"{role} timer coverage {pid}")
    base = next((x for x in rows if x["Label"] == "stable"), None)
    if not base:
        return  # Missing marker already failed.
    for key, limit, margin in (("RSSKiB", 128 * 1024, 32 * 1024), ("Goroutines", 128, 12), ("TCP", 64, 8)):
        peak = max(x["HWMKiB" if key == "RSSKiB" else key] for x in rows)
        delta = [x[key] - base[key] for x in rows if x["Label"].endswith("-stable")]
        emit(f"{role} {key} peak={peak} baseline={base[key]} stable_delta={delta}")
        test(0 < peak <= limit, "resource", f"{role} {key} peak={peak}")
        test(all(d <= margin for d in delta), "resource", f"{role} {key} stable_delta={delta}")


def trace_ok(i, spans, receipts, attempts, success):
    clients = [s for s in spans if s["role"] == "client"]
    tries = [s for s in spans if s["role"] == "attempt"]
    if len(clients) != 1 or len(tries) != attempts or len(spans) != attempts + 1:
        return False
    client = clients[0]
    prefix = f"00-{i:032x}-"
    root = prefix + "0000000000000001-01"
    return (client["parent"] == root and len({s["trace"] for s in spans} | {root}) == len(spans) + 1
            and all(s["trace"].startswith(prefix) and SPAN_ID.fullmatch(s["trace"][len(prefix):])
                    and s["trace"] != prefix + "0000000000000000-01"
                    and s["method"] == "catalog.read" and 0 <= s["micros"] <= client["micros"]
                    and s["outcome"] == ("ok" if success else "error") for s in spans)
            and all(s["parent"] == client["trace"] for s in tries)
            and [s["trace"] for s in tries] == [r["Trace"] for r in receipts])


def check(data, profile, fault, emit=print):
    issues = []

    def test(ok, category, detail):
        if not ok:
            issues.append((category, detail))

    def match(actual, wanted, category, detail):
        for key in sorted(actual.keys() | wanted.keys()):
            test(actual[key] == wanted[key], category,
                 f"{detail} {key} actual={actual[key]} expected={wanted[key]}")

    def group(name, key):
        result = defaultdict(list)
        for row in data[name]:
            result[row[key]].append(row)
        return result

    arm = "fault" if fault else "control"
    steps = list(plan(profile, fault))
    rounds = 3 if profile == "score" else 2
    total = sum(n for _, n, _ in steps)
    expected = [rid(i) for i in range(1, total + 1)]
    test([(s["Name"], s["N"], s["Fault"]) for s in data["phases"]] == steps, "coverage", "phase plan")
    test(ids(data["samples"]) == Counter(expected), "coverage", "request set")
    points = {r["ID"]: r for r in data["samples"]}
    # Every slot is required. An explicit non-send fails the load gate but
    # cannot independently lose an envelope, RPC span or queue callback.
    sent = {key for key, v in points.items() if v["Error"] not in UNSENT}
    raw = group("receipts", "ID")
    spans = group("spans", "request_id")
    events = group("events", "Kind")
    front, windows = processes(events, arm, profile, rounds, raw, test)
    test(raw.keys() <= sent, "receipts", "unexpected remote ID")
    test(spans.keys() == sent, "observation", "span request set")
    match(ids(data["envelopes"]), Counter(f"{int(k[3:]):032x}" for k in sent), "observation", "Sentry metric")
    orders = Counter(k for k in sent if k.endswith("0"))
    for k in ("audit", "confirmed"):
        match(ids(data[k]), orders, "queue", k + " IDs")
    ack = {r["ID"]: r["At"] for r in data["confirmed"]}
    for r in data["audit"]:
        key = r["ID"]
        test(key in sent and points[key]["Plan"] <= r["At"] <= ack.get(key, 0) <= windows[front][1]["At"],
             "queue", key + " audit and confirmation")
    looks = events["lookup"]
    test(len(looks) == 2 * rounds, "retention", "missing or extra probes")

    index, calls, failed, delivered = 1, 0, 0, 0
    successes = {}
    firsts, backlogs, pending = [], [], []
    prior_end = 0
    peer_index = 0
    markers = {}
    for s, (name, n, kind) in zip(data["phases"], steps):
        seq = range(index, index + n)
        samples = [points[rid(i)] for i in seq if rid(i) in points]
        test(s["Start"] >= prior_end and s["End"] - s["Start"] >= n * 40 * MS
             and s["First"] == index and len(samples) == n, "coverage", name + " order/count")
        pid = s["Peer"]
        if fault and name.endswith("restart"):
            peer_index += 1
        join = events["join"][peer_index]
        test(pid == join["PID"] and finish(join) <= s["Start"] and
             all(finish(windows[p][0]) <= s["Start"] <= s["End"] <= windows[p][1]["At"] for p in (pid, front)),
             "directory", name + " wrong peer or lifetime")
        markers[name] = pid
        if name == "warm":
            markers["stable"] = pid
        elif name.endswith("restart"):
            markers[name.replace("restart", "stable")] = pid

        classes = Counter()
        lag, lat, valid, completed = [], [], [], []
        phase_receipts = 0
        for v in samples:
            key = v["ID"]
            i = int(key[3:])
            lag.append(v["Lag"])
            test(v["Phase"] == name and v["Plan"] == s["Start"] + (i - index) * 40 * MS,
                 "load", key + " planned slot")
            lat.append(v["Elapsed"])
            if key not in sent:
                test(False, "load", f"{key} {v['Error']}")
                continue
            delivered += 1
            begin = v["Plan"] + v["Lag"]
            end = v["Plan"] + v["Elapsed"]
            test(not v["Error"] and v["Lag"] >= 0 and 0 < end - begin <= SEC and end <= s["End"],
                 "load", key + " HTTP delivery or deadline")
            body = v["Body"]
            label = body["Class"]
            classes[label] += 1
            test(body["ID"] == key and label in STATUS and v["Status"] == STATUS.get(label),
                 "classification", key + " HTTP/class")
            ok = label == "ok"
            if ok:
                result = {"ID": key, "Quote": 731, "PID": pid}
                successes[key] = pid
                valid.append(v["Elapsed"])
                completed.append(end)
            else:
                result = {"ID": "", "Quote": 0, "PID": 0}
            test(body["Result"] == result, "business", key + " response")
            records = raw[key]
            attempts = COUNTS.get(label, 0)
            phase_receipts += len(records)
            test(len(records) == attempts and all(
                r["PID"] == pid and r["Mode"] == label and begin <= r["At"] <= end for r in records),
                "receipts", key + " actual count/mode/time/PID")
            test(trace_ok(i, spans[key], records, attempts, ok), "observation", key + " span/attempt trace")
            calls += 1 + attempts
            if not ok:
                failed += 1 + attempts

        stats = s["Stats"]
        test(stats["Sent"] == delivered, "observation", name + " sent count")
        expected_drops = dict.fromkeys("Invalid QueueFull Encoding RateLimited Transport Rejected Canceled Closed".split(), 0)
        test(stats["Dropped"] == 0 and stats["Drops"] == expected_drops, "observation", name + " drops")
        test(stats["Calls"] == calls and stats["Errors"] == failed and stats["Ring"] == min(128, calls),
             "observation", name + " recorder count/errors/retained spans")
        backlog = [rid(i) for i in seq if rid(i) in orders] if kind else []
        test(len(backlog) == (5 if kind else 0) and stats["Jobs"] == dict(outstanding=len(backlog), due=len(backlog), dead=0),
             "queue", name + " unexpected backlog or dead jobs")
        test(quantile(lag, 99) <= 20 * MS and max(lag, default=math.inf) <= 100 * MS,
             "load", name + " scheduling delay")
        recovering = fault and name.endswith(("resume", "restart"))
        if kind in ("503", "timeout"):
            test(set(classes) == {kind, "open"}, "classification", name + " fault outcomes")
        elif kind == "empty":
            test(set(classes) <= {"empty"}, "drain", name + " leaked traffic")
        elif recovering:
            test(set(classes) <= {"ok", "open"} and len(valid) >= math.ceil(.96 * n)
                 and all(v["Body"]["Class"] == "ok" for v in samples[-n//2:]), "recovery", name + " success")
        else:
            test(set(classes) <= {"ok"}, "business", name + " unexpected response")
        if not kind and name != "warm":
            for group_name, values in (("all", lat), ("ok", valid)):
                p95, p99 = quantile(values, 95), quantile(values, 99)
                test(p95 <= 100 * MS and p99 <= 250 * MS, "latency",
                     f"{name} {group_name} p95/p99={p95}/{p99}ns")
        if recovering:
            trigger = s["Trigger"]
            test(prior_end <= trigger <= s["Start"], "recovery", name + " trigger timestamp")
            first = min(completed, default=math.inf) - trigger
            firsts.append(first)
            test(0 <= first <= 600 * MS, "recovery", name + " first success")
            elapsed = [ack.get(key, 0) - trigger for key in pending]
            test(len(elapsed) == 5 and all(0 <= t <= 2 * SEC for t in elapsed), "queue", name + " backlog clearance")
            backlogs.append(max(elapsed) if len(elapsed) == 5 and min(elapsed) >= 0 else math.inf)
        pending = backlog
        if name.endswith("healthy"):
            probe = rid(index + (-index) % 10)
            seen = [x for x in looks if x["URL"] == probe]
            if probe in sent:
                at = ack.get(probe, 0)
                test([x["Value"] for x in seen] == ["done", "missing"]
                     and all(x["PID"] == front and x["Elapsed"] > 0 for x in seen)
                     and at <= seen[0]["At"] < finish(seen[0]) < at + 3 * SEC
                     and at + 3 * SEC <= seen[1]["At"] < finish(seen[1]) <= at + 4 * SEC,
                     "retention", probe + " record lifetime")
        emit(f"{name} n={n} sent={sum(classes.values())} success={len(valid)}/{n} outcomes={dict(classes)} "
             f"all_p95/p99_ms={quantile(lat, 95)/MS:.3f}/{quantile(lat, 99)/MS:.3f} "
             f"ok_p95/p99_ms={quantile(valid, 95)/MS:.3f}/{quantile(valid, 99)/MS:.3f} "
             f"lag_p99/max_ms={quantile(lag, 99)/MS:.3f}/{max(lag, default=math.inf)/MS:.3f} "
             f"receipts={phase_receipts} backlog={stats['Jobs']['outstanding']} dropped={stats['Dropped']}")
        index += n
        prior_end = s["End"]

    match(ids(data["executions"]), Counter(successes.keys()), "business", "server execution")
    test(all(r["Quote"] == 731 and r["PID"] == successes.get(r["ID"]) for r in data["executions"]),
         "business", "server effects")
    match(ids(data["reports"]), Counter(k for k in sent if 500 <= points[k]["Status"] <= 599),
          "classification", "HTTP fault report")
    test(all(r["Role"] == "http" and r["Kind"] == "error" for r in data["reports"]),
         "classification", "unexpected HTTP fault role or kind")
    emit(f"{arm} sent={delivered}/{total} receipts={sum(map(len, raw.values()))} controls={len(events['drain503'])} "
         f"executions={len(data['executions'])} jobs_confirmed={len(data['confirmed'])}/{len(orders)} "
         f"sentry={len(data['envelopes'])} spans={len(data['spans'])} http_reports={len(data['reports'])}")
    if fault:
        emit(f"first_ms={[round(v/MS, 3) for v in firsts]} descriptive_p95/p99_ms="
             f"{quantile(firsts, 95)/MS:.3f}/{quantile(firsts, 99)/MS:.3f} "
             f"cleared_ms={[round(v/MS, 3) for v in backlogs]}")
    resources("peer", data["peer-resources"], windows, markers, test, emit)
    resources("front", data["front-resources"], windows, dict.fromkeys(markers, front), test, emit)
    return issues


def run(root, profile):
    failed, arms = [], []
    for arm in ("control", "fault"):
        print("==", profile, arm, "==")
        data = load(root / arm)
        for category, detail in check(data, profile, arm == "fault"):
            failed.append((category, arm + " " + detail))
        arms.append(next(e for e in data["events"] if e["Kind"] == "complete"))
    control, fault = arms
    if not (finish(control) <= fault["At"] and finish(fault) - control["At"] <= 420 * SEC):
        failed.append(("process", "arm order or total duration"))
    if failed:
        print("BLOCKED", dict(Counter(k for k, _ in failed)))
        for k, v in failed[:40]:
            print(k, v)
        return 1
    print("SCORE PASS" if profile == "score" else "NON-SCORING rehearsal checks passed")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(run(Path(sys.argv[1]), sys.argv[2]))
    except (OSError, IndexError, KeyError, TypeError, ValueError, StopIteration) as exc:
        print(f"INCOMPLETE: {exc}", file=sys.stderr)
        sys.exit(2)
