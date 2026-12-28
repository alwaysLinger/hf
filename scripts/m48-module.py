"""Check the HF module produced by x/mod/zip. Optional direct Git archive check."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
MODULE = "github.com/hyperf/hf"
MIB = 1 << 20
GO_ENV = dict(os.environ, GOWORK="off", GOTOOLCHAIN="local")
FIXTURES = {
    "src/internal/acceptance/testdata/foundation-php.json": "plans/m8/foundation-php.json",
    "src/modules/checkout/testdata/orders.openapi.json": "plans/m6/orders.openapi.json",
    "src/modules/checkout/testdata/portal.openapi.json": "plans/m6/portal.openapi.json",
    "src/schedule/testdata/php.json": "plans/m4/scheduler/evidence/php.json",
    "src/schedule/testdata/cases.json": "src/labs/scheduler/cases.json",
}


def check_zip(path):
    prefix = f"{MODULE}@{path.stem}/"
    compressed = path.stat().st_size
    with zipfile.ZipFile(path) as archive:
        expanded = sum(f.file_size for f in archive.infolist())
        names = archive.namelist()
    print(f"HF module {path.stem}: {compressed} zip bytes, {expanded} expanded bytes, {len(names)} entries")
    if not all(name.startswith(prefix) for name in names):
        raise SystemExit("unexpected module path or version")
    files = {name.removeprefix(prefix) for name in names}
    if any(".git" in name.casefold().split("/") for name in files):
        raise SystemExit("Git metadata must stay out of the main module")
    if any(name.startswith("plans/") for name in files):
        raise SystemExit("plans must stay out of the main module")
    required = {"go.mod", "go.sum", "LICENSE.hyperf", "src/cmd/hf/main.go", "src/bundle.go",
                "src/runtime.mod", "src/templates/go.mod.tmpl", "src/cmd/hf/app_help.go.tmpl", *FIXTURES}
    if missing := required - files:
        raise SystemExit(f"missing module files: {sorted(missing)}")
    if compressed > 8 * MIB or expanded > 16 * MIB:
        raise SystemExit("HF module exceeds the 8 MiB zip or 16 MiB expanded budget")
    # These tests must also work in a module cache without plans or nested labs.
    with zipfile.ZipFile(path) as archive:
        for name, original in FIXTURES.items():
            if archive.read(prefix + name) != (ROOT / original).read_bytes():
                raise SystemExit(f"{name} differs from {original}")


def check_git():
    # Go's direct Git fetch checks the whole compressed source archive
    # before it filters out nested modules. This is independent of check_zip.
    cmd = ["git", "-c", "core.autocrlf=input", "-c", "core.eol=lf",
           "archive", "--format=zip", "--prefix=prefix/", "HEAD"]
    with subprocess.Popen(cmd, cwd=ROOT, stdout=subprocess.PIPE) as git:
        size = sum(len(chunk) for chunk in iter(lambda: git.stdout.read(MIB), b""))
        if git.wait():
            raise SystemExit("git archive HEAD failed")
    print(f"Git HEAD: {size} zip bytes before filtering modules")
    if size > 500 * MIB:
        raise SystemExit("direct Git archive exceeds Go's 500 MiB limit")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--zip", type=Path, help="reuse an x/mod/zip-checked proxy VERSION.zip")
    parser.add_argument("--git", action="store_true", help="also measure the full Git archive at HEAD")
    args = parser.parse_args()
    if args.zip:
        check_zip(args.zip)
    else:
        with tempfile.TemporaryDirectory() as proxy:
            version = (ROOT / "VERSION").read_text().strip()
            subprocess.run(["go", "run", "-mod=readonly", "./src/internal/modproxy", ".", proxy, version],
                           cwd=ROOT, env=GO_ENV, check=True)
            check_zip(Path(proxy) / MODULE / "@v" / f"{version}.zip")
    plans = json.loads(subprocess.check_output(["go", "mod", "edit", "-json", "plans/go.mod"],
                                               cwd=ROOT, env=GO_ENV))
    if (plans["Module"]["Path"] != f"{MODULE}/plans" or plans["Go"] != "1.26.0"
            or any(plans.get(key) for key in ("Require", "Replace", "Tool"))):
        raise SystemExit("expected a dependency-free plans module boundary")
    if args.git:
        check_git()


if __name__ == "__main__":
    main()
