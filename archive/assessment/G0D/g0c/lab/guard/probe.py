#!/usr/bin/env python3
"""Paired G0-C route mutations. Run from anywhere inside the unpacked module."""
import collections
import difflib
import json
import os
from pathlib import Path
import shlex
import shutil
import subprocess
import tempfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
APP = ROOT / "lab/ai/snapshots/v2"
SOURCES = {"manual": "routes.go", "kit": "routes.txt"}
# Each pair replaces only the restore declaration, except for the CRUD deletion.
CASES = {
    "control": [("restore", "Restore")],
    "missing_delete": None,
    "typo_rule": [("restore", "Restor")],
    "duplicate": [("restore", "Restore")] * 2,
    "omitted": [],
    "wrong_rule": [("restore", "Withdraw")],
    "renamed": [("recover", "Restore")],
    "reserved_extra": [("restore", "Restore"), ("create", "Restore")],
    "alias_extra": [("restore", "Restore"), ("recover", "Restore")],
}
INVALID = {
    "missing_delete": "missing CRUD at end of file: delete",
    "duplicate": 'duplicate "restore"',
    "reserved_extra": 'reserved action name "create"',
}


def mutate(mode, actions, src):
    if actions is None:
        before = ', "delete"' if mode == "manual" else "crud delete\n"
        after = ""
    else:
        fmt = ('\t\t\t{{Name: "{}", Rule: {}}},\n' if mode == "manual"
               else 'action {} {}\n')
        before = fmt.format("restore", "Restore")
        after = "".join(fmt.format(*a) for a in actions)
    if src.count(before) != 1:
        raise ValueError(f"{mode} source no longer matches probe")
    return src.replace(before, after)


def probe(work, log):
    def run(*args, diagnostic=()):
        print("$", shlex.join(args), file=log, flush=True)
        p = subprocess.run(args, cwd=ROOT, text=True, stdout=subprocess.PIPE,
                           stderr=subprocess.STDOUT, timeout=240)
        print(p.stdout, end="", file=log)
        print("[exit %s]" % p.returncode, file=log, flush=True)
        if p.returncode != 0:
            if p.returncode != 1 or not diagnostic or not all(s in p.stdout for s in diagnostic):
                raise RuntimeError(f"Unexpected result for {args}. See {log.name}\n{p.stdout}")
        return p.returncode, p.stdout

    hgc = str(work / "hgc")
    version = run("go", "version")[1].strip()
    run("go", "build", "-o", hgc, "./cmd/hgc")
    dirs = {mode: work / mode for mode in SOURCES}
    if (APP / "manual/behavior_test.go").read_bytes() != (APP / "kit/behavior_test.go").read_bytes():
        raise ValueError("Different behavior tests")
    old = (APP / "kit/zz_routes.go").read_bytes()

    def build(mode, diag=()):
        return run("go", "build", "-o", os.devnull, "./" + str(dirs[mode]), diagnostic=diag)[0]

    def test(mode, diag=()):
        return run("go", "test", "./" + str(dirs[mode]), diagnostic=diag)

    def normal(mode, case):
        if mode == "kit":
            diag = ("routes.txt:", INVALID[case]) if case in INVALID else ()
            if run(hgc, "gen", str(dirs[mode]), diagnostic=diag)[0]:
                if (dirs["kit"] / "zz_routes.go").read_bytes() != old:
                    raise ValueError("Invalid generation replaced the old output")
                return "gen"
            run(hgc, "check", str(dirs[mode]))
            generated = (dirs["kit"] / "zz_routes.go").read_text()
            if generated[generated.index("package main"):] != (dirs["manual"] / "routes.go").read_text():
                raise ValueError("Generated and manual specs differ")
        if build(mode, ("undefined: Restor",) if case == "typo_rule" else ()):
            return "build"
        if test(mode, ("--- FAIL: TestBehavior",) if case != "control" else ())[0]:
            return "test"
        return "pass"

    rows = []
    cache = {}
    for case, actions in CASES.items():
        print(f"\n==== {case} ====", file=log)
        for mode, copy in dirs.items():
            if copy.exists():
                shutil.rmtree(copy)
            shutil.copytree(APP / mode, copy)
            src = copy / SOURCES[mode]
            original = src.read_text()
            changed = mutate(mode, actions, original)
            if (case == "control") != (original == changed):
                raise ValueError(f"Invalid mutation {mode} {case}")
            src.write_text(changed)
            print("".join(difflib.unified_diff(original.splitlines(True), changed.splitlines(True),
                                                str(APP.relative_to(ROOT) / src.relative_to(work)), str(src))), end="", file=log)
            if case == "control":
                names = run("go", "test", "-list", "^Test", "./" + str(copy))[1].splitlines()
                if "TestBehavior" not in names or (mode == "kit" and "TestRoutesCurrent" not in names):
                    raise ValueError("Missing tests")
        print("-- kit before gen --", file=log)
        reason = INVALID.get(case, "stale output for routes.txt")
        test_diag = ("--- FAIL: TestRoutesCurrent", reason) if case != "control" else ()
        check_diag = ("hgc:", reason) if case != "control" else ()
        stale_build = build("kit")
        stale_test, output = test("kit", test_diag)
        if "--- FAIL: TestBehavior" in output:
            raise ValueError("Old spec failed behavior tests")
        check = run(hgc, "check", str(dirs["kit"]), diagnostic=check_diag)[0]
        if (dirs["kit"] / "zz_routes.go").read_bytes() != old:
            raise ValueError("Old output changed before generation")
        print("-- normal flows --", file=log)
        row = {"case": case, "before_gen_exit": {"build": stale_build, "test": stale_test, "check": check}}
        for mode in SOURCES:
            row[mode] = normal(mode, case)
            if case == "control":
                cache[mode] = "(cached)" in test(mode)[1]
        rows.append(row)
        print(json.dumps(row), flush=True)
    counts = {m: dict(collections.Counter(r[m] for r in rows[1:])) for m in SOURCES}
    return {"go": version, "control_retest_cached": cache, "cases": rows,
            "normal_excluding_control": counts}


if __name__ == "__main__":
    os.chdir(ROOT)
    result = HERE / "summary.json"
    result.unlink(missing_ok=True)
    with tempfile.TemporaryDirectory(dir=ROOT, prefix=".guard-") as tmp, (HERE / "raw.log").open("w") as log:
        summary = probe(Path(tmp).relative_to(ROOT), log)
    result.write_text(json.dumps(summary, ensure_ascii=False, indent=2) + "\n")
