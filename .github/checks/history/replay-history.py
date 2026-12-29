"""Restore and replay frozen records offline (Linux, Python 3.11+).

Replay needs only the pinned commit and its tree. A shallow clone can use
git fetch --no-tags --depth=1 origin <commit>. For experiments needing Git
ancestry, use --worktree NEW_PATH in a full clone. Remove the detached checkout
afterwards with git worktree remove NEW_PATH. Audit the pin separately in a
clean checkout of that commit using the command below.

git ls-files -z | LC_ALL=C sort -z | xargs -0 sha256sum | sha256sum
"""

import argparse
import csv
from hashlib import sha256
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[3]
COMMIT = "605c4902d67394b73957589905a822fc78899ff1"
MANIFEST = "c921c77a751acb5cff77c1e0d3b0f81ba1fb08ef1d035b559696ab69524eaa0d"


def restore(directory=None):
    # Read raw blobs. An archive can omit export-ignore files and a checkout
    # can apply filters or convert line endings on the historical evidence.
    git = ["git", "--no-replace-objects", "-C", str(ROOT)]
    env = dict(os.environ, GIT_NO_LAZY_FETCH="1")
    try:
        tree = subprocess.check_output(
            [*git, "ls-tree", "-rz", "--full-tree", COMMIT], env=env)
    except subprocess.CalledProcessError:
        raise SystemExit(f"Missing snapshot. Run git fetch --no-tags --depth=1 origin {COMMIT}")

    digests = {}
    with subprocess.Popen([*git, "cat-file", "--batch"], env=env,
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE) as reader:
        for entry in tree.rstrip(b"\0").split(b"\0"):
            meta, name = entry.decode().split("\t", 1)
            mode, kind, oid = meta.split()
            if (kind != "blob" or mode not in ("100644", "100755") or Path(name).is_absolute()
                    or ".." in Path(name).parts or "\n" in name or "\\" in name):
                raise SystemExit(f"Unsupported snapshot entry: {entry!r}")
            reader.stdin.write(oid.encode() + b"\n")
            reader.stdin.flush()
            header = reader.stdout.readline().split()
            if len(header) != 3 or header[:2] != [oid.encode(), b"blob"]:
                raise SystemExit(f"{name}: missing Git blob {oid}")
            data = reader.stdout.read(int(header[2]))
            if reader.stdout.read(1) != b"\n":
                raise SystemExit(f"{name}: truncated Git blob {oid}")
            if directory is not None:
                path = directory / name
                path.parent.mkdir(exist_ok=True, parents=True)
                with path.open("xb") as stream:
                    stream.write(data)
                path.chmod(int(mode, 8) & 0o777)
            digests[name] = sha256(data).hexdigest()
        reader.stdin.close()
        if reader.wait():
            raise SystemExit(f"Cannot read all objects for {COMMIT}")
    return digests


def verify(directory, digests, *, worktree=False):
    manifest = "".join(f"{digests[name]}  {name}\n" for name in sorted(digests)).encode()
    digest = sha256(manifest).hexdigest()
    if digest != MANIFEST:
        raise SystemExit(f"{COMMIT}: manifest SHA-256 {digest}, expected {MANIFEST}")
    for path in directory.rglob("*"):
        if worktree and path == directory / ".git" and path.is_file() and not path.is_symlink():
            continue
        if path.is_symlink() or (not path.is_dir() and str(path.relative_to(directory)) not in digests):
            raise SystemExit(f"Unexpected snapshot entry: {path}")
    for name, expected in digests.items():
        path = directory / name
        if not path.is_file() or sha256(path.read_bytes()).hexdigest() != expected:
            raise SystemExit(f"{name}: missing or incorrect SHA-256, expected {expected}")
    print(f"{COMMIT}: verified {len(digests)} files, manifest SHA-256 {digest}", flush=True)
    return manifest


def checkout(directory):
    # The detached checkout retains ancestry for the consumer build scripts.
    # Leave failed checkouts for inspection. Never force removal or reuse a path.
    if directory.exists() or directory.is_symlink():
        raise SystemExit(f"worktree already exists: {directory}")
    env = dict(os.environ, GIT_NO_LAZY_FETCH="1")
    git = ["git", "--no-replace-objects", "-c", "core.hooksPath=/dev/null", "-c", "core.autocrlf=false"]
    subprocess.run([*git, "worktree", "add", "--detach", str(directory), COMMIT], cwd=ROOT, env=env, check=True)
    verify(directory, restore(), worktree=True)
    head = subprocess.check_output([*git, "rev-parse", "HEAD"], cwd=directory, env=env, text=True).strip()
    status = subprocess.check_output([*git, "status", "--porcelain", "--untracked-files=all", "--ignored"],
                                     cwd=directory, env=env, text=True)
    if head != COMMIT or status:
        raise SystemExit(f"{directory}: expected clean {COMMIT}, found {head}\n{status}")


def matrices(directory):
    # Column order changed at M19. R1 and R3 use their own package ordering.
    plans = directory / "plans"
    expected = None
    tables = sorted(plans.rglob("*108*csv"))
    if len(tables) != 56:  # 53 stage matrices and three earlier comparisons
        raise SystemExit(f"Expected 56 component tables, found {len(tables)}")
    for table in tables:
        with table.open(encoding="utf-8-sig", newline="") as stream:
            header, *rows = csv.reader(stream)
        column = header.index("Composer 包" if "Composer 包" in header else "Hyperf 组件")
        names = [row[column] for row in rows]
        if len(names) != 108 or len(set(names)) != 108:
            raise SystemExit(f"{table}: expected 108 distinct components")
        if expected is None:
            expected = names
        if set(names) != set(expected) or (table.parent.name.startswith("m") and names != expected):
            raise SystemExit(f"{table}: inconsistent component list or stage order")
    print(f"Verified {len(tables)} historical tables of 108 components", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    dest = parser.add_mutually_exclusive_group()
    dest.add_argument("--output", type=Path, help="save the verified snapshot and SHA256SUMS in a new directory")
    dest.add_argument("--worktree", type=Path, help="keep a verified detached Git worktree in a new directory")
    parser.add_argument("--verify-only", action="store_true", help="verify the snapshot and matrices without replay")
    args = parser.parse_args()
    target = args.output or args.worktree
    if target and (target.exists() or target.is_symlink() or target.resolve().is_relative_to(ROOT)):
        parser.error(f"expected a new directory outside the current checkout: {target}")
    with tempfile.TemporaryDirectory(prefix="hf-history-") as tmp:
        if args.worktree:
            directory = args.worktree.resolve()
            checkout(directory)
        else:
            directory = Path(tmp)
            manifest = verify(directory, restore(directory))
        matrices(directory)
        if args.output:
            shutil.copytree(directory, args.output)
            (args.output / "SHA256SUMS").write_bytes(manifest)
        if not args.verify_only:
            # Execute the checks and their dependencies from this snapshot only.
            env = {"PATH": os.environ["PATH"], "PYTHONNOUSERSITE": "1"}
            subprocess.run(["bash", "scripts/check.sh", "records"], cwd=directory, env=env, check=True)
            print("Historical replay verified. M49 and M51 remain blocked. M53 is outside this snapshot.")


if __name__ == "__main__":
    main()
