"""Check required outcomes and report timings without raw output in the summary."""
from collections import Counter, defaultdict
import io
import json
import os
import re
import subprocess
import sys
import time

import support


def required_tests():
    # Share the offline release contract. Live and separate suites have
    # their own environments and must not be counted as covered here.
    return support.required(support.review(definitions=False)["core"] | support.BEHAVIOR.keys())


def report(events, suite, summary, required, targets):
    start = time.monotonic()
    # Explicit packages still require their results if the stream is empty
    # or the selected package was accidentally built under a new module path.
    full = "./..." in targets
    seen = {arg.removeprefix("./").rstrip("/") for arg in targets}
    packages, tests = [], []
    results = Counter()
    output = defaultdict(list)
    invalid, completed = set(), Counter()
    starts, passes = Counter(), Counter()
    build_failed = False
    for line in events:
        event = json.loads(line)
        action, package, test = event["Action"], event.get("Package", ""), event.get("Test")
        if action == "build-fail" or event.get("FailedBuild"):
            build_failed = True
        path = support.framework_package(event)
        if path:
            seen.add(path)
            if not test and action == "pass":
                completed[path] += 1
            case = f"{path}:{test}"
            if case in required:
                if action == "run":
                    starts[case] += 1
                elif action == "pass":
                    passes[case] += 1
                elif action in ("skip", "fail"):
                    invalid.add(case)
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

    if not full:
        required = {case for case in required if case.split(":")[0] in seen}
    for path in {case.split(":")[0] for case in required}:
        if completed[path] != 1:
            invalid.add(f"{path}:<package>")
    invalid.update(case for case in required if starts[case] != 1 or passes[case] != 1)
    print(f"### {suite} race tests ({time.monotonic() - start:.1f} s)", file=summary)
    print(f"Top-level tests: {results['pass']} passed, {results['skip']} skipped, "
          f"{results['fail']} failed.", file=summary)
    if build_failed:
        print("Build failed. Test outcomes are incomplete.", file=summary)
    elif invalid:
        print("Missing, skipped, failed or duplicate required tests: " +
              ", ".join(sorted(invalid)), file=summary)
    else:
        print(f"Required test outcomes: {len(required)} passed.", file=summary)
    for label, rows, limit in (("Packages", packages, 5), ("Tests", tests, 10)):
        print(f"\n{label} by elapsed time\n\n```", file=summary)
        for seconds, name in sorted(rows, reverse=True)[:limit]:
            print(f"{seconds:8.2f}s  {name}", file=summary)
        print("```", file=summary)
    return build_failed or bool(invalid)


def main(suite, *packages):
    cmd = ["go", "test", "-race", "-count=1", "-timeout=20m"]
    path = os.getenv("GITHUB_STEP_SUMMARY")
    required = required_tests()
    summary = io.StringIO()
    with subprocess.Popen([*cmd, "-json", *packages], stdout=subprocess.PIPE) as proc:
        incomplete = report(proc.stdout, suite, summary, required, packages)
        status = proc.wait()
    if status:
        print(f"**go test failed (exit {status}).**", file=summary)
    print(summary.getvalue(), end="")
    if path:
        with open(path, "a") as file:
            file.write(summary.getvalue())
    return status or int(incomplete)


if __name__ == "__main__":
    sys.exit(main(*sys.argv[1:]))
