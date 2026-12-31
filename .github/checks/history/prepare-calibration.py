"""Restore the calibrated observer in a new directory outside the checkout.

The measured programs embed the historical layout in their source manifests.
Reconstruct exactly those bytes over the authenticated snapshot. No workload
runs here. Pass --build for a temporary independent Git checkout with the
ancestry needed by the pinned consumer build and its baseline audit.
"""
import argparse
from hashlib import sha256
import os
from pathlib import Path
import runpy
import subprocess
import tempfile

HERE = Path(__file__).resolve().parent
SOURCE = HERE / "calibration"
SNAPSHOT = runpy.run_path(str(HERE / "replay-history.py"))
ROOT = SNAPSHOT["ROOT"]
BASE = "605c4902d67394b73957589905a822fc78899ff1"
APP = "7357e902725c60623302f331572db853fcec63f7"
# These scripts translate imports in the measured templates. Recover their
# original bytes separately from the older snapshot they run against.
SCRIPT_COMMIT = "04db61fdc484b175e075c8b9656b5993458d37d0"
ARCHIVED = ("build.sh", "probe-test.sh")

INPUTS_SHA256 = "dea8cf3f0a5dbe8e828417aca734a3c3bccd163b811fa80287cea77f0247255e"
PATCH_SHA256 = "42f8e7fcd37942143ec82b43ca46471333a28dacd6a37e6e2170aad539aa658a"

# Preserve the original filenames only inside the disposable experiment.
SCRIPTS = {
    "build.sh": "m53-build.sh",
    "baseline.py": "m53-check.py",
    "diagnostic.py": "m53-diagnostic.py",
    "observer-test.py": "m53-observer-test.py",
    "probe-clock.py": "m53-probe-clock.py",
    "probe-test.sh": "m53-probe-test.sh",
    "session-test.py": "m53-session-test.py",
    "soak.sh": "m53-soak.sh",
    "threshold-test.py": "m53-test.py",
    "verify.py": "m53-verify.py",
    "observer.py": "m53_observer.py",
    "session.py": "m53_session.py",
}
FIXTURES = ("fixture.json", "probe.patch", "probe53.go.tmpl", "probe53_test.go.tmpl", "protocol.json")
OVERLAY = {key: "scripts/" + target for key, target in SCRIPTS.items()}
OVERLAY.update({name: "src/fixtures/m53/" + name for name in FIXTURES})
READERS = {"scripts/m49-report.py", "scripts/m51_report.py"}


def check(ok, message):
    if not ok:
        raise ValueError(message)


def read_file(directory, name, expected=None):
    relative = Path(name)
    check(not relative.is_absolute() and ".." not in relative.parts, f"invalid input name {name}")
    path = directory / relative
    check(path.is_file() and not directory.is_symlink() and path.resolve() == directory.resolve() / relative,
          f"{name}: missing or linked input")
    data = path.read_bytes()
    check(expected is None or sha256(data).hexdigest() == expected, f"{name}: incorrect SHA-256")
    return data


def frozen_inputs():
    manifest = read_file(SOURCE, "inputs.sha256", INPUTS_SHA256)
    inputs = {}
    for line in manifest.decode().splitlines():
        digest, name = line.split("  ")
        check(name not in inputs, f"duplicate input {name}")
        inputs[name] = digest
    check(set(OVERLAY.values()) | READERS <= inputs.keys() and len(inputs) == 50, "incomplete frozen inputs")
    return inputs


def verify(directory):
    for name, digest in frozen_inputs().items():
        read_file(directory, name, digest)


def archived_scripts():
    inputs = frozen_inputs()
    scripts = {}
    for name in ARCHIVED:
        obj = f"{SCRIPT_COMMIT}:.github/checks/history/calibration/{name}"
        try:
            data = subprocess.check_output(
                ["git", "--no-replace-objects", "-C", str(ROOT), "cat-file", "blob", obj],
                env=dict(os.environ, GIT_NO_LAZY_FETCH="1", GIT_ALLOW_PROTOCOL=""))
        except subprocess.CalledProcessError as err:
            raise SystemExit(f"Cannot read {obj}. Run git fetch --no-tags --depth=1 origin {SCRIPT_COMMIT}") from err
        check(sha256(data).hexdigest() == inputs[OVERLAY[name]], f"{name}: incorrect SHA-256")
        scripts[name] = data
    return scripts


def install(directory, scripts):
    for name, relative in OVERLAY.items():
        path = directory / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        with path.open("xb") as out:
            out.write(scripts[name] if name in ARCHIVED else read_file(SOURCE, name))
    # The two readers gain optional arguments. No changes to the pinned tree in Git.
    patch = read_file(SOURCE, "readers.patch", PATCH_SHA256)
    subprocess.run(["git", "apply", "--unidiff-zero", "--whitespace=error", "-"],
                   cwd=directory, input=patch, check=True)
    verify(directory)
    # Tail diagnostics are post-processing only, outside the frozen measurements.
    with (directory / "scripts/m53-tail.py").open("xb") as out:
        out.write(read_file(SOURCE, "tails.py"))


def prepare(output, build):
    check(SNAPSHOT["COMMIT"] == BASE, "calibration snapshot changed")
    target = output.resolve()
    check(output.is_absolute() and not output.is_symlink() and not target.exists()
          and target != ROOT and ROOT not in target.parents, "expected a new external absolute directory")
    scripts = archived_scripts()
    target.mkdir(parents=True)
    digests = SNAPSHOT["restore"](target)
    SNAPSHOT["verify"](target, digests)
    install(target, scripts)
    if build:
        # A local, no-checkout clone supplies Git objects without changing HEAD,
        # registering a worktree or writing to the original repository.
        with tempfile.TemporaryDirectory(dir=target.parent) as tmp:
            git = ["git", "--no-replace-objects", "-c", "core.hooksPath=/dev/null"]
            subprocess.run([*git, "clone", "-q", "--local", "--no-checkout", "--no-tags",
                            str(ROOT), tmp], check=True)
            subprocess.run([*git, "merge-base", "--is-ancestor", APP, BASE], cwd=tmp, check=True)
            (Path(tmp) / ".git").rename(target / ".git")
    print(f"Verified 50 calibrated inputs in {target}", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog=f"Offline preparation needs both Git snapshots. For a shallow clone, first run\n"
               f"git fetch --no-tags --depth=1 origin {BASE} {SCRIPT_COMMIT}\n"
               "For --build use a full clone with the original ancestry.")
    parser.add_argument("output", type=Path)
    parser.add_argument("--build", action="store_true")
    args = parser.parse_args()
    prepare(args.output, args.build)
