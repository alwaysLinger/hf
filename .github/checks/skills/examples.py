#!/usr/bin/env python3
"""Run the five HF examples offline with the local Go toolchain and a warm module cache.

Run from a trusted checkout. Review every Go snippet before updating its digest.
Only the commands listed below run, without a shell or a user-provided path.
"""

import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[3]
REFERENCES = ROOT / "skills/hf-assistant/references"
EXAMPLES = {
    "project": [
        "hf new --preset minimal shop example.org/shop",
        "cd shop",
        "hf check .",
        "go test -count=1 -v ./...",
        "hf run app info",
    ],
    "http": [
        "hf describe routes --method POST --json",
        "hf describe routes --method PATCH --json",
        ("modules/app/preview.go", "071dadb3d8ba5d97ef1f2bb5af717e5c2a9d073f120c426a408bd95bb86aa063"),
        ("preview_test.go", "aaf75788be0bc7652f90bd64802ab72a121d5f75b816d17eb02ca46920561104"),
        "hf generate .",
        "hf check .",
        "hf describe routes --method POST --path /preview --json",
        "hf describe routes --method PATCH --path /preview --json",
        "go test -count=1 -v -run '^TestPreview$' .",
    ],
    "database": [
        ("reserve_test.go", "f8a52372c62d42eb53157eb6904327cfc4301e3e7fcde3c91f6d980253c61116"),
        "go test -count=1 -v -run '^TestReserve$' .",
    ],
    "queue": [
        ("retry_test.go", "d956bb6da3753c27c6446f3c99ae71446ec65c8dec3256ee21582acaa2b7ed09"),
        "go test -count=1 -v -run '^TestRetry$' .",
    ],
    "testing": [
        "HF_HTTP_MAX_JSON_BYTES=bad go test -count=1 -v -run '^TestApp$' .",
        "HF_HTTP_MAX_JSON_BYTES=1048576 go test -count=1 -v -run '^TestApp$' .",
        ("orders_test.go", "b8281d2f6b3c025900f1156512fb2cb9c05b164d9e5bf2523abad150a3850e8f"),
        "go test -count=1 -v -run '^TestOrderFactory$' .",
    ],
}


def read_example(topic, steps):
    path = REFERENCES / f"example-{topic}.md"
    if path.resolve() != path or not path.is_file():
        raise SystemExit(f"{path}: expected a regular file within the catalog")
    doc = path.read_text(encoding="utf-8")
    blocks = re.findall(r"^```(sh|go)\n(.*?)^```$", doc, re.MULTILINE | re.DOTALL)
    if doc.count("```") != len(blocks) * 2:
        raise SystemExit(f"{path}: malformed or unsupported code fence")
    items = []
    for language, body in blocks:
        if language == "sh":
            items.extend(("sh", line) for line in body.splitlines())
        else:
            items.append(("go", body))
    if len(items) != len(steps):
        raise SystemExit(f"{path}: expected {len(steps)} steps, got {len(items)}")
    files = {}
    for step, (language, body) in zip(steps, items):
        if isinstance(step, str):
            if language != "sh" or body != step:
                raise SystemExit(f"{path}: expected the reviewed command {step!r}")
        else:
            name, digest = step
            if language != "go" or hashlib.sha256(body.encode()).hexdigest() != digest:
                raise SystemExit(f"{path}: review the Go snippet for {name} before running it")
            files[name] = body
    return files


def run(args, cwd, env, status=0):
    print("+", shlex.join(args), flush=True)
    result = subprocess.run(args, cwd=cwd, env=env, stdin=subprocess.DEVNULL,
                            stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    if result.returncode != status:
        raise SystemExit(f"exit {result.returncode}, expected {status}\n{result.stdout}")
    return result.stdout


def check_command(command, cwd, env):
    args = shlex.split(command)
    if args[0].startswith("HF_HTTP_MAX_JSON_BYTES="):
        key, value = args.pop(0).split("=", 1)
        env = {**env, key: value}
        print(f"{key}={value}")
    failure = env.get("HF_HTTP_MAX_JSON_BYTES") == "bad"
    output = run(args, cwd, env, status=1 if failure else 0)
    if args[:2] == ["go", "test"]:
        name = args[args.index("-run") + 1].strip("^$") if "-run" in args else "TestApp"
        outcome = "FAIL" if failure else "PASS"
        if (output.splitlines().count("=== RUN   " + name) != 1
                or output.count(f"--- {outcome}: {name} (") != 1 or "--- SKIP:" in output):
            raise SystemExit(f"expected {outcome} for {name} with no skips\n{output}")
        if failure and "HF_HTTP_MAX_JSON_BYTES must be a positive integer" not in output:
            raise SystemExit(f"unexpected failure for {name}\n{output}")
        print(outcome, name, "(expected configuration error)" if failure else "")
    elif command == "hf run app info":
        if output.strip() != "name=app-local env=local features=http":
            raise SystemExit(f"unexpected application configuration\n{output}")
    elif args[:3] == ["hf", "describe", "routes"]:
        routes = [(row["method"], row["path"]) for row in json.loads(output)]
        if routes != ([(args[args.index("--method") + 1], "/preview")] if "--path" in args else []):
            raise SystemExit(f"unexpected routes\n{output}")


def main():
    # Validate every page before building, writing or running any example.
    sources = {topic: read_example(topic, steps) for topic, steps in EXAMPLES.items()}
    env = {k: v for k, v in os.environ.items() if not k.startswith("HF_")}
    env.update(GOENV="off", GOFLAGS="", GOWORK="off", GOTOOLCHAIN="local",
               GOPROXY="off", GONOPROXY="none", GOVCS="*:off", GOSUMDB="off")
    with tempfile.TemporaryDirectory(prefix="hf-examples-") as work:
        cwd = Path(work).resolve()
        print(run(["go", "version"], ROOT, env).strip())
        run(["go", "build", "-mod=readonly", "-o", str(cwd / "hf"), "./cmd/hf"], ROOT, env)
        env["PATH"] = str(cwd) + os.pathsep + env["PATH"]
        for topic, steps in EXAMPLES.items():
            for step in steps:
                if step == "cd shop":
                    cwd = cwd / "shop"
                elif isinstance(step, str):
                    check_command(step, cwd, env)
                else:
                    name, _ = step
                    with (cwd / name).open("x", encoding="utf-8") as target:
                        target.write(sources[topic][name])
            print(f"PASS example-{topic}.md")


if __name__ == "__main__":
    main()
