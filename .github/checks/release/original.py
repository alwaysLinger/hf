"""Check original Beta provenance. Only --fetch contacts GitHub (actions:read)."""
import argparse
from hashlib import sha256
from io import BytesIO
import json
import os
from pathlib import Path
import re
import subprocess
import zipfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
REPO = "hyperf/hf"
PRIVATE_NOTES_REV = "04db61fdc484b175e075c8b9656b5993458d37d0"
PRIVATE_NOTES_SHA256 = "3b2af942a9218075d33c61d156fd1fcbab8cdd48ee068b956e590dffc69856e0"
NOTES_SHA256 = "ac317f9b470f1b2bad0e88829677ac7c68e6ffc19067ef225d1e340e1e8286da"


def require(condition, message):
    if not condition:
        raise SystemExit(message)


def check():
    lock = json.loads((HERE / "candidate.json").read_bytes())
    candidate = lock["candidate"]
    require("module" not in candidate and candidate["prerelease"] is True and
            candidate["toolchain"] == "go1.27.0", "unexpected distribution")
    version = candidate["version"]
    script = (HERE / "consumer.sh").read_text().splitlines()
    require("repo=github.com/" + REPO in script and
            'module=$(python3 "$root/.github/checks/release/original.py" --module)' in script and
            "commit=" + candidate["commit"] in script and "tag=" + version in script,
            "consumer revision mismatch")
    require(set(candidate["checksums"]) == {f"hf-{version}-{system}-{arch}.tar.gz"
            for system in ("linux", "darwin") for arch in ("amd64", "arm64")}, "expected four archives")
    require(all(re.fullmatch("[a-f0-9]{64}", value)
                for value in [lock["zip_sha256"], lock["manifest_sha256"], *candidate["checksums"].values()]), "invalid SHA-256")
    return lock


def blob(revision, path):
    obj = f"{revision}:{path}"
    result = subprocess.run(["git", "--no-replace-objects", "cat-file", "blob", obj], cwd=ROOT,
                            env=dict(os.environ, GIT_NO_LAZY_FETCH="1", GIT_ALLOW_PROTOCOL=""),
                            capture_output=True)
    require(result.returncode == 0,
            f"Missing {obj}. Run git fetch --no-tags --depth=1 origin {revision}")
    return result.stdout


def original_module(lock):
    # Reproduce the manifest in the preserved ZIP from the actual committed declaration.
    candidate = lock["candidate"]
    match = re.search(rb"^module ([^\s]+)$", blob(candidate["commit"], "go.mod"), re.MULTILINE)
    require(match, "missing original module declaration")
    module = match[1].decode()
    data = json.dumps(candidate | {"module": module}, sort_keys=True, indent=2) + "\n"
    require(sha256(data.encode()).hexdigest() == lock["manifest_sha256"], "original module or metadata mismatch")
    return module


def private_notes(lock):
    data = blob(PRIVATE_NOTES_REV, ".github/checks/release/private-notes.md")
    require(sha256(data).hexdigest() == PRIVATE_NOTES_SHA256, "private notes digest mismatch")
    candidate = lock["candidate"]
    notes = data.decode()
    require(candidate["commit"] in notes and f"{original_module(lock)}/src/cmd/hf@{candidate['version']}" in notes,
            "private release notes mismatch")
    return notes


def api(path):
    # Never echo signed temporary download URLs from GitHub redirects.
    result = subprocess.run(["gh", "api", f"repos/{REPO}/actions/{path}"], capture_output=True)
    require(result.returncode == 0, f"GitHub Actions read failed: {path}")
    return result.stdout


def fetch(lock):
    sha = lock["candidate"]["commit"]
    run = json.loads(api(f"runs/{lock['run']}"))
    require(run["id"] == lock["run"] and run["head_sha"] == sha and run["head_branch"] == "main"
            and run["event"] == "push" and run["conclusion"] == "success"
            and run["head_repository"]["full_name"] == REPO, "expected successful candidate run on main")
    path = f"artifacts/{lock['artifact']}"
    artifact = json.loads(api(path))
    require(artifact["id"] == lock["artifact"] and artifact["workflow_run"]["id"] == run["id"]
            and not artifact["expired"] and artifact["name"] == f"hf-beta-candidate-{sha}-go1.27.0"
            and artifact["digest"] == "sha256:" + lock["zip_sha256"], "candidate artifact mismatch")
    return api(path + "/zip")


def verify(raw, lock, out=None):
    require(sha256(raw).hexdigest() == lock["zip_sha256"], "artifact digest mismatch")
    candidate = lock["candidate"]
    hashes = candidate["checksums"]
    with zipfile.ZipFile(BytesIO(raw)) as bundle:
        files = set(hashes) | {"RELEASE.md", "candidate.json", "SHA256SUMS"}
        require(sorted(bundle.namelist()) == sorted(files), "unexpected archive members")
        # Offline verification works without Git, including in a shallow checkout.
        manifest = bundle.read("candidate.json")
        require(sha256(manifest).hexdigest() == lock["manifest_sha256"], "wrong candidate")
        fields = json.loads(manifest)
        require(fields.pop("module", None) and fields == candidate, "wrong candidate metadata")
        require(sha256(bundle.read("RELEASE.md")).hexdigest() == NOTES_SHA256, "original notes mismatch")
        sums = "".join(f"{hashes[name]}  ./{name}\n" for name in sorted(hashes))
        require(bundle.read("SHA256SUMS") == sums.encode(), "wrong checksum list")
        for name, digest in hashes.items():
            require(sha256(bundle.read(name)).hexdigest() == digest, f"wrong digest for {name}")
        if out is not None:
            require(not out.resolve().is_relative_to(ROOT), "use an external directory")
            out.mkdir(exist_ok=False)
            for name in files:
                (out / name).write_bytes(bundle.read(name))
    print("Original artifact and four archive digests verified", candidate["commit"])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    source = parser.add_mutually_exclusive_group()
    source.add_argument("--fetch", type=Path, metavar="DIR", help="download and extract outside the checkout")
    source.add_argument("--archive", type=Path, metavar="ZIP", help="verify a preserved original ZIP offline")
    source.add_argument("--module", action="store_true", help="check original go.mod and print module path")
    source.add_argument("--private-notes", action="store_true", help="recover verified notes from local Git history")
    parser.add_argument("--save-zip", type=Path, help="with --fetch, preserve verified bytes outside checkout")
    args = parser.parse_args()
    lock = check()
    if args.save_zip:
        require(args.fetch and not args.save_zip.resolve().is_relative_to(ROOT),
                "use --save-zip with --fetch and an external file")
    if args.module:
        print(original_module(lock))
        return
    if args.private_notes:
        print(private_notes(lock), end="")
        return
    print("Original Beta lock and consumer revision match", lock["candidate"]["commit"])
    if args.fetch:
        require(not args.fetch.resolve().is_relative_to(ROOT), "use an external directory")
        raw = fetch(lock)
        verify(raw, lock, args.fetch)
        if args.save_zip:
            with args.save_zip.open("xb") as stream:
                stream.write(raw)
    elif args.archive:
        try:
            raw = args.archive.read_bytes()
        except OSError as err:
            raise SystemExit(f"cannot read original ZIP {args.archive}: {err.strerror}") from None
        verify(raw, lock)


if __name__ == "__main__":
    main()
