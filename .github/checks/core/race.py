"""Report slow top-level tests without putting test output in the Actions summary."""
from collections import Counter, defaultdict
import io
import json
import os
import re
import subprocess
import sys
import time


def report(events, suite, summary):
    start = time.monotonic()
    packages, tests = [], []
    results = Counter()
    output = defaultdict(list)
    for line in events:
        event = json.loads(line)
        action, package, test = event["Action"], event.get("Package", ""), event.get("Test")
        if action in ("output", "build-output"):
            # Like the plain go test output, retain the diagnostics of failing tests.
            if test:
                output[package, test].append(event["Output"])
            else:
                print(event["Output"], end="", flush=True)
        if action not in ("pass", "skip", "fail"):
            continue
        if test:
            lines = output.pop((package, test), [])
            if action == "fail":
                print("".join(lines), end="", flush=True)
            if "/" in test:
                continue
            results[action] += 1
        if action == "skip":
            continue
        name = package + ("." + test if test else "")
        if re.fullmatch(r"[a-zA-Z0-9_./-]+", name):
            (tests if test else packages).append((event["Elapsed"], name))

    print(f"### {suite} race tests ({time.monotonic() - start:.1f} s)", file=summary)
    print(f"Top-level tests: {results['pass']} passed, {results['skip']} skipped, "
          f"{results['fail']} failed.", file=summary)
    for label, rows, limit in (("Packages", packages, 5), ("Tests", tests, 10)):
        print(f"\n{label} by elapsed time\n\n```", file=summary)
        for seconds, name in sorted(rows, reverse=True)[:limit]:
            print(f"{seconds:8.2f}s  {name}", file=summary)
        print("```", file=summary)


def main(suite, *packages):
    cmd = ["go", "test", "-race", "-count=1", "-timeout=20m"]
    path = os.getenv("GITHUB_STEP_SUMMARY")
    if not path:
        os.execvp("go", [*cmd, *packages])
    summary = io.StringIO()
    with subprocess.Popen([*cmd, "-json", *packages], stdout=subprocess.PIPE) as proc:
        report(proc.stdout, suite, summary)
        status = proc.wait()
    if status:
        print(f"**go test failed (exit {status}).**", file=summary)
    print(summary.getvalue(), end="")
    with open(path, "a") as file:
        file.write(summary.getvalue())
    return status


if __name__ == "__main__":
    sys.exit(main(*sys.argv[1:]))
