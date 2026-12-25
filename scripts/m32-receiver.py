"""Capture only synthetic Relay output on loopback and compare SDK semantics."""
import http.server
import json
import pathlib
import sys
import time

folder = pathlib.Path(sys.argv[2])


class Receiver(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        data = self.rfile.read(int(self.headers["Content-Length"]))
        if self.path.split("?")[0].endswith("/envelope/"):
            with (folder / "envelopes").open("ab") as f:
                f.write(json.dumps(data.hex()).encode() + b"\n")
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b"{}")

    def do_GET(self):
        self.send_response(200)
        self.end_headers()


def items():
    path = folder / "envelopes"
    if not path.exists():
        return
    for line in path.read_bytes().splitlines(keepends=True):
        if not line.endswith(b"\n"):
            continue
        raw = bytes.fromhex(json.loads(line))
        if b"do-not-forward" in raw:
            raise ValueError("unredacted exception or HTTP request")
        _, _, raw = raw.partition(b"\n")
        while raw:
            header, _, raw = raw.partition(b"\n")
            if not header:
                continue
            meta = json.loads(header)
            length = meta.get("length", len(raw.split(b"\n", 1)[0]))
            body = json.loads(raw[:length])
            raw = raw[length:].lstrip(b"\n")
            if meta["type"] in ("log", "trace_metric"):
                if meta["item_count"] != len(body["items"]):
                    raise ValueError("incorrect batch size")
                for row in body["items"]:
                    yield meta["type"], row
            else:
                yield meta["type"], body


def verify():
    pairs = {}
    events, transactions, checks = [], [], []
    for kind, row in items():
        if kind == "event":
            events.append(row)
        elif kind == "transaction":
            transactions.append(row)
        elif kind == "check_in":
            checks.append((row["status"], row["check_in_id"]))
        elif kind in ("log", "trace_metric"):
            name = row["body" if kind == "log" else "name"]
            prefix, key = name.split(".", 1)
            attrs = row["attributes"]
            if attrs["sentry.environment"]["value"] != "test" or not row["trace_id"]:
                raise ValueError("missing context")
            if prefix == "hf" and (row["trace_id"] != "1" * 32 or row["span_id"] != "2" * 16):
                raise ValueError("broken framework correlation")
            if (prefix, key) in pairs:
                raise ValueError("duplicate stream item")
            pairs[prefix, key] = (row["level"], row["severity_number"]) if kind == "log" else (row["type"], row["value"])
    if len(pairs) < 8 or not events or len(transactions) < 2 or len(checks) < 2:
        return False
    expected = {"checkout": ("info", 9), "orders": ("counter", 3), "depth": ("gauge", 12.5), "latency": ("distribution", 42.125)}
    if pairs != {(p, k): v for p in ("sdk", "hf") for k, v in expected.items()}:
        raise ValueError("SDK stream mismatch")
    by_name = {tx["transaction"]: tx for tx in transactions}
    if len(events) != 1 or len(transactions) != 2 or set(by_name) != {"orders.create", "/items/{id}"}:
        raise ValueError("missing exception or transaction")
    exception = events[0]["exception"]["values"][0]
    origin = exception["stacktrace"]["frames"][-1]
    if (exception["value"] != "order declined" or events[0]["tags"]["kind"] != "error" or
            not origin["in_app"] or not origin["function"].endswith(".TestLiveSentryRelay") or
            origin["filename"] != "relay_test.go" or origin["lineno"] <= 0):
        raise ValueError("unsafe or missing diagnostic projection")
    print("Relay confirmed bounded summary, original kind and in_app source frame")
    route = by_name["/items/{id}"]
    if (route["contexts"]["trace"]["op"] != "http.server" or route["request"] != {"method": "GET"} or
            route["transaction_info"]["source"] != "route" or
            by_name["orders.create"]["contexts"]["trace"]["op"] != "operation"):
        raise ValueError("unexpected HTTP or generic transaction fields")
    print("Relay confirmed GET /items/{id} with http.server and source route")
    if sorted(s for s, _ in checks) != ["in_progress", "ok"] or checks[0][1] != checks[1][1]:
        raise ValueError("broken check-in pair")
    print("Relay confirmed SDK and framework log + 3 metric types, error, transaction and paired check-ins")
    return True


if sys.argv[1] == "serve":
    http.server.HTTPServer(("127.0.0.1", 18774), Receiver).serve_forever()
elif sys.argv[1] == "verify":
    for _ in range(100):
        if verify():
            break
        time.sleep(0.2)
    else:
        raise SystemExit("incomplete Relay output: " + str([k for k, _ in items()]))
else:
    raise SystemExit("expected serve or verify")
