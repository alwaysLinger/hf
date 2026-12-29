"""Run both HTTP fixtures, or a new Go server against an archived PHP run."""
import argparse
import email.parser
import hashlib
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import tempfile
import time

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent / "verify"))
from host import AUTOLOAD, PHP_FLAGS, ROOT, prepare_php, server
from requestcases import accepted, cases, expected, registration


def check(test, message):
    if not test:
        raise ValueError(message)


def save(path, data):
    path.write_text(json.dumps(data, ensure_ascii=False, indent=2, allow_nan=False) + "\n", encoding="utf-8")


def load(path):
    return json.loads(path.read_text(encoding="utf-8"))


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def run(command, data=None):
    return subprocess.check_output(command, cwd=ROOT, input=data, timeout=240, text=True)


def sources():
    # Only the M1 server and cache configuration survive the lab override.
    files = list((HERE/"php").rglob("*.php")) + [HERE/"register.php", ROOT/"verify/host.py"]
    files += [ROOT/"verify/php/config/autoload"/f for f in ("server.php", "cache.php")]
    files += [ROOT/"verify/php-runtime"/f for f in ("composer.lock", "composer.json")]
    return {str(f.relative_to(ROOT)): sha(f) for f in sorted(files)}


def prepare(target):
    app = prepare_php(target)
    shutil.rmtree(app/"app")
    for name in ("dependencies.php", "greeting.php"):
        (app/"config/autoload"/name).unlink()
    shutil.copytree(HERE/"php", app, dirs_exist_ok=True)
    return app


def request(port, name, trace_id=None):
    # Read through TCP EOF. A HEAD body must not be hidden by a client library.
    spec = cases[name]
    body = spec["body"].encode()
    lines = [f'{spec["method"]} {spec["path"]} HTTP/1.1', f"Host: 127.0.0.1:{port}",
             "Connection: close", f"X-Id: {trace_id or name}", f"Content-Length: {len(body)}"]
    for key, field in [("X-Mode","mode"), ("X-Key","key"), ("Content-Type","media")]:
        if spec[field]:
            lines.append(f"{key}: {spec[field]}")
    req = ("\r\n".join(lines)+"\r\n\r\n").encode("ascii") + body
    with socket.create_connection(("127.0.0.1", port), 6) as conn:
        conn.sendall(req)
        data = bytearray()
        while chunk := conn.recv(8192):
            data.extend(chunk)
    head, payload = bytes(data).split(b"\r\n\r\n", 1)
    status, rest = head.split(b"\r\n", 1)
    headers = email.parser.BytesHeaderParser().parsebytes(rest+b"\r\n\r\n")
    check("Transfer-Encoding" not in headers, "fixture expects unchunked responses")
    if "Content-Length" in headers and spec["method"] != "HEAD":
        check(len(payload) == int(headers["Content-Length"]), "truncated response: "+name)
    return {"status": int(status.split()[1]), "headers": list(headers.items()),
            "body": payload.decode(), "steps": []}


def fatal_handled(app, trace, log):
    # A regular server context requires a healthy host. Reproduce this failure
    # in its own process, with an explicit exit and diagnostic check instead.
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        port = s.getsockname()[1]
    env = dict(os.environ, PORT=str(port), TRACE_FILE=str(trace), APP_ENV="dev", SCAN_CACHEABLE="false")
    with log.open("wb") as output, subprocess.Popen(
        PHP_FLAGS+["bin/hyperf.php","start"], cwd=app, env=env,
        stderr=subprocess.STDOUT, stdout=output,
    ) as proc:
        try:
            for _ in range(400):
                if proc.poll() is not None:
                    raise RuntimeError(log.read_text()[-1200:])
                try:
                    with socket.create_connection(("127.0.0.1", port), 0.3):
                        break
                except OSError:
                    time.sleep(.05)
            else:
                raise RuntimeError("no listener on isolated PHP host")
            obs = request(port, "fail_handled")
            result = proc.wait(timeout=6)
        finally:
            if proc.poll() is None:
                proc.kill()
                proc.wait()
    diagnostic = log.read_text().replace(str(app), "<app>")
    check(result != 0 and "Fatal error: Uncaught DomainException: handled" in diagnostic,
          "recheck PHP handled callback failure: " + diagnostic[-1500:])
    return obs, {"exit": result, "diagnostic": diagnostic[diagnostic.index("Fatal error:"):].splitlines()[:10]}


