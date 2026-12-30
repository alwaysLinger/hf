"""Prepare a separate calibration with identical key timing across A/B/C.

Supply the original tree from prepare-calibration.py and a new external
directory. Its scripts/ goes on PYTHONPATH and checks/ contains the regular
sampler.py and sampling_gate.py entry points. No services or loads run here.
The historical inputs, including the original schedule, remain untouched.
"""
import argparse
from hashlib import sha256
from pathlib import Path
import runpy
import subprocess

HERE = Path(__file__).resolve().parent
original = runpy.run_path(str(HERE.parent/"prepare-calibration.py"))
read = original["read_file"]
check = original["check"]

# The optional buffered implementation must first pass the loopback controls.
PATCHES = {
    "matched.patch": "2aad198081958fdd54d39dfe0fd6acc2208b7bbcd68122cfba635af1fe41b2a1",
    "counter.patch": "726e5646f5eb34babb3d7ef316b2b242e95fd8d6852f060a875eb4fc1e672b53",
}
MANIFEST = {
    False: "e43d2965610901802e770e142129b357cb3ec540142f8ebcc84731a0950e1175",
    True: "0d5ff2722c25534733a27f11e33e136551ab32a594113859e2cd872dad90eeb7",
}
CONTROLS = {
    "scripts/m51_archive.py": "762e4693f57857d51f238b7e03a521b6f1ad053dfca224edfc39f154ac18e9e7",
    "scripts/m49_archive.py": "8591dc3ae489cc9c03a05c994ad5749e87e7597a3868bf82d7603d91e456c7d2",
    "scripts/m47_archive.py": "65257775e7abea853ca7f914405ff656c2e5d2c9443b6dcd0416b90cc510c1b8",
    "scripts/m51-observer-test.py": "4b2fc32af1cbd9eb0f884bf0e8e501da06763917e58552b6e299c897f157d482",
    "scripts/m50-run.py": "020ba55825714d3a48e0fa39f9d8ceb3fbe07c5722e83b713b10f032e63a618e",
    "scripts/m50_probe.py": "09dcf081de2c331ab848becab100b78f4fd1a36acec04d78c5e81c47cdab581a",
}


def prepare(source, target, buffered):
    original["verify"](source)
    output = target.resolve()
    check(target.is_absolute() and not target.is_symlink() and not output.exists()
          and not output.is_relative_to(original["ROOT"]) and not output.is_relative_to(source.resolve()),
          "expected a new external directory")
    inputs = read(HERE, "inputs.sha256", original["INPUTS_SHA256"])
    files = {name: digest for digest, name in (line.split("  ") for line in inputs.decode().splitlines())}
    output.mkdir(parents=True)
    for name, digest in {**files, **CONTROLS}.items():
        dest = output/name
        dest.parent.mkdir(exist_ok=True, parents=True)
        dest.write_bytes(read(source, name, digest))
    for name in (["matched.patch", "counter.patch"] if buffered else ["matched.patch"]):
        subprocess.run(["git", "apply", "--unidiff-zero", "--whitespace=error", "-"],
                       input=read(HERE, name, PATCHES[name]), cwd=output, check=True)
    data = "".join(f"{sha256(read(output, name)).hexdigest()}  {name}\n" for name in files).encode()
    check(sha256(data).hexdigest() == MANIFEST[buffered], "unexpected change to the measured inputs")
    checks = output/"checks"
    checks.mkdir()
    for name in ("sampler.py", "sampling.py", "sampling_gate.py", "frame_gaps.py",
                 "sustained.py", "sustained_report.py"):
        (checks/name).write_bytes(read(HERE, name))
    (checks/"inputs.sha256").write_bytes(data)
    print("Matched calibration", MANIFEST[buffered], output)


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("source", type=Path)
    p.add_argument("target", type=Path)
    p.add_argument("--buffered", action="store_true")
    args = p.parse_args()
    prepare(args.source, args.target, args.buffered)
