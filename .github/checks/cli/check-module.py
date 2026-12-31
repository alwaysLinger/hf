"""Check the HF module produced by x/mod/zip. Optional direct Git archive check."""
import argparse
from hashlib import sha256
import os
from pathlib import Path
import subprocess
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[3]
MODULE = "github.com/hyperf/hf"
MIB = 1 << 20
GO_ENV = dict(os.environ, GOWORK="off", GOTOOLCHAIN="local")
# Hashes of the reviewed upstream fixtures, checked before archiving the source evidence.
FIXTURES = {
    "internal/acceptance/testdata/foundation-php.json": "f81ba50f9f568f09116ab9aa7ac944144ed98693c632a8d1925238edc578468f",
    "modules/checkout/testdata/orders.openapi.json": "e9f3c31775523a2ddfb13ba19c58a7ec38e5596b0b15dda290e5ed62348ae18e",
    "modules/checkout/testdata/portal.openapi.json": "b157a59453960f981ac28948edcafa0a566bfb14bfbb5802ebfad0aa70ca8e5a",
    "schedule/testdata/php.json": "ef960a173e257aed8317b1ced781217e9bcbda1cd1189000c002e1746d095987",
    "schedule/testdata/cases.json": "4645201eaa56db623562d5c4f5401348460a4cf2d88d2fe1c48dbed87976a371"
}


# Archives supplied via --zip can predate the move from nested modules.
# Only a module built from this checkout must match its current parity inputs.
PARITY_INPUTS = (
    "php/runtime/LICENSE.hyperf-skeleton", "php/runtime/composer.json",
    "php/runtime/composer.lock", "php/runtime/setup.sh",
    "snowflake/testdata/cases.json", "snowflake/testdata/reference.php",
    "snowflake/testdata/upstream.sha256",
)


def check_zip(path, *, checkout=False):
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
    for mod in ROOT.rglob("go.mod"):
        if mod.parent == ROOT:
            continue
        nested = mod.parent.relative_to(ROOT).as_posix() + "/"
        if any(name.startswith(nested) for name in files):
            raise SystemExit(f"nested module included: {nested}")
    if any(name.startswith(("archive/", "plans/", "docs/")) for name in files):
        raise SystemExit("archived evidence or handbook included in the main module")
    required = {"go.mod", "go.sum", "LICENSE.hyperf", "cmd/hf/main.go", "bundle.go",
                "runtime.mod", "templates/go.mod.tmpl", "cmd/hf/app_help.go.tmpl", *FIXTURES}
    if checkout:
        required.update(PARITY_INPUTS)
    if missing := required - files:
        raise SystemExit(f"missing module files: {sorted(missing)}")
    if compressed > 8 * MIB or expanded > 16 * MIB:
        raise SystemExit("HF module exceeds the 8 MiB zip or 16 MiB expanded budget")
    # These tests must also work in a module cache without nested labs.
    with zipfile.ZipFile(path) as archive:
        if checkout:
            for name in PARITY_INPUTS:
                if archive.read(prefix + name) != (ROOT / name).read_bytes():
                    raise SystemExit(f"{name} differs from the checkout")
        for name, expected in FIXTURES.items():
            if sha256(archive.read(prefix + name)).hexdigest() != expected:
                raise SystemExit(f"{name} differs from the reviewed fixture ({expected})")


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
            subprocess.run(["go", "run", "-mod=readonly", "./internal/modproxy", ".", proxy, version],
                           cwd=ROOT, env=GO_ENV, check=True)
            check_zip(Path(proxy) / MODULE / "@v" / f"{version}.zip", checkout=True)
    if args.git:
        check_git()


if __name__ == "__main__":
    main()