def collect(wd, command, side):
    trace = wd/f"{side}.ndjson"
    log = wd/f"{side}.log"
    php = side == "php"
    records = {}
    with server(command, wd, trace, log) as port:
        for name in cases:
            if php and name == "fail_handled":
                continue
            records[name] = request(port, name)
        if not php:
            # Prove that the Go process continues to answer after Handled fails.
            followup = request(port, "outside", "after_handled")
            check(followup["status"] == 200 and followup["body"] == "/outside|-|-",
                  "Go host unhealthy after handled failure")
        last = "after_parse_error" if php else "after_handled"
        for _ in range(100):
            if trace.exists() and any(last in line and "terminated" in line for line in trace.read_text().splitlines()):
                break
            time.sleep(.01)
    host = {"exit": int(trace.with_suffix(".exit").read_text())}
    diagnostic = log.read_text()
    check("DATA RACE" not in diagnostic and "ThreadSanitizer" not in diagnostic, diagnostic[-2000:])
    if php:
        records["fail_handled"], host["handled"] = fatal_handled(wd, trace, wd/"fatal.log")
    else:
        host["after_handled"] = followup
    for line in trace.read_text().splitlines():
        key, step = json.loads(line)
        if not php and key == "after_handled":
            followup["steps"].append(step)
        else:
            check(key in records, "unrecognised trace id: " + str(key))
            records[key]["steps"].append(step)
    if not php:
        check(project(followup) == expected["go"]["outside"], "failed Go follow-up")
    return {"http": records, "host": host}


def project(raw):
    headers = [(k.lower(), v) for k, v in raw["headers"]]
    return {"status": raw["status"], "body": raw["body"], "steps": raw["steps"],
            "layers": [v for k,v in headers if k == "x-layer"],
            "json": ("content-type","application/json") in headers}


def compare(out, offline):
    out.mkdir(parents=True, exist_ok=False)
    inputs = {"http": cases, "registration": registration}
    save(out/"inputs.json", inputs)
    save(out/"php-sources.json", sources())
    save(out/"expected.json", {**expected, "registration_accepted": sorted(accepted)})
    specs = json.dumps(registration)
    with tempfile.TemporaryDirectory() as tmp:
        temp = Path(tmp).resolve()
        if offline:
            for filename in ("inputs.json", "php-sources.json"):
                check((out/filename).read_bytes() == (offline/filename).read_bytes(), filename+" changed")
            check(load(offline/"summary.json")["php_origin"] == "live", "need a live PHP archive")
            check(sha(offline/"php.json") == load(offline/"summary.json")["php_sha256"], "PHP record changed")
            php = load(offline/"php.json")
        else:
            app = prepare(temp/"php")
            php = collect(app, PHP_FLAGS+["bin/hyperf.php", "start"], "php")
            php["registration"] = json.loads(run(PHP_FLAGS+[str(HERE/"register.php"),AUTOLOAD], specs))
            php["versions"] = json.loads(run(PHP_FLAGS+["-r", r'''
                require $argv[1]; $v = ["php"=>PHP_VERSION,"swoole"=>SWOOLE_VERSION];
                foreach (["hyperf/http-server","hyperf/http-message","hyperf/event","nikic/fast-route"] as $p) {
                    $v[$p] = Composer\InstalledVersions::getPrettyVersion($p);
                } echo json_encode($v);''', AUTOLOAD]))
            check(php["versions"]["hyperf/http-server"].lstrip("v") == "3.2.9", "unexpected PHP server")
        save(out/"php.json", php)
        binary = temp/"app"
        run(["go", "build", "-buildvcs=false", "-race", "-o", str(binary), "./requestlab/cmd/server"])
        go = collect(temp, [str(binary)], "go")
        go["registration"] = json.loads(run(["go", "run", "-buildvcs=false", "./requestlab/cmd/routes"], specs))
        go["version"] = run(["go", "version"]).strip()
        save(out/"go.json", go)

    observations = {"php": php, "go": go}
    errors = {}
    for side, data in observations.items():
        check(list(data["http"]) == list(cases), "missing or reordered HTTP samples: "+side)
        check(set(data["registration"]) == set(registration), "missing registration samples: "+side)
        for name, record in data["registration"].items():
            if record["ok"] is not (name in accepted):
                errors.setdefault("register/"+name, {})[side] = record
        for name, raw in data["http"].items():
            value = project(raw)
            if value != expected[side][name]:
                errors.setdefault(name, {})[side] = value
    deltas = {name: {side: project(data["http"][name]) for side, data in observations.items()}
              for name in cases if project(php["http"][name]) != project(go["http"][name])}
    save(out/"differences.json", deltas)
    save(out/"unexpected.json", errors)
    summary = {"cases": len(cases), "matched": len(cases)-len(deltas),
               "expected_differences": len(set(deltas) - set(errors)),
               "unexpected_mismatches": len(errors), "registration": len(registration),
               "php_origin": "saved" if offline else "live", "php_sha256": sha(out/"php.json")}
    save(out/"summary.json", summary)
    print("requestlab", json.dumps(summary))
    check(not errors, "unexpected observations: " + ", ".join(errors))


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    ap.add_argument("output", type=Path)
    ap.add_argument("--offline", type=Path, metavar="LIVE_RESULT")
    args = ap.parse_args()
    compare(args.output.resolve(), args.offline.resolve() if args.offline else None)
